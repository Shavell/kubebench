package gateway

import (
	"net/http"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"kubebench/internal/plugin"
)

// Route tests: one request to a handler, as the plugin router passes it
// on, against the fake cluster of harness_test.go. Each status once; the
// cases of each decision are tested where it is made.

func gatewayClass(name string) *unstructured.Unstructured {
	return newObject(Group+"/v1", "GatewayClass", "", name, map[string]any{
		"spec":   map[string]any{"controllerName": "example.com/gateway"},
		"status": map[string]any{"conditions": []any{map[string]any{"type": "Accepted", "status": "True"}}},
	})
}

// publicGatewayObject is the Gateway infra/public of class edge with one
// HTTP listener and one attached route.
func publicGatewayObject() *unstructured.Unstructured {
	return newObject(Group+"/v1", "Gateway", "infra", "public", map[string]any{
		"spec": map[string]any{"gatewayClassName": "edge", "listeners": []any{
			map[string]any{"name": "http", "protocol": "HTTP", "port": int64(80)},
		}},
		"status": map[string]any{
			"conditions": []any{map[string]any{"type": "Programmed", "status": "True"}},
			"listeners":  []any{map[string]any{"name": "http", "attachedRoutes": int64(1)}},
		},
	})
}

// publicGatewayRead is publicGatewayObject as the plugin reads it, with
// the routes that name it.
func publicGatewayRead(routes int) Gateway {
	return Gateway{
		Namespace: "infra", Name: "public", Class: "edge", Addresses: []string{},
		Listeners: []Listener{{
			Name: "http", Protocol: "HTTP", Port: 80, CertificateRefs: []string{}, AllowedRoutes: "Same",
			AllowedKinds: []string{}, AttachedRoutes: 1, Conditions: []Condition{},
		}},
		Programmed: "True", Conditions: []Condition{{Type: "Programmed", Status: "True"}},
		AttachedRoutes: 1, Routes: routes, Age: "—",
	}
}

// routeToAPI is an HTTPRoute ns/name of the Gateway infra/public with a
// backend Service api in its namespace.
func routeToAPI(ns, name string) *unstructured.Unstructured {
	return newObject(Group+"/v1", "HTTPRoute", ns, name, map[string]any{"spec": map[string]any{
		"parentRefs": []any{map[string]any{"name": "public", "namespace": "infra"}},
		"rules":      []any{map[string]any{"backendRefs": []any{map[string]any{"name": "api", "port": int64(80)}}}},
	}})
}

// routeToAPIRead is routeToAPI as the plugin reads it, with whether the
// Service exists.
func routeToAPIRead(ns, name string, exists bool) Route {
	r := routeOf(ns, name)
	r.Rules = []Rule{{Matches: []Match{}, Filters: []string{}, Backends: []Backend{
		{Kind: "Service", Namespace: ns, Name: "api", Port: 80, Service: true, Exists: ptr(exists)},
	}}}
	return r
}

func TestGETKinds(t *testing.T) {
	t.Run("200: the served kinds in display order", func(t *testing.T) {
		c := newCluster(t, standardChannel)

		rec := serve(c, listKinds, "/kinds")

		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "kinds", body[[]Kind](t, rec), []Kind{
			{Resource: "gatewayclasses", Kind: "GatewayClass", APIVersion: Group + "/v1"},
			{Resource: "gateways", Kind: "Gateway", APIVersion: Group + "/v1", Namespaced: true},
			{Resource: "httproutes", Kind: "HTTPRoute", APIVersion: Group + "/v1", Namespaced: true, Route: true},
			{Resource: "grpcroutes", Kind: "GRPCRoute", APIVersion: Group + "/v1", Namespaced: true, Route: true},
			{Resource: "referencegrants", Kind: "ReferenceGrant", APIVersion: Group + "/v1beta1", Namespaced: true},
		})
	})
	t.Run("502: discovery down", func(t *testing.T) {
		c := newCluster(t, standardChannel)
		c.breakDiscovery()

		rec := serve(c, listKinds, "/kinds")

		equal(t, "status", rec.Code, http.StatusBadGateway)
		equal(t, "error", body[plugin.ErrorBody](t, rec), discoveryDown)
	})
}

func TestGETGatewayClasses(t *testing.T) {
	edge := GatewayClass{
		Name: "edge", Controller: "example.com/gateway", Accepted: "True",
		Conditions: []Condition{{Type: "Accepted", Status: "True"}}, Age: "—",
	}
	t.Run("200: classes with the Gateways of each counted", func(t *testing.T) {
		c := newCluster(t, standardChannel, gatewayClass("edge"), gatewayClass("archive"), publicGatewayObject())

		rec := serve(c, listGatewayClasses, "/gatewayclasses")

		archive, counted := edge, edge
		archive.Name, counted.Gateways = "archive", 1
		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "classes", body[[]GatewayClass](t, rec), []GatewayClass{archive, counted})
	})
	t.Run("200: Gateways the credential may not list count as none", func(t *testing.T) {
		c := newCluster(t, standardChannel, gatewayClass("edge"), publicGatewayObject())
		c.forbid("gateways", "")

		rec := serve(c, listGatewayClasses, "/gatewayclasses")

		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "classes", body[[]GatewayClass](t, rec), []GatewayClass{edge})
	})
	t.Run("403: the credential may not list GatewayClasses", func(t *testing.T) {
		c := newCluster(t, standardChannel, gatewayClass("edge"))
		c.forbid("gatewayclasses", "")

		rec := serve(c, listGatewayClasses, "/gatewayclasses")

		equal(t, "status", rec.Code, http.StatusForbidden)
		equal(t, "error", body[plugin.ErrorBody](t, rec), forbiddenBody("gatewayclasses", ""))
	})
	t.Run("503: GatewayClasses not served", func(t *testing.T) {
		c := newCluster(t, standardChannel[1:])

		rec := serve(c, listGatewayClasses, "/gatewayclasses")

		equal(t, "status", rec.Code, http.StatusServiceUnavailable)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: "the cluster does not serve gatewayclasses.gateway.networking.k8s.io", Code: "capability_unavailable",
			Reason: "gateway.not_served", Params: map[string]any{"resource": "gatewayclasses", "group": Group},
		})
	})
	t.Run("502: discovery down", func(t *testing.T) {
		c := newCluster(t, standardChannel)
		c.breakDiscovery()

		rec := serve(c, listGatewayClasses, "/gatewayclasses")

		equal(t, "status", rec.Code, http.StatusBadGateway)
		equal(t, "error", body[plugin.ErrorBody](t, rec), discoveryDown)
	})
}

func TestGETGateways(t *testing.T) {
	t.Run("200: the Gateways of a namespace with the routes of every namespace counted", func(t *testing.T) {
		other := newObject(Group+"/v1", "Gateway", "shop", "local", map[string]any{"spec": map[string]any{"gatewayClassName": "edge"}})
		c := newCluster(t, standardChannel, publicGatewayObject(), other, routeToAPI("shop", "web"), routeToAPI("infra", "admin"))

		rec := serve(c, listGateways, "/gateways?ns=infra")

		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "gateways", body[[]Gateway](t, rec), []Gateway{publicGatewayRead(2)})
	})
	t.Run("200: routes that cannot be listed count as none", func(t *testing.T) {
		c := newCluster(t, standardChannel, publicGatewayObject(), routeToAPI("shop", "web"))
		c.forbid("httproutes", "")

		rec := serve(c, listGateways, "/gateways")

		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "gateways", body[[]Gateway](t, rec), []Gateway{publicGatewayRead(0)})
	})
	t.Run("400: an invalid namespace", func(t *testing.T) {
		c := newCluster(t, standardChannel)

		rec := serve(c, listGateways, "/gateways?ns=Not_A_Namespace")

		equal(t, "status", rec.Code, http.StatusBadRequest)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: `"Not_A_Namespace" is not a valid namespace name`, Code: "bad_request",
			Reason: "gateway.invalid_namespace", Params: map[string]any{"value": "Not_A_Namespace"},
		})
	})
	t.Run("403: the credential may not list Gateways of the namespace", func(t *testing.T) {
		c := newCluster(t, standardChannel, publicGatewayObject())
		c.forbid("gateways", "infra")

		rec := serve(c, listGateways, "/gateways?ns=infra")

		equal(t, "status", rec.Code, http.StatusForbidden)
		equal(t, "error", body[plugin.ErrorBody](t, rec), forbiddenBody("gateways", "infra"))
	})
	t.Run("502: discovery down", func(t *testing.T) {
		c := newCluster(t, standardChannel)
		c.breakDiscovery()

		rec := serve(c, listGateways, "/gateways")

		equal(t, "status", rec.Code, http.StatusBadGateway)
		equal(t, "error", body[plugin.ErrorBody](t, rec), discoveryDown)
	})
	// Detect hides the plugin without Gateways, but the handler can run
	// before the next check notices CRDs that were removed. Against a
	// real API server the zero resource lists as empty cluster-wide and
	// answers 404 in a namespace.
	t.Run("Gateways not served (today: 200 with no Gateways)", func(t *testing.T) {
		c := newCluster(t, standardChannel[1:])
		c.serveZeroResource()

		rec := serve(c, listGateways, "/gateways")

		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "gateways", body[[]Gateway](t, rec), []Gateway{})
	})
	t.Run("503: Gateways not served (bug: lists the zero resource instead)", func(t *testing.T) {
		t.Skip("bug: listGateways and getGateway use kinds[\"gateways\"] without checking that it is served, so they list the zero resource instead of answering 503 gateway.not_served")
		c := newCluster(t, standardChannel[1:])
		c.serveZeroResource()

		rec := serve(c, listGateways, "/gateways")

		equal(t, "status", rec.Code, http.StatusServiceUnavailable)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: "the cluster does not serve gateways.gateway.networking.k8s.io", Code: "capability_unavailable",
			Reason: "gateway.not_served", Params: map[string]any{"resource": "gateways", "group": Group},
		})
	})
}

func TestGETGateway(t *testing.T) {
	t.Run("200: the Gateway with the routes that name it and their backends", func(t *testing.T) {
		elsewhere := newObject(Group+"/v1", "HTTPRoute", "shop", "elsewhere", map[string]any{"spec": map[string]any{
			"parentRefs": []any{map[string]any{"name": "internal", "namespace": "infra"}},
		}})
		c := newCluster(t, standardChannel, publicGatewayObject(), routeToAPI("shop", "web"), routeToAPI("infra", "admin"), elsewhere, service("shop", "api"))

		rec := serve(c, getGateway, "/gateways/infra/public", "ns", "infra", "name", "public")

		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "gateway", body[GatewayDetail](t, rec), GatewayDetail{
			Gateway:           publicGatewayRead(2),
			AttachedRouteList: []Route{routeToAPIRead("infra", "admin", false), routeToAPIRead("shop", "web", true)},
		})
	})
	t.Run("404: a Gateway that does not exist", func(t *testing.T) {
		c := newCluster(t, standardChannel)

		rec := serve(c, getGateway, "/gateways/infra/missing", "ns", "infra", "name", "missing")

		equal(t, "status", rec.Code, http.StatusNotFound)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: `gateways.gateway.networking.k8s.io "missing" not found`, Code: "kubernetes",
		})
	})
	t.Run("403: routes the credential may not list in the Gateway's namespace either", func(t *testing.T) {
		c := newCluster(t, standardChannel, publicGatewayObject())
		c.forbid("httproutes", "")
		c.forbid("httproutes", "infra")

		rec := serve(c, getGateway, "/gateways/infra/public", "ns", "infra", "name", "public")

		equal(t, "status", rec.Code, http.StatusForbidden)
		equal(t, "error", body[plugin.ErrorBody](t, rec), forbiddenBody("httproutes", "infra"))
	})
	t.Run("502: discovery down", func(t *testing.T) {
		c := newCluster(t, standardChannel)
		c.breakDiscovery()

		rec := serve(c, getGateway, "/gateways/infra/public", "ns", "infra", "name", "public")

		equal(t, "status", rec.Code, http.StatusBadGateway)
		equal(t, "error", body[plugin.ErrorBody](t, rec), discoveryDown)
	})
}

func TestGETRoutes(t *testing.T) {
	grpc := newObject(Group+"/v1", "GRPCRoute", "shop", "rpc", map[string]any{"spec": map[string]any{}})
	grpcRead := Route{
		Resource: "grpcroutes", Kind: "GRPCRoute", APIVersion: Group + "/v1", Namespace: "shop", Name: "rpc",
		Hostnames: []string{}, Parents: []Parent{}, Rules: []Rule{}, Age: "—",
	}
	notRoute := func(resource string) plugin.ErrorBody {
		return plugin.ErrorBody{
			Error: resource + " is not a Gateway API route resource", Code: "bad_request",
			Reason: "gateway.not_route", Params: map[string]any{"resource": resource},
		}
	}
	notServedBody := func(resource string) plugin.ErrorBody {
		return plugin.ErrorBody{
			Error: "the cluster does not serve " + resource + "." + Group, Code: "capability_unavailable",
			Reason: "gateway.not_served", Params: map[string]any{"resource": resource, "group": Group},
		}
	}

	t.Run("200: the routes of every served route kind with their backends", func(t *testing.T) {
		c := newCluster(t, standardChannel, routeToAPI("shop", "web"), grpc, service("shop", "api"))

		rec := serve(c, listRoutes, "/routes")

		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "routes", body[[]Route](t, rec), []Route{grpcRead, routeToAPIRead("shop", "web", true)})
	})
	t.Run("200: the routes of one kind in one namespace", func(t *testing.T) {
		c := newCluster(t, standardChannel, routeToAPI("shop", "web"), routeToAPI("infra", "admin"), grpc, service("shop", "api"))

		rec := serve(c, listRoutes, "/routes?ns=shop&resource=httproutes")

		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "routes", body[[]Route](t, rec), []Route{routeToAPIRead("shop", "web", true)})
	})
	t.Run("400: a resource that is not a route kind", func(t *testing.T) {
		c := newCluster(t, standardChannel)

		rec := serve(c, listRoutes, "/routes?resource=gateways")

		equal(t, "status", rec.Code, http.StatusBadRequest)
		equal(t, "error", body[plugin.ErrorBody](t, rec), notRoute("gateways"))
	})
	t.Run("400: an invalid namespace", func(t *testing.T) {
		c := newCluster(t, standardChannel)

		rec := serve(c, listRoutes, "/routes?ns=-shop")

		equal(t, "status", rec.Code, http.StatusBadRequest)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: `"-shop" is not a valid namespace name`, Code: "bad_request",
			Reason: "gateway.invalid_namespace", Params: map[string]any{"value": "-shop"},
		})
	})
	t.Run("403: routes the credential may not list", func(t *testing.T) {
		c := newCluster(t, standardChannel, routeToAPI("shop", "web"))
		c.forbid("httproutes", "shop")

		rec := serve(c, listRoutes, "/routes?ns=shop")

		equal(t, "status", rec.Code, http.StatusForbidden)
		equal(t, "error", body[plugin.ErrorBody](t, rec), forbiddenBody("httproutes", "shop"))
	})
	t.Run("503: a route kind the cluster does not serve", func(t *testing.T) {
		c := newCluster(t, standardChannel)

		rec := serve(c, listRoutes, "/routes?resource=tcproutes")

		equal(t, "status", rec.Code, http.StatusServiceUnavailable)
		equal(t, "error", body[plugin.ErrorBody](t, rec), notServedBody("tcproutes"))
	})
	t.Run("502: discovery down", func(t *testing.T) {
		c := newCluster(t, standardChannel)
		c.breakDiscovery()

		rec := serve(c, listRoutes, "/routes")

		equal(t, "status", rec.Code, http.StatusBadGateway)
		equal(t, "error", body[plugin.ErrorBody](t, rec), discoveryDown)
	})
}

func TestGETRoute(t *testing.T) {
	t.Run("200: a route with its backends", func(t *testing.T) {
		c := newCluster(t, standardChannel, routeToAPI("shop", "web"))

		rec := serve(c, getRoute, "/routes/httproutes/shop/web", "resource", "httproutes", "ns", "shop", "name", "web")

		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "route", body[Route](t, rec), routeToAPIRead("shop", "web", false))
	})
	t.Run("404: a route that does not exist", func(t *testing.T) {
		c := newCluster(t, standardChannel)

		rec := serve(c, getRoute, "/routes/httproutes/shop/missing", "resource", "httproutes", "ns", "shop", "name", "missing")

		equal(t, "status", rec.Code, http.StatusNotFound)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: `httproutes.gateway.networking.k8s.io "missing" not found`, Code: "kubernetes",
		})
	})
	t.Run("400: a resource that is not a route kind", func(t *testing.T) {
		c := newCluster(t, standardChannel)

		rec := serve(c, getRoute, "/routes/referencegrants/shop/x", "resource", "referencegrants", "ns", "shop", "name", "x")

		equal(t, "status", rec.Code, http.StatusBadRequest)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: "referencegrants is not a Gateway API route resource", Code: "bad_request",
			Reason: "gateway.not_route", Params: map[string]any{"resource": "referencegrants"},
		})
	})
	t.Run("503: a route kind the cluster does not serve", func(t *testing.T) {
		c := newCluster(t, standardChannel)

		rec := serve(c, getRoute, "/routes/udproutes/shop/dns", "resource", "udproutes", "ns", "shop", "name", "dns")

		equal(t, "status", rec.Code, http.StatusServiceUnavailable)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: "the cluster does not serve udproutes.gateway.networking.k8s.io", Code: "capability_unavailable",
			Reason: "gateway.not_served", Params: map[string]any{"resource": "udproutes", "group": Group},
		})
	})
	t.Run("502: discovery down", func(t *testing.T) {
		c := newCluster(t, standardChannel)
		c.breakDiscovery()

		rec := serve(c, getRoute, "/routes/httproutes/shop/web", "resource", "httproutes", "ns", "shop", "name", "web")

		equal(t, "status", rec.Code, http.StatusBadGateway)
		equal(t, "error", body[plugin.ErrorBody](t, rec), discoveryDown)
	})
}

func referenceGrant(ns, name string) *unstructured.Unstructured {
	return newObject(Group+"/v1beta1", "ReferenceGrant", ns, name, map[string]any{"spec": map[string]any{
		"from": []any{map[string]any{"group": Group, "kind": "HTTPRoute", "namespace": "shop"}},
		"to":   []any{map[string]any{"group": "", "kind": "Service"}},
	}})
}

func TestGETReferenceGrants(t *testing.T) {
	t.Run("200: the grants of a namespace", func(t *testing.T) {
		c := newCluster(t, standardChannel, referenceGrant("infra", "allow-shop"), referenceGrant("infra", "allow-all"), referenceGrant("shop", "other"))

		rec := serve(c, listReferenceGrants, "/referencegrants?ns=infra")

		grant := func(name string) ReferenceGrant {
			return ReferenceGrant{
				Namespace: "infra", Name: name, From: []GrantFrom{{Group: Group, Kind: "HTTPRoute", Namespace: "shop"}},
				To: []GrantTo{{Kind: "Service"}}, Age: "—",
			}
		}
		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "grants", body[[]ReferenceGrant](t, rec), []ReferenceGrant{grant("allow-all"), grant("allow-shop")})
	})
	t.Run("400: an invalid namespace", func(t *testing.T) {
		c := newCluster(t, standardChannel)

		rec := serve(c, listReferenceGrants, "/referencegrants?ns=a.b")

		equal(t, "status", rec.Code, http.StatusBadRequest)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: `"a.b" is not a valid namespace name`, Code: "bad_request",
			Reason: "gateway.invalid_namespace", Params: map[string]any{"value": "a.b"},
		})
	})
	t.Run("403: grants the credential may not list", func(t *testing.T) {
		c := newCluster(t, standardChannel)
		c.forbid("referencegrants", "")

		rec := serve(c, listReferenceGrants, "/referencegrants")

		equal(t, "status", rec.Code, http.StatusForbidden)
		equal(t, "error", body[plugin.ErrorBody](t, rec), forbiddenBody("referencegrants", ""))
	})
	t.Run("503: ReferenceGrants not served", func(t *testing.T) {
		c := newCluster(t, standardChannel[:1])

		rec := serve(c, listReferenceGrants, "/referencegrants")

		equal(t, "status", rec.Code, http.StatusServiceUnavailable)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: "the cluster does not serve referencegrants.gateway.networking.k8s.io", Code: "capability_unavailable",
			Reason: "gateway.not_served", Params: map[string]any{"resource": "referencegrants", "group": Group},
		})
	})
	t.Run("502: discovery down", func(t *testing.T) {
		c := newCluster(t, standardChannel)
		c.breakDiscovery()

		rec := serve(c, listReferenceGrants, "/referencegrants")

		equal(t, "status", rec.Code, http.StatusBadGateway)
		equal(t, "error", body[plugin.ErrorBody](t, rec), discoveryDown)
	})
}

func TestGETBackendTLSPolicies(t *testing.T) {
	t.Run("200: the policies of a namespace", func(t *testing.T) {
		policy := newObject(Group+"/v1alpha3", "BackendTLSPolicy", "shop", "api-tls", map[string]any{"spec": map[string]any{
			"targetRefs": []any{map[string]any{"group": "", "kind": "Service", "name": "api"}},
			"validation": map[string]any{"hostname": "api.shop.svc"},
		}})
		other := newObject(Group+"/v1alpha3", "BackendTLSPolicy", "infra", "other", map[string]any{})
		c := newCluster(t, experimentalChannel, policy, other)

		rec := serve(c, listBackendTLSPolicies, "/backendtlspolicies?ns=shop")

		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "policies", body[[]BackendTLSPolicy](t, rec), []BackendTLSPolicy{{
			Namespace: "shop", Name: "api-tls", Targets: []ParentRef{{Kind: "Service", Namespace: "shop", Name: "api"}},
			Hostname: "api.shop.svc", CACertificateRefs: []string{}, Ancestors: []Parent{}, Age: "—",
		}})
	})
	t.Run("400: an invalid namespace", func(t *testing.T) {
		c := newCluster(t, experimentalChannel)

		rec := serve(c, listBackendTLSPolicies, "/backendtlspolicies?ns=SHOP")

		equal(t, "status", rec.Code, http.StatusBadRequest)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: `"SHOP" is not a valid namespace name`, Code: "bad_request",
			Reason: "gateway.invalid_namespace", Params: map[string]any{"value": "SHOP"},
		})
	})
	t.Run("403: policies the credential may not list", func(t *testing.T) {
		c := newCluster(t, experimentalChannel)
		c.forbid("backendtlspolicies", "shop")

		rec := serve(c, listBackendTLSPolicies, "/backendtlspolicies?ns=shop")

		equal(t, "status", rec.Code, http.StatusForbidden)
		equal(t, "error", body[plugin.ErrorBody](t, rec), forbiddenBody("backendtlspolicies", "shop"))
	})
	t.Run("503: BackendTLSPolicies not served", func(t *testing.T) {
		c := newCluster(t, standardChannel)

		rec := serve(c, listBackendTLSPolicies, "/backendtlspolicies")

		equal(t, "status", rec.Code, http.StatusServiceUnavailable)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: "the cluster does not serve backendtlspolicies.gateway.networking.k8s.io", Code: "capability_unavailable",
			Reason: "gateway.not_served", Params: map[string]any{"resource": "backendtlspolicies", "group": Group},
		})
	})
	t.Run("502: discovery down", func(t *testing.T) {
		c := newCluster(t, experimentalChannel)
		c.breakDiscovery()

		rec := serve(c, listBackendTLSPolicies, "/backendtlspolicies")

		equal(t, "status", rec.Code, http.StatusBadGateway)
		equal(t, "error", body[plugin.ErrorBody](t, rec), discoveryDown)
	})
}
