package api

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	authv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/kube"
	"kubebench/internal/store"
	"kubebench/internal/watch"
)

// filterView is alice's view of a cluster serving pods, configmaps, deployments and
// nodes, whose RBAC lets her list what may(resource, namespace) allows
// ("" = all namespaces, or cluster-wide).
func filterView(t *testing.T, may func(resource, namespace string) bool) *kube.Runtime {
	t.Helper()
	allowAll := func(action k8stesting.Action) (bool, runtime.Object, error) {
		review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview)
		review.Status.Allowed = true
		return true, review, nil
	}
	base := fake.NewClientset()
	base.PrependReactor("create", "selfsubjectaccessreviews", allowAll)
	base.Fake.Resources = []*metav1.APIResourceList{{GroupVersion: "v1", APIResources: []metav1.APIResource{
		{Name: "pods", Kind: "Pod", Namespaced: true},
		{Name: "configmaps", Kind: "ConfigMap", Namespaced: true},
		{Name: "nodes", Kind: "Node"},
	}}, {GroupVersion: "apps/v1", APIResources: []metav1.APIResource{
		{Name: "deployments", Kind: "Deployment", Namespaced: true},
	}}}
	rt := kube.NewRuntimeForTest(store.Cluster{ID: 1, Name: "prod", Impersonation: store.Impersonation{Enabled: true, UserPrefix: "kubebench:"}},
		base, dynamicfake.NewSimpleDynamicClient(runtime.NewScheme()))
	rt.SetViewClientsForTest(func(*rest.Config) (kubernetes.Interface, dynamic.Interface) {
		cs := fake.NewClientset()
		cs.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
			review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview)
			a := review.Spec.ResourceAttributes
			review.Status.Allowed = a.Verb == "list" && may(schema.GroupResource{Group: a.Group, Resource: a.Resource}.String(), a.Namespace)
			return true, review, nil
		})
		return cs, dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
			{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}: "CustomResourceDefinitionList",
		})
	})
	t.Cleanup(rt.Close)
	view, _, err := rt.ForUser(context.Background(), kube.Subject{Username: "alice", Source: store.UserSourceLocal})
	if err != nil {
		t.Fatal(err)
	}
	return view
}

// inTeamA lets alice list pods in team-a only.
func inTeamA(resource, namespace string) bool { return resource == "pods" && namespace == "team-a" }

func TestChangeFilterKeep(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		may     func(resource, namespace string) bool
		changes []watch.Change
		want    []watch.Change
	}{
		{"short and qualified deployment topics", func(r, ns string) bool { return r == "deployments.apps" },
			[]watch.Change{{Topic: "deployments", Namespace: "default"}, {Topic: "deployments.apps", Namespace: "default"}},
			[]watch.Change{{Topic: "deployments", Namespace: "default"}, {Topic: "deployments.apps", Namespace: "default"}}},
		{"a namespace the user may list", inTeamA,
			[]watch.Change{{Topic: "pods", Namespace: "team-a"}}, []watch.Change{{Topic: "pods", Namespace: "team-a"}}},
		{"a namespace the user may not list", inTeamA,
			[]watch.Change{{Topic: "pods", Namespace: "team-b"}}, nil},
		{"a resource the user may list in all namespaces", func(r, ns string) bool { return r == "configmaps" && ns == "" },
			[]watch.Change{{Topic: "configmaps", Namespace: "team-b"}}, []watch.Change{{Topic: "configmaps", Namespace: "team-b"}}},
		{"a cluster-scoped resource the user may list", func(r, ns string) bool { return r == "nodes" && ns == "" },
			[]watch.Change{{Topic: "nodes"}}, []watch.Change{{Topic: "nodes"}}},
		{"a cluster-scoped resource the user may not list", inTeamA,
			[]watch.Change{{Topic: "nodes"}}, nil},
		{"a resource the cluster does not serve", func(string, string) bool { return true },
			[]watch.Change{{Topic: "widgets.example.com", Namespace: "team-a"}}, nil},
		{"an overflow: one change per namespace seen the user may list", inTeamA,
			[]watch.Change{{Topic: "pods", Namespace: "team-a"}, {Topic: "pods", Namespace: "team-b"}, {Topic: "pods"}},
			[]watch.Change{{Topic: "pods", Namespace: "team-a"}, {Topic: "pods", Namespace: "team-a"}}},
		{"an overflow before any namespace was seen", inTeamA,
			[]watch.Change{{Topic: "pods"}}, nil},
		{"an overflow the user may see whole", func(r, ns string) bool { return r == "pods" && ns == "" },
			[]watch.Change{{Topic: "pods"}}, []watch.Change{{Topic: "pods"}}},
		{"changes of several topics, in order", func(r, ns string) bool { return inTeamA(r, ns) || (r == "configmaps" && ns == "") },
			[]watch.Change{{Topic: "configmaps", Namespace: "x"}, {Topic: "pods", Namespace: "team-b"}, {Topic: "pods", Namespace: "team-a"}},
			[]watch.Change{{Topic: "configmaps", Namespace: "x"}, {Topic: "pods", Namespace: "team-a"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := newChangeFilter(filterView(t, tc.may)).keep(ctx, tc.changes)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("keep = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("an overflow on a later call: the namespaces seen before", func(t *testing.T) {
		f := newChangeFilter(filterView(t, inTeamA))
		f.keep(ctx, []watch.Change{{Topic: "pods", Namespace: "team-a"}})
		got := f.keep(ctx, []watch.Change{{Topic: "pods"}})
		if want := []watch.Change{{Topic: "pods", Namespace: "team-a"}}; !reflect.DeepEqual(got, want) {
			t.Fatalf("keep = %v, want %v", got, want)
		}
	})

	t.Run("namespaces seen beyond the bound: not remembered", func(t *testing.T) {
		f := newChangeFilter(filterView(t, func(r, ns string) bool { return r == "pods" && ns != "" }))
		var changes []watch.Change
		for i := range maxSeenNamespaces + 1 {
			changes = append(changes, watch.Change{Topic: "pods", Namespace: fmt.Sprintf("ns-%03d", i)})
		}
		f.keep(ctx, changes)
		if got := len(f.keep(ctx, []watch.Change{{Topic: "pods"}})); got != maxSeenNamespaces {
			t.Fatalf("an overflow became %d changes, want %d", got, maxSeenNamespaces)
		}
	})
}
