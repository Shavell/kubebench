package kube

import (
	"context"
	"errors"
	"reflect"
	"regexp"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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

// restartPatch is the patch RestartWorkload sends: the restartedAt stamp
// of the pod template, at the time of the call (RFC 3339).
var restartPatch = regexp.MustCompile(`^\{"spec":\{"template":\{"metadata":\{"annotations":\{"kubectl\.kubernetes\.io/restartedAt":"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(Z|[+-]\d\d:\d\d)"\}\}\}\}\}$`)

func TestRestartWorkload(t *testing.T) {
	for _, kind := range []string{"Deployment", "StatefulSet", "DaemonSet"} {
		t.Run("a "+kind, func(t *testing.T) {
			meta := metav1.ObjectMeta{Name: "app", Namespace: "shop"}
			rt, cs := opsRuntime(t, &appsv1.Deployment{ObjectMeta: meta}, &appsv1.StatefulSet{ObjectMeta: meta}, &appsv1.DaemonSet{ObjectMeta: meta})

			if err := rt.RestartWorkload(context.Background(), kind, "shop", "app"); err != nil {
				t.Fatal(err)
			}
			w := writes(cs.Actions())
			if len(w) != 1 {
				t.Fatalf("writes = %v", w)
			}
			patch := w[0].(k8stesting.PatchAction)
			if patch.GetResource().Resource != map[string]string{"Deployment": "deployments", "StatefulSet": "statefulsets", "DaemonSet": "daemonsets"}[kind] ||
				patch.GetNamespace() != "shop" || patch.GetName() != "app" || !restartPatch.Match(patch.GetPatch()) {
				t.Fatalf("patch = %s %s/%s %s", patch.GetResource(), patch.GetNamespace(), patch.GetName(), patch.GetPatch())
			}
		})
	}
	for name, kind := range map[string]string{"a ReplicaSet": "ReplicaSet", "no kind": ""} {
		t.Run(name, func(t *testing.T) {
			rt, cs := opsRuntime(t)

			err := rt.RestartWorkload(context.Background(), kind, "shop", "app")

			if want := (&OpError{Kind: OpInvalid, Code: reasonRestartKind, Params: reason.Params{"kind": kind}}); !reflect.DeepEqual(err, want) {
				t.Fatalf("error = %#v", err)
			}
			if w := writes(cs.Actions()); len(w) != 0 {
				t.Fatalf("writes = %v", w)
			}
		})
	}
}

// scaleCluster serves the apps/v1 workloads (all but DaemonSet with a
// scale subresource), Rollout (namespaced, scalable), Widget (namespaced,
// not scalable) and Pool (cluster-scoped, scalable), one object of each
// at one replica.
func scaleCluster() (*Runtime, *fake.Clientset, *dynamicfake.FakeDynamicClient) {
	kind := func(group, version, kind, resource string, namespaced bool) kubetest.Kind {
		return kubetest.Kind{GVK: schema.GroupVersionKind{Group: group, Version: version, Kind: kind}, Resource: resource, Namespaced: namespaced}
	}
	kinds := []kubetest.Kind{
		kind("apps", "v1", "Deployment", "deployments", true),
		kind("apps", "v1", "StatefulSet", "statefulsets", true),
		kind("apps", "v1", "ReplicaSet", "replicasets", true),
		kind("apps", "v1", "DaemonSet", "daemonsets", true),
		kind("argoproj.io", "v1alpha1", "Rollout", "rollouts", true),
		kind("argoproj.io", "v1alpha1", "Widget", "widgets", true),
		kind("example.com", "v1", "Pool", "pools", false),
	}
	resources := kubetest.Resources(kinds)
	for _, list := range resources {
		for _, r := range list.APIResources {
			if r.Name != "daemonsets" && r.Name != "widgets" {
				list.APIResources = append(list.APIResources, metav1.APIResource{Name: r.Name + "/scale", Kind: "Scale", Namespaced: r.Namespaced, Verbs: metav1.Verbs{"get", "patch", "update"}})
			}
		}
	}
	cs := fake.NewClientset()
	cs.Fake.Resources = resources
	spec := map[string]any{"spec": map[string]any{"replicas": int64(1)}}
	var objects []*unstructured.Unstructured
	for _, k := range kinds {
		ns := "shop"
		if !k.Namespaced {
			ns = ""
		}
		objects = append(objects, kubetest.Object(k.GVK.GroupVersion().String(), k.GVK.Kind, ns, "app", spec))
	}
	dyn := kubetest.NewDynamic(kinds, objects...)
	return NewRuntimeForTest(store.Cluster{ID: 1, Name: "test"}, cs, dyn), cs, dyn
}

// patchCall is one patch request the cluster received.
type patchCall struct {
	Resource           schema.GroupVersionResource
	Namespace, Name    string
	Subresource, Patch string
}

func patchCalls(dyn *dynamicfake.FakeDynamicClient) []patchCall {
	var out []patchCall
	for _, a := range dyn.Actions() {
		if p, ok := a.(k8stesting.PatchAction); ok {
			out = append(out, patchCall{p.GetResource(), p.GetNamespace(), p.GetName(), p.GetSubresource(), string(p.GetPatch())})
		}
	}
	return out
}

func TestScaleWorkload(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		apiVersion, kind, ns string
		replicas             int32
		want                 patchCall
	}{
		{"a Deployment by kind", "", "Deployment", "shop", 4,
			patchCall{gvr("apps", "v1", "deployments"), "shop", "app", "scale", `{"spec":{"replicas":4}}`}},
		{"a StatefulSet by kind", "", "StatefulSet", "shop", 4,
			patchCall{gvr("apps", "v1", "statefulsets"), "shop", "app", "scale", `{"spec":{"replicas":4}}`}},
		{"a ReplicaSet by kind", "", "ReplicaSet", "shop", 4,
			patchCall{gvr("apps", "v1", "replicasets"), "shop", "app", "scale", `{"spec":{"replicas":4}}`}},
		{"zero replicas", "", "Deployment", "shop", 0,
			patchCall{gvr("apps", "v1", "deployments"), "shop", "app", "scale", `{"spec":{"replicas":0}}`}},
		{"a custom resource with a scale subresource", "argoproj.io/v1alpha1", "Rollout", "shop", 5,
			patchCall{gvr("argoproj.io", "v1alpha1", "rollouts"), "shop", "app", "scale", `{"spec":{"replicas":5}}`}},
		{"a built-in kind by apiVersion", "apps/v1", "StatefulSet", "shop", 5,
			patchCall{gvr("apps", "v1", "statefulsets"), "shop", "app", "scale", `{"spec":{"replicas":5}}`}},
		{"a cluster-scoped kind", "example.com/v1", "Pool", "", 3,
			patchCall{gvr("example.com", "v1", "pools"), "", "app", "scale", `{"spec":{"replicas":3}}`}},
		{"a cluster-scoped kind named with a namespace", "example.com/v1", "Pool", "shop", 3,
			patchCall{gvr("example.com", "v1", "pools"), "", "app", "scale", `{"spec":{"replicas":3}}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, _, dyn := scaleCluster()

			if err := rt.ScaleWorkload(context.Background(), tc.apiVersion, tc.kind, tc.ns, "app", tc.replicas, nil); err != nil {
				t.Fatal(err)
			}
			if got := patchCalls(dyn); !reflect.DeepEqual(got, []patchCall{tc.want}) {
				t.Fatalf("patches = %+v, want %+v", got, []patchCall{tc.want})
			}
			obj, err := dyn.Resource(tc.want.Resource).Namespace(tc.want.Namespace).Get(context.Background(), "app", metav1.GetOptions{})
			if n, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas"); err != nil || n != int64(tc.replicas) {
				t.Fatalf("replicas = %d, %v", n, err)
			}
		})
	}

	for _, tc := range []struct {
		name                 string
		apiVersion, kind, ns string
		replicas             int32
		want                 error
	}{
		{"negative replicas", "", "StatefulSet", "shop", -1,
			&OpError{Kind: OpInvalid, Code: reasonReplicasNegative}},
		{"a kind it cannot scale by kind", "", "DaemonSet", "shop", 2,
			&OpError{Kind: OpInvalid, Code: reasonScaleKind, Params: reason.Params{"kind": "DaemonSet"}}},
		{"a built-in kind without a scale subresource", "apps/v1", "DaemonSet", "shop", 2,
			&OpError{Kind: OpInvalid, Code: reasonScaleKind, Params: reason.Params{"kind": "DaemonSet"}}},
		{"a custom resource without a scale subresource", "argoproj.io/v1alpha1", "Widget", "shop", 2,
			&OpError{Kind: OpInvalid, Code: reasonScaleKind, Params: reason.Params{"kind": "Widget"}}},
		{"a built-in kind without a namespace", "", "Deployment", "", 2,
			&OpError{Kind: OpInvalid, Code: reasonNamespacedKind, Params: reason.Params{"kind": "Deployment"}}},
		{"a namespaced custom resource without a namespace", "argoproj.io/v1alpha1", "Rollout", "", 2,
			&OpError{Kind: OpInvalid, Code: reasonNamespacedKind, Params: reason.Params{"kind": "Rollout"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, _, dyn := scaleCluster()

			err := rt.ScaleWorkload(context.Background(), tc.apiVersion, tc.kind, tc.ns, "app", tc.replicas, nil)

			if !reflect.DeepEqual(err, tc.want) {
				t.Fatalf("error = %#v, want %#v", err, tc.want)
			}
			if got := patchCalls(dyn); len(got) != 0 {
				t.Fatalf("patches = %+v", got)
			}
		})
	}

	t.Run("a kind the cluster does not serve", func(t *testing.T) {
		rt, _, dyn := scaleCluster()

		err := rt.ScaleWorkload(context.Background(), "example.com/v1", "Gadget", "shop", "app", 2, nil)

		if !meta.IsNoMatchError(err) {
			t.Fatalf("error = %v", err)
		}
		if got := patchCalls(dyn); len(got) != 0 {
			t.Fatalf("patches = %+v", got)
		}
	})
	t.Run("a scale subresource enabled after discovery was cached", func(t *testing.T) {
		rt, cs, dyn := scaleCluster()
		if _, _, err := rt.ResolveKind(context.Background(), "argoproj.io/v1alpha1", "Widget"); err != nil { // caches discovery
			t.Fatal(err)
		}
		// New discovery documents: the cached ones are the fake's own.
		for i, list := range cs.Fake.Resources {
			if list.GroupVersion == "argoproj.io/v1alpha1" {
				changed := list.DeepCopy()
				changed.APIResources = append(changed.APIResources, metav1.APIResource{Name: "widgets/scale", Kind: "Scale", Namespaced: true})
				cs.Fake.Resources[i] = changed
			}
		}

		if err := rt.ScaleWorkload(context.Background(), "argoproj.io/v1alpha1", "Widget", "shop", "app", 2, nil); err != nil {
			t.Fatal(err)
		}
		want := []patchCall{{gvr("argoproj.io", "v1alpha1", "widgets"), "shop", "app", "scale", `{"spec":{"replicas":2}}`}}
		if got := patchCalls(dyn); !reflect.DeepEqual(got, want) {
			t.Fatalf("patches = %+v, want %+v", got, want)
		}
	})
	t.Run("an object that does not exist", func(t *testing.T) {
		rt, _, _ := scaleCluster()

		err := rt.ScaleWorkload(context.Background(), "", "Deployment", "shop", "ghost", 2, nil)

		if want := `deployments.apps "ghost" not found`; err == nil || err.Error() != want {
			t.Fatalf("error = %v, want %s", err, want)
		}
	})
}

func TestScaleWorkloadExpectedReplicas(t *testing.T) {
	deployments := gvr("apps", "v1", "deployments")
	// withVersion gives the Deployment resource version 7 and replicas.
	withVersion := func(t *testing.T, dyn *dynamicfake.FakeDynamicClient, replicas int64) {
		t.Helper()
		obj, err := dyn.Resource(deployments).Namespace("shop").Get(context.Background(), "app", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		obj.SetResourceVersion("7")
		if err := unstructured.SetNestedField(obj.Object, replicas, "spec", "replicas"); err != nil {
			t.Fatal(err)
		}
		if _, err := dyn.Resource(deployments).Namespace("shop").Update(context.Background(), obj, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		dyn.ClearActions()
	}
	expected := func(n int32) *int32 { return &n }

	t.Run("the count it expects: patched on the resource version it read", func(t *testing.T) {
		rt, _, dyn := scaleCluster()
		withVersion(t, dyn, 1)

		if err := rt.ScaleWorkload(context.Background(), "", "Deployment", "shop", "app", 2, expected(1)); err != nil {
			t.Fatal(err)
		}
		want := []patchCall{{deployments, "shop", "app", "scale", `{"metadata":{"resourceVersion":"7"},"spec":{"replicas":2}}`}}
		if got := patchCalls(dyn); !reflect.DeepEqual(got, want) {
			t.Fatalf("patches = %+v, want %+v", got, want)
		}
		var read bool
		for _, a := range dyn.Actions() {
			if g, ok := a.(k8stesting.GetAction); ok && g.GetSubresource() == "scale" {
				read = true
			}
		}
		if !read {
			t.Fatalf("the scale subresource was not read: %v", dyn.Actions())
		}
	})
	t.Run("zero replicas, which the scale subresource leaves out", func(t *testing.T) {
		rt, _, dyn := scaleCluster()
		withVersion(t, dyn, 0)
		obj, _ := dyn.Resource(deployments).Namespace("shop").Get(context.Background(), "app", metav1.GetOptions{})
		unstructured.RemoveNestedField(obj.Object, "spec", "replicas")
		if _, err := dyn.Resource(deployments).Namespace("shop").Update(context.Background(), obj, metav1.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		dyn.ClearActions()

		if err := rt.ScaleWorkload(context.Background(), "", "Deployment", "shop", "app", 1, expected(0)); err != nil {
			t.Fatal(err)
		}
		if got := patchCalls(dyn); len(got) != 1 {
			t.Fatalf("patches = %+v", got)
		}
	})
	t.Run("another count: refused without a patch", func(t *testing.T) {
		rt, _, dyn := scaleCluster()
		withVersion(t, dyn, 6)

		err := rt.ScaleWorkload(context.Background(), "", "Deployment", "shop", "app", 2, expected(1))

		want := &OpError{Kind: OpConflict, Code: reasonScaleChanged, Params: reason.Params{"kind": "Deployment", "name": "app", "expected": int32(1), "replicas": int32(6)}}
		if !reflect.DeepEqual(err, want) {
			t.Fatalf("error = %#v, want %#v", err, want)
		}
		if got := patchCalls(dyn); len(got) != 0 {
			t.Fatalf("patches = %+v", got)
		}
	})
	t.Run("a change between the read and the patch", func(t *testing.T) {
		rt, _, dyn := scaleCluster()
		withVersion(t, dyn, 1)
		dyn.PrependReactor("patch", "deployments", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewConflict(schema.GroupResource{Group: "apps", Resource: "deployments"}, "app", errors.New("the object has been modified"))
		})

		err := rt.ScaleWorkload(context.Background(), "", "Deployment", "shop", "app", 2, expected(1))

		want := &OpError{Kind: OpConflict, Code: reasonScaleChanged, Params: reason.Params{"kind": "Deployment", "name": "app", "expected": int32(1)}}
		if !reflect.DeepEqual(err, want) {
			t.Fatalf("error = %#v, want %#v", err, want)
		}
	})
}
