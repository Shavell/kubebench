package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/store"
)

func gvr(version, resource string) schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: Group, Version: version, Resource: resource}
}

// standardChannel is discovery of the standard channel only.
var standardChannel = []*metav1.APIResourceList{
	{GroupVersion: Group + "/v1", APIResources: []metav1.APIResource{
		{Name: "gatewayclasses"}, {Name: "gateways", Namespaced: true},
		{Name: "httproutes", Namespaced: true}, {Name: "grpcroutes", Namespaced: true},
	}},
	{GroupVersion: Group + "/v1beta1", APIResources: []metav1.APIResource{{Name: "referencegrants", Namespaced: true}}},
}

func obj(apiVersion, kind, ns, name string, fields map[string]any) *unstructured.Unstructured {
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

// resources maps the fixtures' kinds to their resources: the fake client's
// guess turns Gateway into "gatewaies".
var resources = map[string]string{
	"GatewayClass": "gatewayclasses", "Gateway": "gateways", "HTTPRoute": "httproutes", "GRPCRoute": "grpcroutes",
	"ReferenceGrant": "referencegrants", "BackendTLSPolicy": "backendtlspolicies",
}

func create(t *testing.T, dyn *dynamicfake.FakeDynamicClient, objects ...runtime.Object) {
	t.Helper()
	for _, o := range objects {
		u := o.(*unstructured.Unstructured).DeepCopy()
		gv, _ := schema.ParseGroupVersion(u.GetAPIVersion())
		res := gv.WithResource(resources[u.GetKind()])
		if _, err := dyn.Resource(res).Namespace(u.GetNamespace()).Create(t.Context(), u, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
}

func newContext(t *testing.T, services []runtime.Object, objects ...runtime.Object) *plugin.Context {
	t.Helper()
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		gvr("v1", "gatewayclasses"):       "GatewayClassList",
		gvr("v1", "gateways"):             "GatewayList",
		gvr("v1", "httproutes"):           "HTTPRouteList",
		gvr("v1", "grpcroutes"):           "GRPCRouteList",
		gvr("v1beta1", "referencegrants"): "ReferenceGrantList",
	})
	create(t, dyn, objects...)
	cs := fake.NewClientset(services...)
	cs.Resources = standardChannel
	return &plugin.Context{Runtime: kube.NewRuntimeForTest(store.Cluster{ID: 1, Name: "test"}, cs, dyn), User: &store.User{Username: "alice"}}
}

func call[T any](t *testing.T, c *plugin.Context, h plugin.HandlerFunc, target string, wantStatus int, pathValues ...string) T {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, target, nil)
	for i := 0; i+1 < len(pathValues); i += 2 {
		r.SetPathValue(pathValues[i], pathValues[i+1])
	}
	rec := httptest.NewRecorder()
	h(rec, r, c)
	if rec.Code != wantStatus {
		t.Fatalf("%s: status %d, want %d: %s", target, rec.Code, wantStatus, rec.Body)
	}
	var out T
	if wantStatus == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

var fixtures = []runtime.Object{
	obj(Group+"/v1", "GatewayClass", "", "traefik", map[string]any{
		"spec":   map[string]any{"controllerName": "traefik.io/gateway-controller"},
		"status": map[string]any{"conditions": []any{map[string]any{"type": "Accepted", "status": "True"}}},
	}),
	obj(Group+"/v1", "Gateway", "infra", "public", map[string]any{
		"spec": map[string]any{"gatewayClassName": "traefik", "listeners": []any{
			map[string]any{"name": "http", "protocol": "HTTP", "port": int64(80), "allowedRoutes": map[string]any{"namespaces": map[string]any{"from": "All"}}},
			map[string]any{"name": "https", "protocol": "HTTPS", "port": int64(443), "hostname": "*.example.com",
				"tls": map[string]any{"mode": "Terminate", "certificateRefs": []any{map[string]any{"name": "wildcard"}}}},
		}},
		"status": map[string]any{
			"addresses":  []any{map[string]any{"type": "IPAddress", "value": "10.0.0.7"}},
			"conditions": []any{map[string]any{"type": "Accepted", "status": "True"}, map[string]any{"type": "Programmed", "status": "True"}},
			"listeners": []any{
				map[string]any{"name": "http", "attachedRoutes": int64(2), "conditions": []any{map[string]any{"type": "Programmed", "status": "True"}}},
				map[string]any{"name": "https", "attachedRoutes": int64(0), "conditions": []any{map[string]any{"type": "Programmed", "status": "False", "reason": "InvalidCertificateRef"}}},
			},
		},
	}),
	obj(Group+"/v1", "HTTPRoute", "shop", "web", map[string]any{
		"spec": map[string]any{
			"parentRefs": []any{
				map[string]any{"name": "public", "namespace": "infra", "sectionName": "http"},
				map[string]any{"name": "internal", "namespace": "infra"},
			},
			"hostnames": []any{"shop.example.com"},
			"rules": []any{map[string]any{
				"matches":     []any{map[string]any{"path": map[string]any{"type": "PathPrefix", "value": "/api"}, "method": "GET", "headers": []any{map[string]any{"name": "x-env", "value": "canary"}}}},
				"filters":     []any{map[string]any{"type": "RequestHeaderModifier"}},
				"backendRefs": []any{map[string]any{"name": "api", "port": int64(8080), "weight": int64(90)}, map[string]any{"name": "gone", "port": int64(80)}},
			}},
		},
		"status": map[string]any{"parents": []any{
			map[string]any{"parentRef": map[string]any{"group": Group, "kind": "Gateway", "name": "public", "namespace": "infra", "sectionName": "http"},
				"controllerName": "traefik.io/gateway-controller",
				"conditions":     []any{map[string]any{"type": "Accepted", "status": "True"}, map[string]any{"type": "ResolvedRefs", "status": "False", "reason": "BackendNotFound", "message": "gone not found"}}},
		}},
	}),
	obj(Group+"/v1", "GRPCRoute", "infra", "rpc", map[string]any{
		"spec": map[string]any{
			"parentRefs": []any{map[string]any{"name": "public"}},
			"rules": []any{map[string]any{
				"matches":     []any{map[string]any{"method": map[string]any{"service": "shop.Cart", "method": "Add"}}},
				"backendRefs": []any{map[string]any{"name": "cart", "namespace": "infra", "port": int64(9000)}},
			}},
		},
		"status": map[string]any{"parents": []any{
			map[string]any{"parentRef": map[string]any{"name": "public"}, "conditions": []any{map[string]any{"type": "Accepted", "status": "False", "reason": "NotAllowedByListeners"}}},
		}},
	}),
}

var services = []runtime.Object{
	&corev1.Service{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "api"}},
}

func TestListGatewaysCountsRoutesInEveryNamespace(t *testing.T) {
	c := newContext(t, services, fixtures...)
	gws := call[[]Gateway](t, c, listGateways, "/gateways?ns=infra", http.StatusOK)
	if len(gws) != 1 {
		t.Fatalf("gateways = %+v", gws)
	}
	g := gws[0]
	if g.Routes != 2 || g.AttachedRoutes != 2 || g.Class != "traefik" || g.Programmed != "True" {
		t.Errorf("gateway = %+v", g)
	}
	if len(g.Addresses) != 1 || g.Addresses[0] != "10.0.0.7" {
		t.Errorf("addresses = %v", g.Addresses)
	}
	https := g.Listeners[1]
	if https.AllowedRoutes != "Same" || https.TLSMode != "Terminate" || https.CertificateRefs[0] != "Secret/wildcard" || https.Programmed != "False" {
		t.Errorf("https listener = %+v", https)
	}
	if g.Listeners[0].AllowedRoutes != "All" {
		t.Errorf("http listener = %+v", g.Listeners[0])
	}
}

func TestGetGatewayJoinsRoutesAndResolvesServices(t *testing.T) {
	c := newContext(t, services, fixtures...)
	d := call[GatewayDetail](t, c, getGateway, "/gateways/infra/public", http.StatusOK, "ns", "infra", "name", "public")
	if d.Routes != 2 || len(d.AttachedRouteList) != 2 {
		t.Fatalf("routes = %+v", d.AttachedRouteList)
	}
	rpc, web := d.AttachedRouteList[0], d.AttachedRouteList[1]
	if rpc.Kind != "GRPCRoute" || rpc.Accepted != "False" || rpc.Parents[0].Reason != "NotAllowedByListeners" {
		t.Errorf("grpc route = %+v", rpc)
	}
	if rpc.Rules[0].Matches[0].Method != "shop.Cart/Add" {
		t.Errorf("grpc match = %+v", rpc.Rules[0].Matches)
	}
	if b := rpc.Rules[0].Backends[0]; !b.Service || b.Exists == nil || *b.Exists {
		t.Errorf("cart backend = %+v (infra has no Services)", b)
	}
	// One parent accepted the route and one has not reported: Unknown.
	if web.Accepted != "Unknown" || web.Parents[0].ResolvedRefs != "False" || web.Parents[0].Reason != "BackendNotFound" || web.Parents[1].Accepted != "" {
		t.Errorf("web parents = %+v (%s)", web.Parents, web.Accepted)
	}
	m := web.Rules[0].Matches[0]
	if m.Path != "PathPrefix /api" || m.Method != "GET" || len(m.Headers) != 1 || m.Headers[0] != "x-env=canary" {
		t.Errorf("match = %+v", m)
	}
	api, gone := web.Rules[0].Backends[0], web.Rules[0].Backends[1]
	if api.Namespace != "shop" || api.Kind != "Service" || *api.Weight != 90 || api.Exists == nil || !*api.Exists {
		t.Errorf("api backend = %+v", api)
	}
	if gone.Exists == nil || *gone.Exists || gone.Weight != nil {
		t.Errorf("gone backend = %+v", gone)
	}
}

func TestListRoutesByResource(t *testing.T) {
	c := newContext(t, services, fixtures...)
	routes := call[[]Route](t, c, listRoutes, "/routes?resource=httproutes", http.StatusOK)
	if len(routes) != 1 || routes[0].Name != "web" || routes[0].APIVersion != Group+"/v1" {
		t.Fatalf("routes = %+v", routes)
	}
	all := call[[]Route](t, c, listRoutes, "/routes", http.StatusOK)
	if len(all) != 2 {
		t.Fatalf("all routes = %+v", all)
	}
	call[any](t, c, listRoutes, "/routes?resource=tcproutes", http.StatusServiceUnavailable)
	call[any](t, c, listRoutes, "/routes?resource=gateways", http.StatusBadRequest)
	call[any](t, c, listRoutes, "/routes?ns=Not_A_Namespace", http.StatusBadRequest)
	r := call[Route](t, c, getRoute, "/routes/grpcroutes/infra/rpc", http.StatusOK, "resource", "grpcroutes", "ns", "infra", "name", "rpc")
	if r.Name != "rpc" || r.Parents[0].Namespace != "infra" || r.Parents[0].Kind != "Gateway" {
		t.Errorf("route = %+v", r)
	}
	call[any](t, c, getRoute, "/routes/httproutes/shop/missing", http.StatusNotFound, "resource", "httproutes", "ns", "shop", "name", "missing")
}

func TestGatewayClassesCountGateways(t *testing.T) {
	c := newContext(t, nil, fixtures...)
	classes := call[[]GatewayClass](t, c, listGatewayClasses, "/gatewayclasses", http.StatusOK)
	if len(classes) != 1 || classes[0].Gateways != 1 || classes[0].Accepted != "True" || classes[0].Controller != "traefik.io/gateway-controller" {
		t.Fatalf("classes = %+v", classes)
	}
}

func TestReferenceGrantsAndUnservedPolicies(t *testing.T) {
	grant := obj(Group+"/v1beta1", "ReferenceGrant", "infra", "allow-shop", map[string]any{"spec": map[string]any{
		"from": []any{map[string]any{"group": Group, "kind": "HTTPRoute", "namespace": "shop"}},
		"to":   []any{map[string]any{"group": "", "kind": "Service"}},
	}})
	c := newContext(t, nil, append([]runtime.Object{grant}, fixtures...)...)
	grants := call[[]ReferenceGrant](t, c, listReferenceGrants, "/referencegrants", http.StatusOK)
	if len(grants) != 1 || grants[0].From[0].Namespace != "shop" || grants[0].To[0].Kind != "Service" {
		t.Fatalf("grants = %+v", grants)
	}
	call[any](t, c, listBackendTLSPolicies, "/backendtlspolicies", http.StatusServiceUnavailable)
	kinds := call[[]Kind](t, c, listKinds, "/kinds", http.StatusOK)
	if len(kinds) != 5 || kinds[0].Resource != "gatewayclasses" || kinds[4].Resource != "referencegrants" {
		t.Errorf("kinds = %+v", kinds)
	}
}

func TestBackendTLSPolicyAncestors(t *testing.T) {
	p := obj(Group+"/v1", "BackendTLSPolicy", "shop", "api-tls", map[string]any{
		"spec": map[string]any{
			"targetRefs": []any{map[string]any{"group": "", "kind": "Service", "name": "api"}},
			"validation": map[string]any{"hostname": "api.shop.svc", "caCertificateRefs": []any{map[string]any{"group": "", "kind": "ConfigMap", "name": "ca"}}},
		},
		"status": map[string]any{"ancestors": []any{map[string]any{
			"ancestorRef": map[string]any{"name": "public", "namespace": "infra"}, "controllerName": "x",
			"conditions": []any{map[string]any{"type": "Accepted", "status": "True"}},
		}}},
	})
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		gvr("v1", "backendtlspolicies"): "BackendTLSPolicyList",
	})
	create(t, dyn, p)
	cs := fake.NewClientset()
	cs.Resources = []*metav1.APIResourceList{{GroupVersion: Group + "/v1", APIResources: []metav1.APIResource{{Name: "backendtlspolicies", Namespaced: true}}}}
	c := &plugin.Context{Runtime: kube.NewRuntimeForTest(store.Cluster{ID: 1}, cs, dyn)}
	got := call[[]BackendTLSPolicy](t, c, listBackendTLSPolicies, "/backendtlspolicies?ns=shop", http.StatusOK)
	if len(got) != 1 || got[0].Accepted != "True" || got[0].Targets[0].Name != "api" || got[0].CACertificateRefs[0] != "ConfigMap/ca" ||
		got[0].Ancestors[0].Namespace != "infra" || got[0].Hostname != "api.shop.svc" {
		t.Fatalf("policies = %+v", got)
	}
}
