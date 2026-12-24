package api

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
)

var crdResource = schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}

func widgetsDefinition() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apiextensions.k8s.io/v1",
		"kind":       "CustomResourceDefinition",
		"metadata":   map[string]any{"name": "widgets.example.test"},
		"spec": map[string]any{
			"group": "example.test",
			"scope": "Namespaced",
			"names": map[string]any{"plural": "widgets", "kind": "Widget", "shortNames": []any{"wd"}},
			"versions": []any{map[string]any{"name": "v1", "served": true, "storage": true, "additionalPrinterColumns": []any{
				map[string]any{"name": "Size", "type": "integer", "jsonPath": ".spec.size"},
			}}},
		},
	}}
}

// GET /api/crds/{name}
func TestGetCrdRoute(t *testing.T) {
	t.Run("200: one definition, read with a get", func(t *testing.T) {
		e := newTestEnv(t, nil)
		if err := e.dyn.Tracker().Create(crdResource, widgetsDefinition(), ""); err != nil {
			t.Fatal(err)
		}
		rec := e.do(http.MethodGet, "/api/crds/widgets.example.test", "bob", nil)
		expect(t, rec, http.StatusOK, "")
		got := decode[kube.CrdInfo](t, rec)
		if got.Name != "widgets.example.test" || got.Kind != "Widget" || got.Group != "example.test" ||
			!slices.Equal(got.Versions, []string{"v1"}) || !slices.Equal(got.ShortNames, []string{"wd"}) ||
			len(got.PrinterColumns) != 1 || got.PrinterColumns[0].Name != "Size" {
			t.Fatalf("definition = %+v", got)
		}
		for _, a := range e.dyn.Actions() {
			if a.GetResource().Resource == "customresourcedefinitions" && a.GetVerb() == "list" {
				t.Fatal("the route listed every CRD")
			}
		}
	})

	t.Run("404: an unknown definition", func(t *testing.T) {
		e := newTestEnv(t, nil)
		expect(t, e.do(http.MethodGet, "/api/crds/missing.example.test", "bob", nil), http.StatusNotFound, plugin.CodeKubernetes)
	})

	t.Run("401: anonymous", func(t *testing.T) {
		e := newTestEnv(t, nil)
		expect(t, e.do(http.MethodGet, "/api/crds/widgets.example.test", "", nil), http.StatusUnauthorized, plugin.CodeUnauthenticated)
	})
}

// GET /api/crds/{name} on an impersonating cluster: read as the user, so
// the cluster's RBAC decides.
func TestGetCrdImpersonated(t *testing.T) {
	setup := func(t *testing.T) *impersonationEnv {
		ie := newImpersonationEnv(t)
		views := ie.viewClients
		ie.viewClients = func(config *rest.Config) (kubernetes.Interface, dynamic.Interface) {
			cs, _ := views(config)
			user := config.Impersonate.UserName
			dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
				map[schema.GroupVersionResource]string{crdResource: "CustomResourceDefinitionList"}, widgetsDefinition())
			dyn.PrependReactor("*", "customresourcedefinitions", func(action k8stesting.Action) (bool, runtime.Object, error) {
				ie.mu.Lock()
				allowed := slices.Contains(ie.rules[user], action.GetVerb()+" customresourcedefinitions *")
				ie.mu.Unlock()
				if allowed {
					return false, nil, nil
				}
				return true, nil, apierrors.NewForbidden(crdResource.GroupResource(), "",
					fmt.Errorf("User %q cannot %s resource %q in API group %q at the cluster scope",
						user, action.GetVerb(), crdResource.Resource, crdResource.Group))
			})
			return cs, dyn
		}
		ie.enable(t, map[string]any{"enabled": true})
		return ie
	}

	t.Run("200: the user may get CRDs", func(t *testing.T) {
		ie := setup(t)
		ie.rules["kubebench:alice"] = []string{"get customresourcedefinitions *"}
		rec := ie.do(http.MethodGet, "/api/crds/widgets.example.test", "alice", nil)
		expect(t, rec, http.StatusOK, "")
		if got := decode[kube.CrdInfo](t, rec); got.Kind != "Widget" {
			t.Fatalf("definition = %+v", got)
		}
	})

	t.Run("403: the cluster's RBAC refuses the user", func(t *testing.T) {
		ie := setup(t)
		rec := ie.do(http.MethodGet, "/api/crds/widgets.example.test", "alice", nil)
		expect(t, rec, http.StatusForbidden, plugin.CodeKubernetes)
		if body := errorBody(t, rec); body.Reason != "kubernetes.forbidden_cluster" || body.Params["user"] != "kubebench:alice" {
			t.Fatalf("refusal = %+v, want alice's cluster-scope refusal", body)
		}
	})
}
