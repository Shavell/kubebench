package kube

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"

	"kubebench/internal/kube/kubetest"
	"kubebench/internal/store"
)

// Every versioned catalog type names its newest version in the catalog.
func TestCatalogVersionsMatchTheCatalog(t *testing.T) {
	for key, versions := range catalogVersions {
		entry, ok := Catalog[key]
		if !ok {
			t.Errorf("%s has versions but no catalog entry", key)
			continue
		}
		if len(versions) == 0 || entry.GVR.Version != versions[0] {
			t.Errorf("%s: catalog version %s, versions %v", key, entry.GVR.Version, versions)
		}
	}
}

// A versioned type is read at the newest version the cluster serves; a
// cluster serving none of them refuses the list as unavailable instead of
// answering an empty one.
func TestVersionedCatalogTypesFollowTheServedVersion(t *testing.T) {
	claims := kubetest.Kind{GVK: schema.GroupVersionKind{Group: "resource.k8s.io", Version: "v1beta2", Kind: "ResourceClaim"}, Resource: "resourceclaims", Namespaced: true}
	oldClaims := kubetest.Kind{GVK: schema.GroupVersionKind{Group: "resource.k8s.io", Version: "v1beta1", Kind: "ResourceClaim"}, Resource: "resourceclaims", Namespaced: true}
	classes := kubetest.Kind{GVK: schema.GroupVersionKind{Group: "resource.k8s.io", Version: "v1beta2", Kind: "DeviceClass"}, Resource: "deviceclasses"}
	kinds := []kubetest.Kind{claims, oldClaims, classes}
	cs := fake.NewClientset()
	cs.Fake.Resources = kubetest.Resources(kinds)
	dyn := kubetest.NewDynamic(kinds,
		kubetest.Object("resource.k8s.io/v1beta2", "ResourceClaim", "ml", "gpu", nil),
		kubetest.Object("resource.k8s.io/v1beta2", "DeviceClass", "", "gpu.example.com", nil),
	)
	rt := NewRuntimeForTest(store.Cluster{ID: 1, Name: "test"}, cs, dyn)
	ctx := context.Background()

	entry, err := rt.CatalogResource("resourceclaims")
	if err != nil || entry.GVR != claims.GVR() || !entry.Namespaced {
		t.Fatalf("CatalogResource = %+v, %v; want %v", entry, err, claims.GVR())
	}
	list, _, err := rt.ListGeneric(ctx, "resourceclaims", "ml", 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListGeneric = %v, %v", list, err)
	}
	if _, err := rt.GetGeneric(ctx, "deviceclasses", "", "gpu.example.com"); err != nil {
		t.Fatalf("GetGeneric: %v", err)
	}

	for _, key := range []string{"mutatingadmissionpolicies", "volumeattributesclasses"} {
		_, _, err := rt.ListGeneric(ctx, key, "", 0)
		expectOpError(t, err, OpUnavailable)
	}
}
