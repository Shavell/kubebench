package kube

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	authv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/store"
)

// probeCluster is a fake cluster for the capability probe: while down it
// fails every check with a 503, while refusing it answers every check
// with no (403, or an access review that says no), otherwise it allows
// everything and serves CRDs.
type probeCluster struct {
	down, refusing atomic.Bool
	reviews        atomic.Int32
}

func (p *probeCluster) runtime(t *testing.T) *Runtime {
	t.Helper()
	unavailable := func() error { return apierrors.NewServiceUnavailable("the API server is restarting") }
	forbidden := func(resource string) error {
		return apierrors.NewForbidden(schema.GroupResource{Resource: resource}, "", errors.New("RBAC"))
	}
	cs := fake.NewClientset()
	cs.PrependReactor("create", "selfsubjectaccessreviews", func(a k8stesting.Action) (bool, runtime.Object, error) {
		p.reviews.Add(1)
		if p.down.Load() {
			return true, nil, unavailable()
		}
		review := a.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview)
		review.Status.Allowed = !p.refusing.Load()
		return true, review, nil
	})
	cs.PrependReactor("list", "*", func(a k8stesting.Action) (bool, runtime.Object, error) {
		switch {
		case p.down.Load():
			return true, nil, unavailable()
		case p.refusing.Load():
			return true, nil, forbidden(a.GetResource().Resource)
		}
		return false, nil, nil
	})
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{crdGVR: "CustomResourceDefinitionList"})
	dyn.PrependReactor("list", "customresourcedefinitions", func(k8stesting.Action) (bool, runtime.Object, error) {
		switch {
		case p.down.Load():
			return true, nil, unavailable()
		case p.refusing.Load():
			return true, nil, forbidden("customresourcedefinitions")
		}
		return true, &unstructured.UnstructuredList{}, nil
	})
	rt := NewRuntimeForTest(testCluster(), cs, dyn)
	rt.probed = make(chan struct{}) // pending, as on a fresh runtime
	rt.probeDelay = func(int) time.Duration { return time.Millisecond }
	return rt
}

func testCluster() store.Cluster { return store.Cluster{ID: 1, Name: "test"} }

// startProbe runs rt's probe loop as a fresh runtime does and returns a
// channel closed when the loop ended.
func startProbe(t *testing.T, rt *Runtime) <-chan struct{} {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		rt.probeLoop()
	}()
	wait, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rt.WaitProbed(wait); err != nil {
		t.Fatal(err)
	}
	return done
}

func waitDone(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal(what)
	}
}

// A cluster that fails the first probe (a VPN not up yet, a control plane
// upgrade) gets its capabilities once it answers, without a new runtime.
func TestProbeRetriesUntilComplete(t *testing.T) {
	p := &probeCluster{}
	p.down.Store(true)
	rt := p.runtime(t)
	defer rt.Close()
	done := startProbe(t, rt)
	if caps := rt.Caps(); !caps.ProbeIncomplete || caps.Exec || caps.CRDs || caps.Helm {
		t.Fatalf("while down = %+v", caps)
	}
	p.down.Store(false)
	waitDone(t, done, "the probe kept retrying after it could check everything")
	caps := rt.Caps()
	if caps.ProbeIncomplete || !caps.Exec || !caps.CRDs || !caps.Helm || !caps.ListNamespaces {
		t.Fatalf("after recovery = %+v", caps)
	}
}

// Refusals are answers: the probe is complete and not retried.
func TestProbeRefusalIsFinal(t *testing.T) {
	p := &probeCluster{}
	p.refusing.Store(true)
	rt := p.runtime(t)
	defer rt.Close()
	done := startProbe(t, rt)
	waitDone(t, done, "a refused probe was retried")
	if caps := rt.Caps(); caps.ProbeIncomplete || caps.Exec || caps.CRDs || caps.Helm || caps.ListNamespaces {
		t.Fatalf("refused = %+v", caps)
	}
}

// Closing the runtime (or a view) ends the retries.
func TestProbeRetriesEndWithClose(t *testing.T) {
	p := &probeCluster{}
	p.down.Store(true)
	rt := p.runtime(t)
	done := startProbe(t, rt)
	rt.Close()
	waitDone(t, done, "the probe kept retrying after Close")
	if caps := rt.Caps(); !caps.ProbeIncomplete {
		t.Fatalf("caps = %+v", caps)
	}
}

// A retry that still cannot check a capability keeps what an earlier run
// found, and Reprobe runs a due retry at once.
func TestReprobeKeepsCheckedCapabilities(t *testing.T) {
	p := &probeCluster{}
	rt := p.runtime(t)
	defer rt.Close()
	rt.probeDelay = func(int) time.Duration { return time.Hour }
	done := startProbe(t, rt)
	waitDone(t, done, "a complete probe was retried")
	if caps := rt.Caps(); !caps.Exec || caps.ProbeIncomplete {
		t.Fatalf("first = %+v", caps)
	}

	// The cluster fails from now on.
	p.down.Store(true)
	done = startProbe(t, rt)
	deadline := time.Now().Add(5 * time.Second)
	for !rt.Caps().ProbeIncomplete {
		if time.Now().After(deadline) {
			t.Fatal("the second probe did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	if caps := rt.Caps(); !caps.Exec || !caps.Helm || !caps.CRDs || !caps.ListNamespaces {
		t.Fatalf("an unchecked capability lost what was found before: %+v", caps)
	}
	reviews := p.reviews.Load()
	rt.Reprobe() // too recent: nothing happens
	rt.capsMu.Lock()
	rt.probedAt = time.Now().Add(-ProbeRefreshAfter)
	rt.capsMu.Unlock()
	p.down.Store(false)
	rt.Reprobe()
	waitDone(t, done, "Reprobe did not run the retry")
	if caps := rt.Caps(); caps.ProbeIncomplete || p.reviews.Load() == reviews {
		t.Fatalf("after Reprobe = %+v", caps)
	}
}

func TestProbeRetryDelay(t *testing.T) {
	for attempt, want := range []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute} {
		if d := probeRetryDelay(attempt); d > want || d < want-want/5 {
			t.Errorf("attempt %d: %s, want %s less up to a fifth", attempt, d, want)
		}
	}
}

// A view reports the optional resources the runtime finds now.
func TestViewReadsOwnersOptionalResources(t *testing.T) {
	rt, _ := testRuntime(t)
	view := &Runtime{identity: &Identity{User: "kubebench:alice"}, shared: rt.shared, probed: make(chan struct{})}
	rt.setCaps(Capabilities{OptionalResources: []string{"routes"}})
	if got := view.Caps().OptionalResources; !slices.Equal(got, []string{"routes"}) {
		t.Fatalf("view = %v", got)
	}
	rt.setCaps(Capabilities{OptionalResources: []string{"routes", "builds"}, ProbeIncomplete: true})
	if got := view.Caps(); !slices.Equal(got.OptionalResources, []string{"routes", "builds"}) || !got.ProbeIncomplete {
		t.Fatalf("view after the runtime's retry = %+v", got)
	}
}
