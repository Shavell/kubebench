package kube

import (
	"context"
	"log"
	"math/rand/v2"
	"slices"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The capability probe (§7.16) checks what the cluster serves and what
// the credential may do. A check the cluster answers with no (403, an
// access review that says no, a resource that is not served) is final; a
// check that fails otherwise (the network, a 5xx, a timeout, a 401) leaves
// its capability unchecked, false for now, and the probe runs again in
// the background until it could check everything or the runtime (or the
// view) is closed.

// probeTimeout bounds one run of the probe.
const probeTimeout = 20 * time.Second

// Capabilities a probe run may leave unchecked.
const (
	probeCRDs           = "crds"
	probeHelm           = "helm"
	probeExec           = "exec"
	probeListNamespaces = "listNamespaces"
	probeOptional       = "optionalResources"
)

// ProbeRefreshAfter is how old an incomplete probe result must be before
// Reprobe runs the probe again at once.
const ProbeRefreshAfter = 15 * time.Second

// probeRetryDelay is the pause before the probe runs again after attempt
// (the first is 0) left capabilities unchecked: 15 s, doubling up to
// 5 min, each with up to a fifth less at random so that many runtimes do
// not retry in step.
func probeRetryDelay(attempt int) time.Duration {
	d := 15 * time.Second
	for range attempt {
		if d >= 5*time.Minute {
			break
		}
		d *= 2
	}
	d = min(d, 5*time.Minute)
	return d - rand.N(d/5)
}

// probeLoop runs the probe, and again after probeDelay while it leaves
// capabilities unchecked, until the runtime or the view is closed. The
// first run closes probed.
func (r *Runtime) probeLoop() {
	for attempt := 0; ; attempt++ {
		if r.probeAndRecord() {
			return
		}
		timer := time.NewTimer(r.probeDelay(attempt))
		select {
		case <-timer.C:
		case <-r.probeWake:
			timer.Stop()
		case <-r.probeStop:
			timer.Stop()
			return
		case <-r.stop:
			timer.Stop()
			return
		}
	}
}

// probeAndRecord runs the probe once and records its result, keeping for
// each capability it could not check what an earlier run found. It
// reports whether everything was checked.
func (r *Runtime) probeAndRecord() bool {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	caps, incomplete := r.probeOnce(ctx)

	r.capsMu.Lock()
	first := !r.isProbedLocked()
	if !first {
		caps = keepUnchecked(r.caps, caps, incomplete)
	}
	caps.ProbeIncomplete = len(incomplete) > 0
	r.caps, r.incomplete, r.probedAt = caps, incomplete, time.Now()
	r.markProbedLocked()
	r.capsMu.Unlock()

	user := ""
	if r.identity != nil {
		user = " user=" + r.identity.User
	}
	log.Printf("[capabilities] cluster=%s%s crds=%v helm=%v%v exec=%v%v namespaces=%v optional=%v unchecked=%v",
		r.Cluster.Name, user, caps.CRDs, caps.Helm, caps.HelmNamespaces, caps.Exec, caps.ExecNamespaces,
		caps.ListNamespaces, caps.OptionalResources, incomplete)
	return len(incomplete) == 0
}

// probeOnce checks the capabilities and returns them with the keys of
// those it could not check.
func (r *Runtime) probeOnce(ctx context.Context) (Capabilities, []string) {
	caps := Capabilities{}
	var incomplete []string

	_, err := r.Dyn.Resource(crdGVR).List(ctx, metav1.ListOptions{Limit: 1})
	switch {
	case err == nil:
		caps.CRDs = true
	case !refused(err) && !apierrors.IsNotFound(err) && !meta.IsNoMatchError(err):
		incomplete = append(incomplete, probeCRDs)
	}

	// Helm needs the release secrets; probing a list in all namespaces
	// covers both the SDK availability and RBAC. Without it, and for exec,
	// probeNamespaces checks the cluster's namespaces one by one (§7.16).
	_, helmErr := r.CS.CoreV1().Secrets("").List(ctx, metav1.ListOptions{
		LabelSelector: "owner=helm", Limit: 1,
	})
	incomplete = append(incomplete, probeNamespaces(ctx, r.CS, &r.Cluster, helmErr == nil, &caps)...)
	if helmErr != nil && !refused(helmErr) && !caps.Helm && !slices.Contains(incomplete, probeHelm) {
		incomplete = append(incomplete, probeHelm)
	}
	// A view reports what its user may do; what the cluster serves is the
	// runtime's finding (see Caps).
	if r.identity == nil {
		served, err := servedOptional(ctx, r.disc)
		caps.OptionalResources = served
		if err != nil {
			incomplete = append(incomplete, probeOptional)
		}
	}
	return caps, incomplete
}

// keepUnchecked returns next with the capabilities of incomplete taken
// from prev, which an earlier run checked or also left unchecked.
func keepUnchecked(prev, next Capabilities, incomplete []string) Capabilities {
	for _, key := range incomplete {
		switch key {
		case probeCRDs:
			next.CRDs = prev.CRDs
		case probeHelm:
			next.Helm, next.HelmNamespaces = prev.Helm, prev.HelmNamespaces
		case probeExec:
			next.Exec, next.ExecNamespaces = prev.Exec, prev.ExecNamespaces
		case probeListNamespaces:
			next.ListNamespaces = prev.ListNamespaces
		case probeOptional:
			next.OptionalResources = prev.OptionalResources
		}
	}
	return next
}

// Reprobe asks for the probe to run again now when its last result left
// capabilities unchecked and is older than ProbeRefreshAfter (the probe
// retries on its own, less often over time); it does not wait. /api/info
// calls it, so that a reload shows a recovered cluster's capabilities. A
// user's view also asks the runtime, whose probe finds the served
// optional resources.
func (r *Runtime) Reprobe() {
	if r.identity != nil && r.owner != nil && r.owner != r {
		r.owner.Reprobe()
	}
	r.capsMu.RLock()
	due := r.isProbedLocked() && len(r.incomplete) > 0 && time.Since(r.probedAt) >= ProbeRefreshAfter
	r.capsMu.RUnlock()
	if !due || r.probeWake == nil {
		return
	}
	select {
	case r.probeWake <- struct{}{}:
	default:
	}
}

// isProbedLocked reports whether the first probe finished; capsMu is held.
func (r *Runtime) isProbedLocked() bool {
	select {
	case <-r.probed:
		return true
	default:
		return false
	}
}

// markProbedLocked closes probed unless it is closed; capsMu is held for
// writing.
func (r *Runtime) markProbedLocked() {
	if !r.isProbedLocked() {
		close(r.probed)
	}
}
