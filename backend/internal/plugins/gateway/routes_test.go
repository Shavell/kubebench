package gateway

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"
)

func TestMatchesOf(t *testing.T) {
	t.Run("an HTTP match with every field set", func(t *testing.T) {
		rule := map[string]any{"matches": []any{map[string]any{
			"path":        map[string]any{"type": "Exact", "value": "/login"},
			"method":      "POST",
			"headers":     []any{map[string]any{"name": "x-env", "value": "canary"}},
			"queryParams": []any{map[string]any{"type": "RegularExpression", "name": "v", "value": "^2"}},
		}}}
		equal(t, "matches", matchesOf(rule), []Match{{Path: "Exact /login", Method: "POST", Headers: []string{"x-env=canary"}, QueryParams: []string{"v~^2"}}})
	})
	t.Run("a path without a type", func(t *testing.T) {
		rule := map[string]any{"matches": []any{map[string]any{"path": map[string]any{"value": "/api"}}}}
		equal(t, "matches", matchesOf(rule), []Match{{Path: "PathPrefix /api"}})
	})
	t.Run("a gRPC method", func(t *testing.T) {
		rule := map[string]any{"matches": []any{map[string]any{"method": map[string]any{"service": "shop.Cart", "method": "Add"}}}}
		equal(t, "matches", matchesOf(rule), []Match{{Method: "shop.Cart/Add"}})
	})
	t.Run("an empty match", func(t *testing.T) {
		rule := map[string]any{"matches": []any{map[string]any{}}}
		equal(t, "matches", matchesOf(rule), []Match{{}})
	})
	t.Run("no matches", func(t *testing.T) {
		equal(t, "matches", matchesOf(map[string]any{}), []Match{})
	})
}

func TestNameValues(t *testing.T) {
	t.Run("an exact match", func(t *testing.T) {
		items := []map[string]any{{"type": "Exact", "name": "x-env", "value": "canary"}}
		equal(t, "values", nameValues(items), []string{"x-env=canary"})
	})
	t.Run("a match without a type", func(t *testing.T) {
		items := []map[string]any{{"name": "x-env", "value": "canary"}}
		equal(t, "values", nameValues(items), []string{"x-env=canary"})
	})
	t.Run("a regular expression", func(t *testing.T) {
		items := []map[string]any{{"type": "RegularExpression", "name": "x-env", "value": "can.*"}}
		equal(t, "values", nameValues(items), []string{"x-env~can.*"})
	})
	t.Run("no matches", func(t *testing.T) {
		equal(t, "values", nameValues(nil), nil)
	})
}

func TestFiltersOf(t *testing.T) {
	t.Run("two filters", func(t *testing.T) {
		rule := map[string]any{"filters": []any{map[string]any{"type": "RequestHeaderModifier"}, map[string]any{"type": "URLRewrite"}}}
		equal(t, "filters", filtersOf(rule), []string{"RequestHeaderModifier", "URLRewrite"})
	})
	t.Run("no filters", func(t *testing.T) {
		equal(t, "filters", filtersOf(map[string]any{}), []string{})
	})
}

var httpRoutes = Kind{Resource: "httproutes", Kind: "HTTPRoute", APIVersion: Group + "/v1", Namespaced: true, Route: true}

func TestToRoute(t *testing.T) {
	t.Run("a route with a parent, hostnames and a rule", func(t *testing.T) {
		obj := routeObject(map[string]any{
			"parentRefs": []any{map[string]any{"name": "public", "namespace": "infra"}},
			"hostnames":  []any{"shop.example.com"},
			"rules": []any{map[string]any{
				"name":        "api",
				"matches":     []any{map[string]any{"path": map[string]any{"value": "/api"}}},
				"filters":     []any{map[string]any{"type": "URLRewrite"}},
				"backendRefs": []any{map[string]any{"name": "api", "port": int64(8080)}},
			}},
		}, map[string]any{"parents": []any{map[string]any{
			"parentRef":  map[string]any{"name": "public", "namespace": "infra"},
			"conditions": []any{map[string]any{"type": "Accepted", "status": "True"}},
		}}})
		equal(t, "route", toRoute(httpRoutes, obj), Route{
			Resource: "httproutes", Kind: "HTTPRoute", APIVersion: Group + "/v1", Namespace: "shop", Name: "web",
			Hostnames: []string{"shop.example.com"},
			Parents:   []Parent{{ParentRef: ParentRef{Group: Group, Kind: "Gateway", Namespace: "infra", Name: "public"}, Accepted: "True"}},
			Rules: []Rule{{
				Name: "api", Matches: []Match{{Path: "PathPrefix /api"}}, Filters: []string{"URLRewrite"},
				Backends: []Backend{{Kind: "Service", Namespace: "shop", Name: "api", Port: 8080, Service: true}},
			}},
			Accepted: "True", Age: "—",
		})
	})
	t.Run("a route without parents or rules", func(t *testing.T) {
		equal(t, "route", toRoute(httpRoutes, routeObject(map[string]any{}, nil)), Route{
			Resource: "httproutes", Kind: "HTTPRoute", APIVersion: Group + "/v1", Namespace: "shop", Name: "web",
			Hostnames: []string{}, Parents: []Parent{}, Rules: []Rule{}, Age: "—",
		})
	})
}

type routeKindResult struct {
	Kind    Kind
	Verdict int
}

func TestRouteKind(t *testing.T) {
	kinds := map[string]Kind{"httproutes": httpRoutes, "gateways": {Resource: "gateways", Kind: "Gateway"}}
	run := func(resource string) routeKindResult {
		k, v := routeKind(kinds, resource)
		return routeKindResult{k, v}
	}
	t.Run("a served route kind", func(t *testing.T) {
		equal(t, "verdict", run("httproutes"), routeKindResult{httpRoutes, routeServed})
	})
	t.Run("a route kind the cluster does not serve", func(t *testing.T) {
		equal(t, "verdict", run("tcproutes"), routeKindResult{Kind{}, routeNotServed})
	})
	t.Run("a served kind that is not a route", func(t *testing.T) {
		equal(t, "verdict", run("gateways"), routeKindResult{Kind{Resource: "gateways", Kind: "Gateway"}, notARoute})
	})
	t.Run("a resource of no Gateway API kind", func(t *testing.T) {
		equal(t, "verdict", run("services"), routeKindResult{Kind{}, notARoute})
	})
}

func TestIsKnownRoute(t *testing.T) {
	t.Run("a route kind", func(t *testing.T) {
		equal(t, "known", isKnownRoute("udproutes"), true)
	})
	t.Run("a Gateway API kind that is not a route", func(t *testing.T) {
		equal(t, "known", isKnownRoute("referencegrants"), false)
	})
	t.Run("an unknown resource", func(t *testing.T) {
		equal(t, "known", isKnownRoute("ingresses"), false)
	})
}

func TestSortRoutes(t *testing.T) {
	routes := []Route{
		{Namespace: "shop", Name: "web", Kind: "HTTPRoute"},
		{Namespace: "infra", Name: "web", Kind: "HTTPRoute"},
		{Namespace: "shop", Name: "web", Kind: "GRPCRoute"},
		{Namespace: "shop", Name: "api", Kind: "HTTPRoute"},
	}
	sortRoutes(routes)
	equal(t, "sorted", routes, []Route{
		{Namespace: "infra", Name: "web", Kind: "HTTPRoute"},
		{Namespace: "shop", Name: "api", Kind: "HTTPRoute"},
		{Namespace: "shop", Name: "web", Kind: "GRPCRoute"},
		{Namespace: "shop", Name: "web", Kind: "HTTPRoute"},
	})
}

// httpRoute is an HTTPRoute ns/name attached to the Gateway infra/public.
func httpRoute(ns, name string) *unstructured.Unstructured {
	return newObject(Group+"/v1", "HTTPRoute", ns, name, map[string]any{
		"spec": map[string]any{"parentRefs": []any{map[string]any{"name": "public", "namespace": "infra"}}},
	})
}

// routeOf is httpRoute as the plugin reads it.
func routeOf(ns, name string) Route {
	return Route{
		Resource: "httproutes", Kind: "HTTPRoute", APIVersion: Group + "/v1", Namespace: ns, Name: name, Hostnames: []string{},
		Parents: []Parent{{ParentRef: ParentRef{Group: Group, Kind: "Gateway", Namespace: "infra", Name: "public"}}},
		Rules:   []Rule{}, Age: "—",
	}
}

func TestAttachableRoutes(t *testing.T) {
	type result struct {
		Routes []Route
		Err    error
	}
	run := func(c *testCluster, fallback string) result {
		kinds, err := served(c.ctx)
		if err != nil {
			t.Fatal(err)
		}
		routes, err := attachableRoutes(t.Context(), c.ctx.Runtime, kinds, fallback)
		return result{routes, err}
	}

	t.Run("routes of every namespace", func(t *testing.T) {
		c := newCluster(t, standardChannel, httpRoute("shop", "web"), httpRoute("infra", "admin"))
		equal(t, "routes", run(c, "infra"), result{Routes: []Route{routeOf("infra", "admin"), routeOf("shop", "web")}})
	})
	t.Run("a credential that may list routes only in the fallback namespace", func(t *testing.T) {
		c := newCluster(t, standardChannel, httpRoute("shop", "web"), httpRoute("infra", "admin"))
		c.forbid("httproutes", "")
		equal(t, "routes", run(c, "infra"), result{Routes: []Route{routeOf("infra", "admin")}})
	})
	t.Run("a credential that may not list routes cluster-wide, without a fallback", func(t *testing.T) {
		c := newCluster(t, standardChannel, httpRoute("shop", "web"))
		c.forbid("httproutes", "")
		equal(t, "routes", run(c, ""), result{Err: forbidden("httproutes", "")})
	})
	t.Run("a list that fails for another reason", func(t *testing.T) {
		c := newCluster(t, standardChannel, httpRoute("shop", "web"))
		c.dyn.PrependReactor("list", "httproutes", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, errDiscovery
		})
		equal(t, "routes", run(c, "infra"), result{Err: errDiscovery})
	})
}
