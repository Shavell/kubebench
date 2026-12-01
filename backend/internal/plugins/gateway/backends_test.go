package gateway

import (
	"fmt"
	"testing"
)

func TestBackendsOf(t *testing.T) {
	t.Run("a Service in the route's namespace", func(t *testing.T) {
		rule := map[string]any{"backendRefs": []any{map[string]any{"name": "api", "port": int64(8080)}}}
		equal(t, "backends", backendsOf(rule, "shop"), []Backend{{Kind: "Service", Namespace: "shop", Name: "api", Port: 8080, Service: true}})
	})
	t.Run("a Service of another namespace with a weight", func(t *testing.T) {
		rule := map[string]any{"backendRefs": []any{map[string]any{"group": "", "kind": "Service", "namespace": "infra", "name": "api", "weight": int64(90)}}}
		equal(t, "backends", backendsOf(rule, "shop"), []Backend{{Kind: "Service", Namespace: "infra", Name: "api", Weight: ptr(int64(90)), Service: true}})
	})
	t.Run("a weight of zero", func(t *testing.T) {
		rule := map[string]any{"backendRefs": []any{map[string]any{"name": "api", "weight": int64(0)}}}
		equal(t, "backends", backendsOf(rule, "shop"), []Backend{{Kind: "Service", Namespace: "shop", Name: "api", Weight: ptr(int64(0)), Service: true}})
	})
	t.Run("a backend of another group", func(t *testing.T) {
		rule := map[string]any{"backendRefs": []any{map[string]any{"group": "example.com", "kind": "Bucket", "name": "assets"}}}
		equal(t, "backends", backendsOf(rule, "shop"), []Backend{{Group: "example.com", Kind: "Bucket", Namespace: "shop", Name: "assets"}})
	})
	t.Run("a core kind that is not a Service", func(t *testing.T) {
		rule := map[string]any{"backendRefs": []any{map[string]any{"kind": "ConfigMap", "name": "page"}}}
		equal(t, "backends", backendsOf(rule, "shop"), []Backend{{Kind: "ConfigMap", Namespace: "shop", Name: "page"}})
	})
	t.Run("no backendRefs", func(t *testing.T) {
		equal(t, "backends", backendsOf(map[string]any{}, "shop"), []Backend{})
	})
}

// backendRoute is a route with one rule of the given backends.
func backendRoute(backends ...Backend) Route {
	return Route{Name: "web", Rules: []Rule{{Backends: backends}}}
}

func svc(ns, name string) Backend {
	return Backend{Kind: "Service", Namespace: ns, Name: name, Service: true}
}

func TestNeededNamespaces(t *testing.T) {
	t.Run("Service backends of two namespaces and another kind", func(t *testing.T) {
		routes := []Route{
			backendRoute(svc("shop", "api"), Backend{Group: "example.com", Kind: "Bucket", Namespace: "assets", Name: "b"}),
			backendRoute(svc("infra", "cart"), svc("shop", "web")),
		}
		equal(t, "needed", neededNamespaces(routes), map[string]bool{"shop": true, "infra": true})
	})
	t.Run("routes without Service backends", func(t *testing.T) {
		equal(t, "needed", neededNamespaces([]Route{backendRoute()}), map[string]bool{})
	})
}

func namespaces(n int) map[string]bool {
	out := map[string]bool{}
	for i := range n {
		out[fmt.Sprintf("ns-%02d", i)] = true
	}
	return out
}

func TestListScopes(t *testing.T) {
	t.Run("one namespace", func(t *testing.T) {
		equal(t, "scopes", listScopes(map[string]bool{"shop": true}), []string{"shop"})
	})
	t.Run("ten namespaces", func(t *testing.T) {
		equal(t, "scopes", listScopes(namespaces(10)), []string{"ns-00", "ns-01", "ns-02", "ns-03", "ns-04", "ns-05", "ns-06", "ns-07", "ns-08", "ns-09"})
	})
	t.Run("eleven namespaces", func(t *testing.T) {
		equal(t, "scopes", listScopes(namespaces(11)), []string{""})
	})
	t.Run("no namespaces", func(t *testing.T) {
		equal(t, "scopes", listScopes(map[string]bool{}), []string{})
	})
}

func TestMarkExists(t *testing.T) {
	t.Run("a Service of a listed namespace that exists", func(t *testing.T) {
		routes := []Route{backendRoute(svc("shop", "api"))}
		markExists(routes, map[string]bool{"shop": true}, map[string]bool{"shop/api": true})
		equal(t, "backends", routes[0].Rules[0].Backends, []Backend{{Kind: "Service", Namespace: "shop", Name: "api", Service: true, Exists: ptr(true)}})
	})
	t.Run("a Service of a listed namespace that does not exist", func(t *testing.T) {
		routes := []Route{backendRoute(svc("shop", "gone"))}
		markExists(routes, map[string]bool{"shop": true}, map[string]bool{"shop/api": true})
		equal(t, "backends", routes[0].Rules[0].Backends, []Backend{{Kind: "Service", Namespace: "shop", Name: "gone", Service: true, Exists: ptr(false)}})
	})
	t.Run("a Service of a namespace that was not listed", func(t *testing.T) {
		routes := []Route{backendRoute(svc("infra", "api"))}
		markExists(routes, map[string]bool{"shop": true}, map[string]bool{"infra/api": true})
		equal(t, "backends", routes[0].Rules[0].Backends, []Backend{svc("infra", "api")})
	})
	t.Run("a Service when every namespace was listed", func(t *testing.T) {
		routes := []Route{backendRoute(svc("infra", "api"))}
		markExists(routes, map[string]bool{"": true}, map[string]bool{"infra/api": true})
		equal(t, "backends", routes[0].Rules[0].Backends, []Backend{{Kind: "Service", Namespace: "infra", Name: "api", Service: true, Exists: ptr(true)}})
	})
	t.Run("a backend that is not a Service", func(t *testing.T) {
		bucket := Backend{Group: "example.com", Kind: "Bucket", Namespace: "shop", Name: "api"}
		routes := []Route{backendRoute(bucket)}
		markExists(routes, map[string]bool{"": true}, map[string]bool{"shop/api": true})
		equal(t, "backends", routes[0].Rules[0].Backends, []Backend{bucket})
	})
}
