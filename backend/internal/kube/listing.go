package kube

import (
	"context"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/metadata"

	"kubebench/internal/watch"
)

// listChunk is the page size of the lists KubeBench reads for its views,
// as client-go's pager uses: a large list arrives in several smaller
// responses instead of one that the API server must build at once.
const listChunk = 500

// Truncated says that a list read with a limit left objects out.
type Truncated struct {
	// Remaining is how many objects were left out, or -1 when the cluster
	// did not say (it reports no count for some lists).
	Remaining int64
}

// ListFilter narrows the list of a view (design §4.4, "Lists") to the
// object of one name (a metadata.name field selector) and to the objects
// a label selector matches; both are sent with every page, so the watch
// cache answers with the matches only. The zero value filters nothing.
type ListFilter struct {
	Name          string
	LabelSelector string
}

// apply sets f's selectors on opts, with the field selector field ("" =
// none) as a further requirement.
func (f ListFilter) apply(opts *metav1.ListOptions, field string) {
	if f.Name != "" {
		name := fields.OneTermEqualSelector("metadata.name", f.Name).String()
		if field == "" {
			field = name
		} else {
			field += "," + name
		}
	}
	opts.FieldSelector = field
	opts.LabelSelector = f.LabelSelector
}

// listPage lists one page of a resource with opts.
type listPage[T any] func(ctx context.Context, opts metav1.ListOptions) ([]T, metav1.ListMeta, error)

// pagedList reads a list for a view (design §4.4, "Lists") in pages of
// listChunk. Without a limit it reads the API server's watch cache
// (resourceVersion "0": no quorum read from etcd; the result may lag the
// latest write by moments, which live updates correct). With limit > 0 it
// names no resourceVersion, since the watch cache ignores limit for
// resourceVersion "0" and would build the whole list: a current API server
// then answers from its cache with at most the page asked for, an older
// one reads the page from etcd. It returns at most limit objects; then
// Truncated says how many were left out. A continue token that expired
// while paging (410 Gone) restarts the list once: unpaged from the watch
// cache without a limit, as the first page with one.
func pagedList[T any](ctx context.Context, limit int, page listPage[T]) ([]T, *Truncated, error) {
	var out []T
	first := metav1.ListOptions{ResourceVersion: "0", Limit: listChunk}
	if limit > 0 {
		first = metav1.ListOptions{Limit: chunkSize(limit, 0)}
	}
	opts := first
	restarted := false
	for {
		items, meta, err := page(ctx, opts)
		if err != nil {
			if opts.Continue != "" && apierrors.IsResourceExpired(err) && !restarted {
				restarted = true
				out = out[:0]
				opts = first
				if limit == 0 {
					opts = metav1.ListOptions{ResourceVersion: "0"}
				}
				continue
			}
			return nil, nil, err
		}
		if limit > 0 && len(out)+len(items) >= limit {
			// The cluster may serve more than asked: a watch cache that
			// cannot page answers with the whole list.
			extra := int64(len(out) + len(items) - limit)
			out = append(out, items[:limit-len(out)]...)
			switch {
			case meta.Continue == "" && extra == 0:
				return out, nil, nil
			case meta.Continue == "":
				return out, &Truncated{Remaining: extra}, nil
			case meta.RemainingItemCount != nil:
				return out, &Truncated{Remaining: extra + *meta.RemainingItemCount}, nil
			default:
				return out, &Truncated{Remaining: -1}, nil
			}
		}
		out = append(out, items...)
		if meta.Continue == "" {
			return out, nil, nil
		}
		// A continuation names its snapshot: no resourceVersion with it.
		opts = metav1.ListOptions{Continue: meta.Continue, Limit: chunkSize(limit, len(out))}
	}
}

// scanList reads a complete list as pagedList does without a limit (from
// the watch cache, in pages of listChunk) but hands each page to visit
// instead of keeping it, so a caller that needs a few objects of a long
// list holds only those; reset is called before an expired continue
// token's restart, which reads the list once more, unpaged.
func scanList[T any](ctx context.Context, page listPage[T], reset func(), visit func([]T)) error {
	opts := metav1.ListOptions{ResourceVersion: "0", Limit: listChunk}
	restarted := false
	for {
		items, meta, err := page(ctx, opts)
		if err != nil {
			if opts.Continue != "" && apierrors.IsResourceExpired(err) && !restarted {
				restarted = true
				reset()
				opts = metav1.ListOptions{ResourceVersion: "0"}
				continue
			}
			return err
		}
		visit(items)
		if meta.Continue == "" {
			return nil
		}
		opts = metav1.ListOptions{Continue: meta.Continue, Limit: listChunk}
	}
}

// chunkSize is the page size for the next page of a list of at most limit
// objects (0 = no limit) of which have are read.
func chunkSize(limit, have int) int64 {
	if limit > 0 && limit-have < listChunk {
		return int64(limit - have)
	}
	return listChunk
}

// mayUseHubCache reports whether r's caller may read what the watch hub's
// informer of topic knows about namespace: always with the stored
// credential, for a view when its user may list the resource there.
func (r *Runtime) mayUseHubCache(ctx context.Context, topic, namespace string) bool {
	if r.identity == nil {
		return true
	}
	resource, group := watch.SplitTopic(topic)
	_, namespaced, err := r.ResolveResource(ctx, group, resource)
	if err != nil {
		return false
	}
	if !namespaced {
		namespace = ""
	}
	ok, err := r.Allowed(ctx, AccessCheck{Verb: "list", Group: group, Resource: resource, Namespace: namespace})
	return err == nil && ok
}

// CountObjects counts the objects of a live-update topic's resource
// ("pods", "deployments.apps") in namespace ("" = all; ignored for
// cluster-scoped resources). The cache of the hub's informer answers when
// one runs live (Hub.Count); otherwise the objects' metadata is listed
// from the watch cache and counted (falling back to full objects via the
// dynamic client for aggregated APIs that reject metadata-only lists),
// stopping at the first page when the cluster reports the remaining
// count. A resource the cluster does not serve counts 0, as ListGeneric
// lists it empty. A user's view (§7.20) uses the informer's cache, which
// the stored credential filled, only when its user may list the resource
// there; otherwise it lists as the user, who gets the cluster's refusal.
func (r *Runtime) CountObjects(ctx context.Context, topic, namespace string) (int, error) {
	if r.mayUseHubCache(ctx, topic, namespace) {
		if n, ok := r.watch.Count(ctx, topic, namespace); ok {
			return n, nil
		}
	}
	resource, group := watch.SplitTopic(topic)
	gvr, namespaced, err := r.ResolveResource(ctx, group, resource)
	if meta.IsNoMatchError(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !namespaced {
		namespace = ""
	}
	var res metadata.ResourceInterface = r.meta.Resource(gvr)
	if namespace != "" {
		res = r.meta.Resource(gvr).Namespace(namespace)
	}
	n, err := countPaged(ctx, func(ctx context.Context, opts metav1.ListOptions) (int, metav1.ListMeta, error) {
		l, err := res.List(ctx, opts)
		if err != nil {
			return 0, metav1.ListMeta{}, err
		}
		return len(l.Items), l.ListMeta, nil
	})
	if apierrors.IsNotAcceptable(err) || apierrors.IsUnsupportedMediaType(err) {
		// An aggregated API that cannot list metadata only.
		var dyn dynamic.ResourceInterface = r.Dyn.Resource(gvr)
		if namespace != "" {
			dyn = r.Dyn.Resource(gvr).Namespace(namespace)
		}
		n, err = countPaged(ctx, func(ctx context.Context, opts metav1.ListOptions) (int, metav1.ListMeta, error) {
			l, err := dyn.List(ctx, opts)
			if err != nil {
				return 0, metav1.ListMeta{}, err
			}
			return len(l.Items), metav1.ListMeta{Continue: l.GetContinue(), RemainingItemCount: l.GetRemainingItemCount()}, nil
		})
	}
	if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
		return 0, nil
	}
	return n, err
}

// countPaged counts a list page by page as pagedList reads a limited
// list: without a resourceVersion, so that the API server honours the
// page limit and reports remainingItemCount (a watch-cache read with
// resourceVersion "0" ignores limit and returns every object without a
// count), and stops after the first page when it does.
func countPaged(ctx context.Context, page func(ctx context.Context, opts metav1.ListOptions) (int, metav1.ListMeta, error)) (int, error) {
	opts := metav1.ListOptions{Limit: listChunk}
	n := 0
	restarted := false
	for {
		got, lm, err := page(ctx, opts)
		if err != nil {
			if opts.Continue != "" && apierrors.IsResourceExpired(err) && !restarted {
				restarted = true
				n = 0
				opts = metav1.ListOptions{Limit: listChunk}
				continue
			}
			return 0, err
		}
		n += got
		switch {
		case lm.Continue == "":
			return n, nil
		case lm.RemainingItemCount != nil:
			return n + int(*lm.RemainingItemCount), nil
		}
		opts = metav1.ListOptions{Continue: lm.Continue, Limit: listChunk}
	}
}
