package gateway

import (
	"errors"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func groupVersion(gv string) metav1.GroupVersionForDiscovery {
	return metav1.GroupVersionForDiscovery{GroupVersion: gv}
}

func TestVersionsOf(t *testing.T) {
	t.Run("only the preferred version", func(t *testing.T) {
		g := metav1.APIGroup{PreferredVersion: groupVersion(Group + "/v1"), Versions: []metav1.GroupVersionForDiscovery{groupVersion(Group + "/v1")}}
		equal(t, "versions", versionsOf(g), []string{Group + "/v1"})
	})
	t.Run("a preferred version listed after the others", func(t *testing.T) {
		g := metav1.APIGroup{PreferredVersion: groupVersion(Group + "/v1"), Versions: []metav1.GroupVersionForDiscovery{
			groupVersion(Group + "/v1alpha2"), groupVersion(Group + "/v1beta1"), groupVersion(Group + "/v1"),
		}}
		equal(t, "versions", versionsOf(g), []string{Group + "/v1", Group + "/v1alpha2", Group + "/v1beta1"})
	})
	t.Run("a preferred version the list does not repeat", func(t *testing.T) {
		g := metav1.APIGroup{PreferredVersion: groupVersion(Group + "/v1"), Versions: []metav1.GroupVersionForDiscovery{groupVersion(Group + "/v1beta1")}}
		equal(t, "versions", versionsOf(g), []string{Group + "/v1", Group + "/v1beta1"})
	})
}

func TestKindGVR(t *testing.T) {
	k := Kind{Resource: "httproutes", APIVersion: Group + "/v1beta1"}
	equal(t, "gvr", k.gvr(), schema.GroupVersionResource{Group: Group, Version: "v1beta1", Resource: "httproutes"})
}

func TestOrdered(t *testing.T) {
	t.Run("kinds out of display order", func(t *testing.T) {
		kinds := map[string]Kind{
			"referencegrants": {Resource: "referencegrants"}, "gateways": {Resource: "gateways"},
			"tcproutes": {Resource: "tcproutes"}, "gatewayclasses": {Resource: "gatewayclasses"},
		}
		equal(t, "ordered", ordered(kinds), []Kind{
			{Resource: "gatewayclasses"}, {Resource: "gateways"}, {Resource: "tcproutes"}, {Resource: "referencegrants"},
		})
	})
	t.Run("no kinds", func(t *testing.T) {
		equal(t, "ordered", ordered(map[string]Kind{}), []Kind{})
	})
}

func TestRouteKinds(t *testing.T) {
	t.Run("route and other kinds", func(t *testing.T) {
		kinds := map[string]Kind{
			"udproutes": {Resource: "udproutes", Route: true}, "gateways": {Resource: "gateways"},
			"httproutes": {Resource: "httproutes", Route: true},
		}
		equal(t, "routeKinds", routeKinds(kinds), []Kind{{Resource: "httproutes", Route: true}, {Resource: "udproutes", Route: true}})
	})
	t.Run("no route kinds", func(t *testing.T) {
		equal(t, "routeKinds", routeKinds(map[string]Kind{"gateways": {Resource: "gateways"}}), nil)
	})
}

func TestServedKinds(t *testing.T) {
	setup := func(resources ...*metav1.APIResourceList) *fake.Clientset {
		cs := fake.NewClientset()
		cs.Resources = resources
		return cs
	}
	type result struct {
		Kinds map[string]Kind
		Err   error
	}
	run := func(cs *fake.Clientset) result {
		kinds, err := servedKinds(cs.Discovery())
		return result{kinds, err}
	}

	t.Run("a cluster without the group", func(t *testing.T) {
		cs := setup(&metav1.APIResourceList{GroupVersion: "apps/v1", APIResources: []metav1.APIResource{{Name: "deployments", Namespaced: true}}})
		equal(t, "served", run(cs), result{Kinds: map[string]Kind{}})
	})
	t.Run("a resource served at two versions", func(t *testing.T) {
		cs := setup(
			&metav1.APIResourceList{GroupVersion: Group + "/v1", APIResources: []metav1.APIResource{{Name: "httproutes", Namespaced: true}}},
			&metav1.APIResourceList{GroupVersion: Group + "/v1beta1", APIResources: []metav1.APIResource{{Name: "httproutes", Namespaced: true}, {Name: "referencegrants", Namespaced: true}}},
		)
		equal(t, "served", run(cs), result{Kinds: map[string]Kind{
			"httproutes":      {Resource: "httproutes", Kind: "HTTPRoute", APIVersion: Group + "/v1", Namespaced: true, Route: true},
			"referencegrants": {Resource: "referencegrants", Kind: "ReferenceGrant", APIVersion: Group + "/v1beta1", Namespaced: true},
		}})
	})
	t.Run("a subresource and a resource the plugin does not know", func(t *testing.T) {
		cs := setup(&metav1.APIResourceList{GroupVersion: Group + "/v1alpha2", APIResources: []metav1.APIResource{
			{Name: "tcproutes", Namespaced: true}, {Name: "tcproutes/status", Namespaced: true}, {Name: "widgets"},
		}})
		equal(t, "served", run(cs), result{Kinds: map[string]Kind{
			"tcproutes": {Resource: "tcproutes", Kind: "TCPRoute", APIVersion: Group + "/v1alpha2", Namespaced: true, Route: true},
		}})
	})
	t.Run("a group version that is gone", func(t *testing.T) {
		cs := setup(&metav1.APIResourceList{GroupVersion: Group + "/v1", APIResources: []metav1.APIResource{{Name: "gateways", Namespaced: true}}})
		cs.PrependReactor("get", "resource", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewNotFound(schema.GroupResource{}, Group+"/v1")
		})
		equal(t, "served", run(cs), result{Kinds: map[string]Kind{}})
	})
	t.Run("groups that cannot be read", func(t *testing.T) {
		cs := setup()
		cs.PrependReactor("get", "group", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, errDiscovery
		})
		equal(t, "served", run(cs), result{Err: errDiscovery})
	})
	t.Run("a group version that cannot be read", func(t *testing.T) {
		cs := setup(&metav1.APIResourceList{GroupVersion: Group + "/v1", APIResources: []metav1.APIResource{{Name: "gateways", Namespaced: true}}})
		cs.PrependReactor("get", "resource", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, errDiscovery
		})
		equal(t, "served", run(cs), result{Err: errDiscovery})
	})
}

// errDiscovery is a discovery failure that is not a Kubernetes status.
var errDiscovery = errors.New("connection refused")
