package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/store"
)

// The test cluster: discovery of the Gateway API resources it serves,
// a fake dynamic client holding its Gateway API objects and a fake
// clientset holding its Services.

// standardChannel serves the standard channel's resources.
var standardChannel = []*metav1.APIResourceList{
	{GroupVersion: Group + "/v1", APIResources: []metav1.APIResource{
		{Name: "gatewayclasses"}, {Name: "gateways", Namespaced: true},
		{Name: "httproutes", Namespaced: true}, {Name: "grpcroutes", Namespaced: true},
	}},
	{GroupVersion: Group + "/v1beta1", APIResources: []metav1.APIResource{{Name: "referencegrants", Namespaced: true}}},
}

// experimentalChannel also serves BackendTLSPolicies and TCPRoutes.
var experimentalChannel = append([]*metav1.APIResourceList{
	{GroupVersion: Group + "/v1alpha3", APIResources: []metav1.APIResource{{Name: "backendtlspolicies", Namespaced: true}}},
	{GroupVersion: Group + "/v1alpha2", APIResources: []metav1.APIResource{{Name: "tcproutes", Namespaced: true}}},
}, standardChannel...)

type testCluster struct {
	ctx *plugin.Context
	cs  *fake.Clientset
	dyn *dynamicfake.FakeDynamicClient
}

// newCluster serves resources and holds objects (Gateway API objects as
// *unstructured.Unstructured, Services as *corev1.Service).
func newCluster(t *testing.T, resources []*metav1.APIResourceList, objects ...runtime.Object) *testCluster {
	t.Helper()
	listKinds := map[schema.GroupVersionResource]string{}
	resourceOf := map[schema.GroupVersionKind]schema.GroupVersionResource{}
	for _, list := range resources {
		gv, _ := schema.ParseGroupVersion(list.GroupVersion)
		for _, r := range list.APIResources {
			for _, k := range known {
				if k.resource == r.Name {
					listKinds[gv.WithResource(r.Name)] = k.kind + "List"
					resourceOf[gv.WithKind(k.kind)] = gv.WithResource(r.Name)
				}
			}
		}
	}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds)
	var services []runtime.Object
	for _, o := range objects {
		u, ok := o.(*unstructured.Unstructured)
		if !ok {
			services = append(services, o)
			continue
		}
		res, ok := resourceOf[u.GroupVersionKind()]
		if !ok {
			t.Fatalf("the test cluster does not serve %s", u.GroupVersionKind())
		}
		if _, err := dyn.Resource(res).Namespace(u.GetNamespace()).Create(t.Context(), u.DeepCopy(), metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	cs := fake.NewClientset(services...)
	cs.Resources = resources
	rt := kube.NewRuntimeForTest(store.Cluster{ID: 1, Name: "test"}, cs, dyn)
	return &testCluster{ctx: &plugin.Context{Runtime: rt, User: &store.User{Username: "alice"}}, cs: cs, dyn: dyn}
}

// serveZeroResource makes the dynamic client answer requests for the zero
// resource (a handler reading a kind that is not served) as a real API
// server does: its path is /api, which lists as empty cluster-wide and
// is not found in a namespace. The fake client panics on it instead.
func (c *testCluster) serveZeroResource() {
	c.ctx.Runtime.Dyn = zeroResourceClient{c.dyn}
}

type zeroResourceClient struct{ dynamic.Interface }

func (z zeroResourceClient) Resource(gvr schema.GroupVersionResource) dynamic.NamespaceableResourceInterface {
	if !gvr.Empty() {
		return z.Interface.Resource(gvr)
	}
	return zeroResource{z.Interface.Resource(gvr)}
}

type zeroResource struct {
	dynamic.NamespaceableResourceInterface
}

func (zeroResource) List(context.Context, metav1.ListOptions) (*unstructured.UnstructuredList, error) {
	return &unstructured.UnstructuredList{}, nil
}

func (z zeroResource) Namespace(ns string) dynamic.ResourceInterface {
	if ns == "" {
		return z
	}
	return zeroNamespaced{z}
}

type zeroNamespaced struct{ dynamic.ResourceInterface }

func (zeroNamespaced) List(context.Context, metav1.ListOptions) (*unstructured.UnstructuredList, error) {
	return nil, apierrors.NewNotFound(schema.GroupResource{}, "")
}

// breakDiscovery makes every discovery request fail to connect.
func (c *testCluster) breakDiscovery() {
	c.cs.PrependReactor("get", "group", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errDiscovery
	})
}

// forbid makes the API server refuse lists of resource in namespace ns
// ("" = cluster-wide) the way RBAC does.
func (c *testCluster) forbid(resource, ns string) {
	c.dyn.PrependReactor("list", resource, func(a k8stesting.Action) (bool, runtime.Object, error) {
		if a.GetNamespace() != ns {
			return false, nil, nil
		}
		return true, nil, forbidden(resource, ns)
	})
}

// forbidden is the API server's RBAC denial of listing resource in ns.
func forbidden(resource, ns string) error {
	scope := ` at the cluster scope`
	if ns != "" {
		scope = ` in the namespace "` + ns + `"`
	}
	return apierrors.NewForbidden(schema.GroupResource{Group: Group, Resource: resource}, "",
		errors.New(`User "alice" cannot list resource "`+resource+`" in API group "`+Group+`"`+scope))
}

// forbiddenBody is the error response of a refused list of resource in ns.
func forbiddenBody(resource, ns string) plugin.ErrorBody {
	if ns == "" {
		return plugin.ErrorBody{
			Error: "no permission to list " + resource + "." + Group + " at the cluster scope (Kubernetes RBAC of alice)",
			Code:  "kubernetes", Reason: "kubernetes.forbidden_cluster",
			Params: map[string]any{"user": "alice", "verb": "list", "resource": resource + "." + Group},
		}
	}
	return plugin.ErrorBody{
		Error: "no permission to list " + resource + "." + Group + ` in namespace "` + ns + `" (Kubernetes RBAC of alice)`,
		Code:  "kubernetes", Reason: "kubernetes.forbidden_namespace",
		Params: map[string]any{"user": "alice", "verb": "list", "resource": resource + "." + Group, "namespace": ns},
	}
}

// discoveryDown is the response to a request while discovery fails.
var discoveryDown = plugin.ErrorBody{Error: "connection refused", Code: "kubernetes"}

// serve sends GET target to handler h with the route's path values
// ("ns", "infra", ...) as the plugin router would.
func serve(c *testCluster, h plugin.HandlerFunc, target string, pathValues ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	for i := 0; i+1 < len(pathValues); i += 2 {
		r.SetPathValue(pathValues[i], pathValues[i+1])
	}
	rec := httptest.NewRecorder()
	h(rec, r, c.ctx)
	return rec
}

// body decodes a response body.
func body[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %q: %v", rec.Body, err)
	}
	return out
}

func newObject(apiVersion, kind, ns, name string, fields map[string]any) *unstructured.Unstructured {
	meta := map[string]any{"name": name}
	if ns != "" {
		meta["namespace"] = ns
	}
	o := map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": meta}
	for k, v := range fields {
		o[k] = v
	}
	return &unstructured.Unstructured{Object: o}
}

func service(ns, name string) *corev1.Service {
	return &corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}}
}
