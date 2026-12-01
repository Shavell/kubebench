package kube

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/kube/kubetest"
	"kubebench/internal/reason"
	"kubebench/internal/store"
)

// claimsAt is ResourceClaim (a versioned catalog type) at version.
func claimsAt(version string) kubetest.Kind {
	return kubetest.Kind{GVK: schema.GroupVersionKind{Group: "resource.k8s.io", Version: version, Kind: "ResourceClaim"}, Resource: "resourceclaims", Namespaced: true}
}

// servingRuntime is a runtime whose cluster serves kinds and holds objects.
func servingRuntime(kinds []kubetest.Kind, objects ...*unstructured.Unstructured) (*Runtime, *fake.Clientset, *dynamicfake.FakeDynamicClient) {
	cs := fake.NewClientset()
	cs.Fake.Resources = kubetest.Resources(kinds)
	dyn := kubetest.NewDynamic(kinds, objects...)
	return NewRuntimeForTest(store.Cluster{ID: 1, Name: "test"}, cs, dyn), cs, dyn
}

// claimsNotServed is the error of a cluster serving no version of
// ResourceClaim.
var claimsNotServed = &OpError{Kind: OpUnavailable, Code: reasonNotServed, Params: reason.Params{
	"kind": "ResourceClaim", "group": "resource.k8s.io", "versions": "v1, v1beta2, v1beta1",
}}

// Every versioned catalog type names its newest version in the catalog.
func TestCatalogVersionsMatchTheCatalog(t *testing.T) {
	keys := make([]string, 0, len(catalogVersions))
	for key := range catalogVersions {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			entry, ok := Catalog[key]
			if !ok {
				t.Fatal("no catalog entry")
			}
			if versions := catalogVersions[key]; len(versions) == 0 || entry.GVR.Version != versions[0] {
				t.Fatalf("catalog version %s, versions %v", entry.GVR.Version, versions)
			}
		})
	}
}

func TestCatalogResource(t *testing.T) {
	t.Run("an unknown key", func(t *testing.T) {
		rt, _, _ := servingRuntime(nil)
		_, err := rt.CatalogResource("gadgets")
		if !apierrors.IsBadRequest(err) || err.Error() != `unknown resource "gadgets"` {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("a type of one version", func(t *testing.T) {
		rt, _, _ := servingRuntime(nil)
		entry, err := rt.CatalogResource("configmaps")
		if err != nil {
			t.Fatal(err)
		}
		if want := Catalog["configmaps"]; entry != want {
			t.Fatalf("entry = %+v, want %+v", entry, want)
		}
	})
	for _, tc := range []struct {
		name   string
		served []string
		want   string
	}{
		{"a versioned type at its newest version", []string{"v1", "v1beta2"}, "v1"},
		{"a versioned type served at two older versions", []string{"v1beta2", "v1beta1"}, "v1beta2"},
		{"a versioned type served at its oldest version", []string{"v1beta1"}, "v1beta1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var kinds []kubetest.Kind
			for _, v := range tc.served {
				kinds = append(kinds, claimsAt(v))
			}
			rt, _, _ := servingRuntime(kinds)
			entry, err := rt.CatalogResource("resourceclaims")
			if err != nil {
				t.Fatal(err)
			}
			want := ResourceType{Key: "resourceclaims", Kind: "ResourceClaim", GVR: gvr("resource.k8s.io", tc.want, "resourceclaims"), Namespaced: true}
			if entry != want {
				t.Fatalf("entry = %+v, want %+v", entry, want)
			}
		})
	}
	t.Run("a versioned type served in none of its versions", func(t *testing.T) {
		rt, _, _ := servingRuntime(kubetest.Kinds)
		_, err := rt.CatalogResource("resourceclaims")
		if !reflect.DeepEqual(err, claimsNotServed) {
			t.Fatalf("error = %#v", err)
		}
		if want := "the cluster does not serve ResourceClaim (resource.k8s.io, versions v1, v1beta2, v1beta1): it needs a newer Kubernetes version, or the API enabled on its API server"; err.Error() != want {
			t.Fatalf("message = %q", err)
		}
	})
	t.Run("a version served after discovery was cached", func(t *testing.T) {
		rt, cs, _ := servingRuntime(kubetest.Kinds)
		if _, _, err := rt.ResolveKind("v1", "ConfigMap"); err != nil { // caches discovery
			t.Fatal(err)
		}
		cs.Fake.Resources = kubetest.Resources(append(slices.Clone(kubetest.Kinds), claimsAt("v1beta2")))
		entry, err := rt.CatalogResource("resourceclaims")
		if err != nil {
			t.Fatal(err)
		}
		if want := gvr("resource.k8s.io", "v1beta2", "resourceclaims"); entry.GVR != want {
			t.Fatalf("GVR = %v, want %v", entry.GVR, want)
		}
	})
	t.Run("discovery failing", func(t *testing.T) {
		rt, cs, _ := servingRuntime(kubetest.Kinds)
		down := errors.New("discovery down")
		cs.PrependReactor("get", "group", func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, down })
		_, err := rt.CatalogResource("resourceclaims")
		if !errors.Is(err, down) {
			t.Fatalf("error = %v", err)
		}
	})
}

func TestListGenericOfAVersionedType(t *testing.T) {
	t.Run("the version the cluster serves", func(t *testing.T) {
		claim := kubetest.Object("resource.k8s.io/v1beta2", "ResourceClaim", "ml", "gpu", nil)
		rt, _, _ := servingRuntime([]kubetest.Kind{claimsAt("v1beta2"), claimsAt("v1beta1")}, claim)
		list, cut, err := rt.ListGeneric(context.Background(), "resourceclaims", "ml", 0)
		if err != nil {
			t.Fatal(err)
		}
		// ListGeneric sets a top-level managedFields: null on every item.
		want := []map[string]any{{
			"apiVersion": "resource.k8s.io/v1beta2", "kind": "ResourceClaim",
			"metadata": map[string]any{"name": "gpu", "namespace": "ml"}, "managedFields": nil,
		}}
		if !reflect.DeepEqual(list, want) {
			t.Fatalf("list = %v, want %v", list, want)
		}
		if cut != nil {
			t.Fatalf("cut = %+v", cut)
		}
	})
	t.Run("a cluster serving none of its versions", func(t *testing.T) {
		rt, _, dyn := servingRuntime(kubetest.Kinds)
		_, _, err := rt.ListGeneric(context.Background(), "resourceclaims", "ml", 0)
		if !reflect.DeepEqual(err, claimsNotServed) {
			t.Fatalf("error = %#v", err)
		}
		if a := dyn.Actions(); len(a) != 0 {
			t.Fatalf("the cluster was asked: %v", a)
		}
	})
}

func TestGetGenericOfAVersionedType(t *testing.T) {
	t.Run("the version the cluster serves", func(t *testing.T) {
		claim := kubetest.Object("resource.k8s.io/v1beta1", "ResourceClaim", "ml", "gpu", nil)
		rt, _, _ := servingRuntime([]kubetest.Kind{claimsAt("v1beta1")}, claim)
		obj, err := rt.GetGeneric(context.Background(), "resourceclaims", "ml", "gpu")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(obj, claim.Object) {
			t.Fatalf("object = %v, want %v", obj, claim.Object)
		}
	})
	t.Run("a cluster serving none of its versions", func(t *testing.T) {
		rt, _, dyn := servingRuntime(kubetest.Kinds)
		_, err := rt.GetGeneric(context.Background(), "resourceclaims", "ml", "gpu")
		if !reflect.DeepEqual(err, claimsNotServed) {
			t.Fatalf("error = %#v", err)
		}
		if a := dyn.Actions(); len(a) != 0 {
			t.Fatalf("the cluster was asked: %v", a)
		}
	})
}
