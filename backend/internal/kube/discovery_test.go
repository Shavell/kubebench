package kube

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	metafake "k8s.io/client-go/metadata/fake"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/store"
)

func fakeCRDMeta(objects ...runtime.Object) *metafake.FakeMetadataClient {
	scheme := metafake.NewTestScheme()
	_ = metav1.AddMetaToScheme(scheme)
	return metafake.NewSimpleMetadataClient(scheme, objects...)
}

func crdMeta(name, resourceVersion string) *metav1.PartialObjectMetadata {
	return &metav1.PartialObjectMetadata{
		TypeMeta:   metav1.TypeMeta{APIVersion: "apiextensions.k8s.io/v1", Kind: "CustomResourceDefinition"},
		ObjectMeta: metav1.ObjectMeta{Name: name, ResourceVersion: resourceVersion},
	}
}

// A version removed from a CRD is no miss (the group still resolves), so
// only the CRD watch makes discovery forget it.
func TestCRDChangeInvalidatesDiscovery(t *testing.T) {
	rt, disc := testRuntime(t)
	defer rt.Close()
	widgets := func(version string) *metav1.APIResourceList {
		return &metav1.APIResourceList{
			GroupVersion: "example.com/" + version,
			APIResources: []metav1.APIResource{{Name: "widgets", Kind: "Widget", Namespaced: true}},
		}
	}
	disc.Resources = append(disc.Resources, widgets("v2"), widgets("v1"))
	if gvr, _, err := rt.ResolveResource(context.Background(), "example.com", "widgets"); err != nil || gvr.Version != "v2" {
		t.Fatalf("before: %v, %v", gvr, err)
	}
	// v2 is removed; the cached discovery still has it.
	disc.Resources = slices.DeleteFunc(disc.Resources, func(l *metav1.APIResourceList) bool {
		return l.GroupVersion == "example.com/v2"
	})
	if gvr, _, _ := rt.ResolveResource(context.Background(), "example.com", "widgets"); gvr.Version != "v2" {
		t.Fatalf("discovery was refreshed without a CRD change: %v", gvr)
	}

	m := fakeCRDMeta(crdMeta("widgets.example.com", "1"))
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		rt.watchCRDs(stop, m)
	}()
	defer func() {
		close(stop)
		<-done
	}()
	deadline := time.Now().Add(5 * time.Second)
	for rv := 2; ; rv++ {
		// An update before the informer synced counts as initial state:
		// update until one is seen.
		if _, err := m.Resource(crdGVR).(metafake.MetadataClient).UpdateFake(
			crdMeta("widgets.example.com", strconv.Itoa(rv)), metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
		if gvr, _, err := rt.ResolveResource(context.Background(), "example.com", "widgets"); err == nil && gvr.Version == "v1" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the CRD change did not refresh discovery")
		}
	}
}

// Without access to CRDs the watch gives up at once.
func TestCRDWatchDeniedStops(t *testing.T) {
	rt, _ := testRuntime(t)
	defer rt.Close()
	m := fakeCRDMeta()
	m.PrependReactor("list", "customresourcedefinitions", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "customresourcedefinitions"}, "", errors.New("RBAC"))
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		rt.watchCRDs(make(chan struct{}), m)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the denied CRD watch kept running")
	}
}

// An API server (or a proxy before it) that never answers discovery holds
// up resource lookups for a bounded time only, concurrent ones included,
// and not the watch hub's resolution of a topic either.
func TestDiscoveryHangIsBounded(t *testing.T) {
	defer func(d time.Duration) { discoveryTimeout = d }(discoveryTimeout)
	discoveryTimeout = 50 * time.Millisecond
	release := make(chan struct{})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"kind":"APIVersions","versions":["v1"],"serverAddressByClientCIDRs":[]}`))
		case "/apis":
			select {
			case <-release:
			case <-r.Context().Done():
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	defer close(release)
	kubeconfig := "apiVersion: v1\nkind: Config\nclusters:\n- name: c\n  cluster:\n    server: " + api.URL +
		"\ncontexts:\n- name: c\n  context:\n    cluster: c\n    user: u\ncurrent-context: c\nusers:\n- name: u\n  user:\n    token: t\n"
	rt, err := newRuntime(store.Cluster{ID: 1, Name: "hung", Source: store.SourceKubeconfig, Kubeconfig: kubeconfig}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	errs := make(chan error, 3)
	for range 2 {
		go func() {
			_, _, err := rt.ResolveResource(context.Background(), "apps", "deployments")
			errs <- err
		}()
	}
	go func() {
		_, err := rt.resolveTopic(context.Background(), "deployments.apps")
		errs <- err
	}()
	for range 3 {
		select {
		case err := <-errs:
			if err == nil {
				t.Fatal("a lookup succeeded without discovery")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a lookup waited for discovery without bound")
		}
	}
}

// A credential the cluster does not accept for a while (401, e.g. while a
// cloud token is renewed) does not end the CRD watch: it is retried.
func TestCRDWatchRetriesUnauthorized(t *testing.T) {
	rt, _ := testRuntime(t)
	defer rt.Close()
	m := fakeCRDMeta()
	var lists atomic.Int32
	m.PrependReactor("list", "customresourcedefinitions", func(k8stesting.Action) (bool, runtime.Object, error) {
		if lists.Add(1) == 1 {
			return true, nil, apierrors.NewUnauthorized("token expired")
		}
		return false, nil, nil
	})
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		rt.watchCRDs(stop, m)
	}()
	defer func() {
		close(stop)
		<-done
	}()
	deadline := time.After(5 * time.Second)
	for lists.Load() < 2 {
		select {
		case <-done:
			t.Fatal("the CRD watch gave up after a 401")
		case <-deadline:
			t.Fatal("the CRD watch did not list again")
		case <-time.After(10 * time.Millisecond):
		}
	}
}
