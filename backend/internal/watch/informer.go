package watch

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/tools/cache"
	"k8s.io/utils/clock"

	"kubebench/internal/reason"
)

// informer watches one resource type for the hub. Its fields are guarded
// by hub.mu.
type informer struct {
	gvr    schema.GroupVersionResource
	cancel context.CancelFunc
	mode   Mode
	reason *reason.Error // why the mode is polling; nil when live
	// denied is set once access was refused: the mode stays polling until
	// the informer is stopped (a later subscriber after that tries again).
	denied bool
	subs   map[*Subscription][]string // subscriber → its topics of gvr
	idle   clock.Timer                // armed while there are no subscribers
	// idleSince is when the last subscriber left, while subs is empty.
	idleSince time.Time
	// full is set when the resource cannot be listed as metadata only
	// (an aggregated API without PartialObjectMetadata support): the
	// informer then lists whole objects and strips them. Only run uses it.
	full bool
	// store is the informer's cache while it is synced and running: names
	// and namespaces to count (Hub.Count); nil otherwise.
	store cache.Store
}

// startInformer creates the informer of gvr and starts its goroutine.
// h.mu is held.
func (h *Hub) startInformer(gvr schema.GroupVersionResource) *informer {
	ctx, cancel := context.WithCancel(context.Background())
	inf := &informer{gvr: gvr, cancel: cancel, mode: ModeStarting, subs: map[*Subscription][]string{}}
	h.informers[gvr] = inf
	h.wg.Go(func() { h.run(ctx, inf) })
	h.opts.Logf("[watch] cluster=%s starting informer %s", h.opts.Cluster, gvrName(gvr))
	return inf
}

// attach adds topic of sub. h.mu is held.
func (inf *informer) attach(sub *Subscription, topic string) {
	inf.stopIdle()
	inf.subs[sub] = append(inf.subs[sub], topic)
}

// detach removes sub and reports whether no subscriber is left. h.mu is held.
func (inf *informer) detach(sub *Subscription) bool {
	delete(inf.subs, sub)
	return len(inf.subs) == 0
}

func (inf *informer) stopIdle() {
	if inf.idle != nil {
		inf.idle.Stop()
		inf.idle = nil
	}
}

// setMode records inf's mode and tells its subscribers. A denied informer
// keeps its polling mode.
func (h *Hub) setMode(inf *informer, mode Mode, why *reason.Error, denied bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if inf.denied || (inf.mode == mode && sameReason(inf.reason, why)) {
		return
	}
	inf.mode, inf.reason, inf.denied = mode, why, denied
	for sub, topics := range inf.subs {
		for _, t := range topics {
			sub.addStatus(topicStatus(t, mode, why))
		}
	}
}

func sameReason(a, b *reason.Error) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Error() == b.Error()
}

// dispatch tells inf's subscribers that an object changed in namespace.
func (h *Hub) dispatch(inf *informer, namespace string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub, topics := range inf.subs {
		for _, t := range topics {
			sub.addChange(Change{Topic: t, Namespace: namespace})
		}
	}
}

// run checks access to inf's resource, then runs its informer until ctx
// ends or access is denied. An informer interrupted by failures that
// retrying can fix (see watch) is stopped, and checked and started again
// after a pause that doubles up to Options.MaxRetry.
func (h *Hub) run(ctx context.Context, inf *informer) {
	for attempt := 0; ; attempt++ {
		if !h.probe(ctx, inf) {
			return
		}
		interrupted, synced := h.watch(ctx, inf)
		if !interrupted || ctx.Err() != nil {
			return
		}
		if synced {
			attempt = 0
		}
		if !h.pause(ctx, attempt) {
			return
		}
	}
}

// An informer whose listing or watching keeps failing (other than by a
// denial) is interrupted: after maxFailures failures in a row, or when
// the first of them is failWindow old without a list or watch having
// succeeded since. A 401 interrupts it at once.
const (
	maxFailures = 3
	failWindow  = 30 * time.Second
)

// attempt is the state of one run of an informer, shared by its error
// handler, its list and watch calls and the timers.
type attempt struct {
	mu          sync.Mutex
	failures    int         // failed lists and watches in a row
	window      clock.Timer // armed by the first of them
	synced      bool
	interrupted bool
	ended       bool // watch returned: late timers do nothing
}

// watch runs inf's informer until ctx ends, access is denied or the
// informer is interrupted, which it reports, with whether the informer
// synced. An interrupted informer's topics are polled until a new one
// synced; so are they while the informer has not synced within
// Options.ProbeTimeout.
func (h *Hub) watch(ctx context.Context, inf *informer) (interrupted, synced bool) {
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	a := &attempt{}
	interrupt := func(why *reason.Error, err error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.ended || a.interrupted {
			return
		}
		a.interrupted = true
		if a.window != nil {
			a.window.Stop()
		}
		h.setMode(inf, ModePolling, why, false)
		h.opts.Logf("[watch] cluster=%s informer %s: interrupted, restarting: %v", h.opts.Cluster, gvrName(inf.gvr), err)
		stop()
	}
	// succeeded records a list or watch request that worked.
	succeeded := func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.failures = 0
		if a.window != nil {
			a.window.Stop()
			a.window = nil
		}
	}
	failed := func(err error) {
		a.mu.Lock()
		a.failures++
		n := a.failures
		if a.window == nil && !a.ended {
			// Timer callbacks take a.mu on a goroutine of their own: the
			// clock may run them while a.mu is held to stop a timer.
			a.window = h.opts.Clock.AfterFunc(failWindow, func() { go interrupt(interruptedReason(inf.gvr, err), err) })
		}
		a.mu.Unlock()
		if n >= maxFailures {
			interrupt(interruptedReason(inf.gvr, err), err)
		}
	}

	si := h.newInformer(inf, succeeded)
	// Only names and versions are kept in the cache, not labels,
	// annotations (kubectl's last-applied-configuration of a Secret holds
	// its values) or managed fields.
	_ = si.SetTransform(stripObject)
	_ = si.SetWatchErrorHandlerWithContext(func(_ context.Context, _ *cache.Reflector, err error) {
		switch {
		case denied(err):
			h.setMode(inf, ModePolling, deniedReason(inf.gvr, err), true)
			h.opts.Logf("[watch] cluster=%s informer %s denied: %v", h.opts.Cluster, gvrName(inf.gvr), err)
			stop()
		case apierrors.IsUnauthorized(err):
			interrupt(unauthorizedReason(inf.gvr), err)
		case benign(err):
		default:
			h.opts.Logf("[watch] cluster=%s informer %s: watch failed, retrying: %v", h.opts.Cluster, gvrName(inf.gvr), err)
			failed(err)
		}
	})
	_, _ = si.AddEventHandler(cache.ResourceEventHandlerDetailedFuncs{
		AddFunc: func(obj any, initial bool) {
			if !initial {
				h.dispatch(inf, namespaceOf(obj))
			}
		},
		UpdateFunc: func(oldObj, newObj any) {
			// A relist replays unchanged objects as updates.
			if resourceVersion(oldObj) != resourceVersion(newObj) {
				h.dispatch(inf, namespaceOf(newObj))
			}
		},
		DeleteFunc: func(obj any) { h.dispatch(inf, namespaceOf(obj)) },
	})

	notSynced := func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if !a.synced && !a.interrupted && !a.ended {
			h.setMode(inf, ModePolling, reason.New(reasonNotSynced, reason.Params{"resource": inf.gvr.Resource}), false)
		}
	}
	starting := h.opts.Clock.AfterFunc(h.opts.ProbeTimeout, func() { go notSynced() })
	ran := make(chan struct{})
	go func() {
		defer close(ran)
		si.RunWithContext(runCtx)
	}()
	if cache.WaitForCacheSync(runCtx.Done(), si.HasSynced) {
		a.mu.Lock()
		if !a.interrupted {
			a.synced = true
			h.setStore(inf, si.GetStore())
			// Only this informer's own sync makes the topics live.
			h.setMode(inf, ModeLive, nil, false)
			h.opts.Logf("[watch] cluster=%s informer %s synced", h.opts.Cluster, gvrName(inf.gvr))
		}
		a.mu.Unlock()
	}
	<-ran
	starting.Stop()
	h.setStore(inf, nil)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ended = true
	if a.window != nil {
		a.window.Stop()
	}
	return a.interrupted, a.synced
}

// newInformer builds the informer of inf's resource: a metadata informer
// (change events need no more than names and versions, and e.g. Secret
// values never leave the API server), or one of whole objects when the
// resource cannot be listed as metadata. succeeded is called after every
// list or watch request that worked.
func (h *Hub) newInformer(inf *informer, succeeded func()) cache.SharedIndexInformer {
	observe := func(err error) {
		if err == nil {
			succeeded()
		}
	}
	if inf.full {
		client := h.dyn.Resource(inf.gvr).Namespace(metav1.NamespaceAll)
		return cache.NewSharedIndexInformerWithOptions(
			cache.ToListWatcherWithWatchListSemantics(&cache.ListWatch{
				ListWithContextFunc: func(ctx context.Context, options metav1.ListOptions) (k8sruntime.Object, error) {
					obj, err := client.List(ctx, options)
					observe(err)
					return obj, err
				},
				WatchFuncWithContext: func(ctx context.Context, options metav1.ListOptions) (watch.Interface, error) {
					w, err := client.Watch(ctx, options)
					observe(err)
					return w, err
				},
			}, h.dyn),
			&unstructured.Unstructured{},
			cache.SharedIndexInformerOptions{ObjectDescription: inf.gvr.String()},
		)
	}
	client := h.meta.Resource(inf.gvr).Namespace(metav1.NamespaceAll)
	return cache.NewSharedIndexInformerWithOptions(
		cache.ToListWatcherWithWatchListSemantics(&cache.ListWatch{
			ListWithContextFunc: func(ctx context.Context, options metav1.ListOptions) (k8sruntime.Object, error) {
				obj, err := client.List(ctx, options)
				observe(err)
				return obj, err
			},
			WatchFuncWithContext: func(ctx context.Context, options metav1.ListOptions) (watch.Interface, error) {
				w, err := client.Watch(ctx, options)
				observe(err)
				return w, err
			},
		}, h.meta),
		&metav1.PartialObjectMetadata{},
		cache.SharedIndexInformerOptions{ObjectDescription: inf.gvr.String()},
	)
}

// benign reports a watch error that is part of normal operation: an
// expired resource version (the informer lists again) or a watch the
// server closed.
func benign(err error) bool {
	return apierrors.IsResourceExpired(err) || apierrors.IsGone(err) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// pause waits retryDelay(attempt) before the next attempt of an
// informer. It reports false when ctx ended first.
func (h *Hub) pause(ctx context.Context, attempt int) bool {
	select {
	case <-ctx.Done():
		return false
	case <-h.opts.Clock.After(h.retryDelay(attempt)):
		return true
	}
}

// retryDelay is the pause before an informer's next attempt after
// attempt failed (the first is attempt 0): Options.Retry, doubled per
// attempt up to Options.MaxRetry.
func (h *Hub) retryDelay(attempt int) time.Duration {
	d := h.opts.Retry
	for range attempt {
		if d >= h.opts.MaxRetry {
			break
		}
		d *= 2
	}
	return min(d, h.opts.MaxRetry)
}

func (h *Hub) setStore(inf *informer, store cache.Store) {
	h.mu.Lock()
	defer h.mu.Unlock()
	inf.store = store
}

// probe lists the metadata of one object of inf's resource: a denial
// makes the topic polled for good, other failures until a retry succeeds
// (after a pause, see pause). A resource that cannot be listed as
// metadata is probed again, and then watched, as whole objects. It
// reports whether the informer may start.
func (h *Hub) probe(ctx context.Context, inf *informer) bool {
	for attempt := 0; ; attempt++ {
		pctx, cancel := context.WithTimeout(ctx, h.opts.ProbeTimeout)
		var err error
		if !inf.full {
			_, err = h.meta.Resource(inf.gvr).List(pctx, metav1.ListOptions{Limit: 1})
			if noMetadata(err) && h.dyn != nil {
				h.opts.Logf("[watch] cluster=%s informer %s: no metadata-only lists, watching whole objects: %v",
					h.opts.Cluster, gvrName(inf.gvr), err)
				inf.full = true
			}
		}
		if inf.full {
			_, err = h.dyn.Resource(inf.gvr).List(pctx, metav1.ListOptions{Limit: 1})
		}
		cancel()
		switch {
		case ctx.Err() != nil:
			return false
		case err == nil:
			return true
		case denied(err):
			h.setMode(inf, ModePolling, deniedReason(inf.gvr, err), true)
			h.opts.Logf("[watch] cluster=%s informer %s denied: %v", h.opts.Cluster, gvrName(inf.gvr), err)
			return false
		}
		why := reason.Wrap(err, reasonCannotList, reason.Params{"resource": inf.gvr.Resource, "detail": err.Error()})
		if apierrors.IsUnauthorized(err) {
			why = unauthorizedReason(inf.gvr)
		}
		h.setMode(inf, ModePolling, why, false)
		if !h.pause(ctx, attempt) {
			return false
		}
	}
}

// noMetadata reports an API server that cannot serve
// PartialObjectMetadata lists (some aggregated APIs).
func noMetadata(err error) bool {
	return apierrors.IsNotAcceptable(err) || apierrors.IsUnsupportedMediaType(err)
}

// denied reports a failure that retrying with the same credential does
// not fix: no permission, or a resource that cannot be listed or watched.
// A credential the cluster does not accept (401) is not one: cloud tokens
// are renewed after it, and a clock skew passes.
func denied(err error) bool {
	return apierrors.IsForbidden(err) ||
		apierrors.IsNotFound(err) || apierrors.IsMethodNotSupported(err) || meta.IsNoMatchError(err)
}

func deniedReason(gvr schema.GroupVersionResource, err error) *reason.Error {
	if apierrors.IsForbidden(err) {
		return reason.Wrap(err, reasonDenied, reason.Params{"resource": gvr.Resource})
	}
	return reason.Wrap(err, reasonCannotWatch, reason.Params{"resource": gvr.Resource, "detail": err.Error()})
}

func interruptedReason(gvr schema.GroupVersionResource, err error) *reason.Error {
	return reason.Wrap(err, reasonInterrupted, reason.Params{"resource": gvr.Resource, "detail": err.Error()})
}

func unauthorizedReason(gvr schema.GroupVersionResource) *reason.Error {
	return reason.New(reasonUnauthorized, reason.Params{"resource": gvr.Resource})
}

// stripObject keeps what change events need of an object: its name,
// namespace, uid and resource version.
func stripObject(obj any) (any, error) {
	if _, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		return obj, nil
	}
	m, err := meta.Accessor(obj)
	if err != nil {
		return obj, nil
	}
	var typeMeta metav1.TypeMeta
	if t, err := meta.TypeAccessor(obj); err == nil {
		typeMeta = metav1.TypeMeta{APIVersion: t.GetAPIVersion(), Kind: t.GetKind()}
	}
	return &metav1.PartialObjectMetadata{
		TypeMeta: typeMeta,
		ObjectMeta: metav1.ObjectMeta{
			Name: m.GetName(), Namespace: m.GetNamespace(), UID: m.GetUID(), ResourceVersion: m.GetResourceVersion(),
		},
	}, nil
}

func namespaceOf(obj any) string {
	if tomb, ok := obj.(cache.DeletedFinalStateUnknown); ok {
		ns, _, _ := cache.SplitMetaNamespaceKey(tomb.Key)
		return ns
	}
	if m, err := meta.Accessor(obj); err == nil {
		return m.GetNamespace()
	}
	return ""
}

func resourceVersion(obj any) string {
	if m, err := meta.Accessor(obj); err == nil {
		return m.GetResourceVersion()
	}
	return ""
}
