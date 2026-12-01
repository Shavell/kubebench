package gateway

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestToGatewayClass(t *testing.T) {
	t.Run("an accepted class", func(t *testing.T) {
		obj := map[string]any{
			"metadata": map[string]any{"name": "edge"},
			"spec":     map[string]any{"controllerName": "example.com/gateway", "description": "Shared edge proxy"},
			"status":   map[string]any{"conditions": []any{map[string]any{"type": "Accepted", "status": "True", "reason": "Accepted"}}},
		}
		equal(t, "class", toGatewayClass(obj), GatewayClass{
			Name: "edge", Controller: "example.com/gateway", Description: "Shared edge proxy", Accepted: "True",
			Conditions: []Condition{{Type: "Accepted", Status: "True", Reason: "Accepted"}}, Age: "—",
		})
	})
	t.Run("a class no controller reported on", func(t *testing.T) {
		obj := map[string]any{"metadata": map[string]any{"name": "edge"}}
		equal(t, "class", toGatewayClass(obj), GatewayClass{Name: "edge", Conditions: []Condition{}, Age: "—"})
	})
}

// gatewayObject is a Gateway shop/public with the given spec and status.
func gatewayObject(spec, status map[string]any) map[string]any {
	obj := map[string]any{"metadata": map[string]any{"namespace": "shop", "name": "public"}, "spec": spec}
	if status != nil {
		obj["status"] = status
	}
	return obj
}

func TestToGateway(t *testing.T) {
	t.Run("a Gateway nothing reported on", func(t *testing.T) {
		obj := gatewayObject(map[string]any{"gatewayClassName": "edge"}, nil)
		equal(t, "gateway", toGateway(obj), Gateway{
			Namespace: "shop", Name: "public", Class: "edge", Addresses: []string{}, Listeners: []Listener{},
			Conditions: []Condition{}, Age: "—",
		})
	})
	t.Run("a Gateway accepted and programmed", func(t *testing.T) {
		obj := gatewayObject(map[string]any{"gatewayClassName": "edge"}, map[string]any{"conditions": []any{
			map[string]any{"type": "Accepted", "status": "True"}, map[string]any{"type": "Programmed", "status": "False", "reason": "Pending"},
		}})
		equal(t, "gateway", toGateway(obj), Gateway{
			Namespace: "shop", Name: "public", Class: "edge", Addresses: []string{}, Listeners: []Listener{},
			Accepted: "True", Programmed: "False",
			Conditions: []Condition{{Type: "Accepted", Status: "True"}, {Type: "Programmed", Status: "False", Reason: "Pending"}}, Age: "—",
		})
	})
	t.Run("addresses in the status and the spec", func(t *testing.T) {
		obj := gatewayObject(
			map[string]any{"addresses": []any{map[string]any{"type": "IPAddress", "value": "10.0.0.1"}}},
			map[string]any{"addresses": []any{map[string]any{"type": "IPAddress", "value": "203.0.113.7"}, map[string]any{"type": "Hostname", "value": "lb.example.com"}}},
		)
		equal(t, "addresses", toGateway(obj).Addresses, []string{"203.0.113.7", "lb.example.com"})
	})
	t.Run("addresses only in the spec", func(t *testing.T) {
		obj := gatewayObject(map[string]any{"addresses": []any{map[string]any{"type": "IPAddress", "value": "10.0.0.1"}}}, nil)
		equal(t, "addresses", toGateway(obj).Addresses, []string{"10.0.0.1"})
	})
	t.Run("a listener with only a name, protocol and port", func(t *testing.T) {
		obj := gatewayObject(map[string]any{"listeners": []any{map[string]any{"name": "http", "protocol": "HTTP", "port": int64(80)}}}, nil)
		equal(t, "listeners", toGateway(obj).Listeners, []Listener{{
			Name: "http", Protocol: "HTTP", Port: 80, CertificateRefs: []string{}, AllowedRoutes: "Same",
			AllowedKinds: []string{}, Conditions: []Condition{},
		}})
	})
	t.Run("a listener with every field set", func(t *testing.T) {
		obj := gatewayObject(map[string]any{"listeners": []any{map[string]any{
			"name": "https", "protocol": "HTTPS", "port": int64(443), "hostname": "*.example.com",
			"tls": map[string]any{"mode": "Terminate", "certificateRefs": []any{
				map[string]any{"name": "wildcard"},
				map[string]any{"kind": "ConfigMap", "namespace": "certs", "name": "bundle"},
			}},
			"allowedRoutes": map[string]any{
				"namespaces": map[string]any{"from": "All"},
				"kinds":      []any{map[string]any{"group": Group, "kind": "HTTPRoute"}, map[string]any{"kind": "GRPCRoute"}},
			},
		}}}, map[string]any{"listeners": []any{map[string]any{
			"name": "https", "attachedRoutes": int64(3),
			"conditions": []any{map[string]any{"type": "Programmed", "status": "False", "reason": "InvalidCertificateRef"}},
		}}})
		equal(t, "listeners", toGateway(obj).Listeners, []Listener{{
			Name: "https", Protocol: "HTTPS", Port: 443, Hostname: "*.example.com", TLSMode: "Terminate",
			CertificateRefs: []string{"Secret/wildcard", "ConfigMap/certs/bundle"}, AllowedRoutes: "All",
			AllowedKinds: []string{"HTTPRoute", "GRPCRoute"}, AttachedRoutes: 3, Programmed: "False",
			Conditions: []Condition{{Type: "Programmed", Status: "False", Reason: "InvalidCertificateRef"}},
		}})
	})
	t.Run("a status listener the spec does not have", func(t *testing.T) {
		obj := gatewayObject(map[string]any{}, map[string]any{"listeners": []any{map[string]any{"name": "old", "attachedRoutes": int64(2)}}})
		got := toGateway(obj)
		equal(t, "listeners", got.Listeners, []Listener{})
		equal(t, "attached routes", got.AttachedRoutes, int64(0))
	})
	t.Run("attached routes of two listeners", func(t *testing.T) {
		obj := gatewayObject(
			map[string]any{"listeners": []any{map[string]any{"name": "http"}, map[string]any{"name": "https"}}},
			map[string]any{"listeners": []any{map[string]any{"name": "http", "attachedRoutes": int64(2)}, map[string]any{"name": "https", "attachedRoutes": int64(1)}}},
		)
		equal(t, "attached routes", toGateway(obj).AttachedRoutes, int64(3))
	})
}

func parentRoute(parents ...ParentRef) Route {
	r := Route{Name: "web"}
	for _, p := range parents {
		r.Parents = append(r.Parents, Parent{ParentRef: p})
	}
	return r
}

var publicGateway = ParentRef{Group: Group, Kind: "Gateway", Namespace: "infra", Name: "public"}

func TestNamesGateway(t *testing.T) {
	t.Run("a route whose parent is the Gateway", func(t *testing.T) {
		equal(t, "names", namesGateway(parentRoute(publicGateway), "infra", "public"), true)
	})
	t.Run("a route whose second parent is the Gateway", func(t *testing.T) {
		other := ParentRef{Group: Group, Kind: "Gateway", Namespace: "infra", Name: "internal"}
		equal(t, "names", namesGateway(parentRoute(other, publicGateway), "infra", "public"), true)
	})
	t.Run("a parent of another group", func(t *testing.T) {
		p := publicGateway
		p.Group = "example.com"
		equal(t, "names", namesGateway(parentRoute(p), "infra", "public"), false)
	})
	t.Run("a parent of another kind", func(t *testing.T) {
		p := publicGateway
		p.Kind = "Service"
		equal(t, "names", namesGateway(parentRoute(p), "infra", "public"), false)
	})
	t.Run("a Gateway of the same name in another namespace", func(t *testing.T) {
		equal(t, "names", namesGateway(parentRoute(publicGateway), "shop", "public"), false)
	})
	t.Run("another Gateway of the namespace", func(t *testing.T) {
		equal(t, "names", namesGateway(parentRoute(publicGateway), "infra", "internal"), false)
	})
	t.Run("a route without parents", func(t *testing.T) {
		equal(t, "names", namesGateway(Route{}, "infra", "public"), false)
	})
}

func TestAttachedTo(t *testing.T) {
	t.Run("routes of the Gateway and of another", func(t *testing.T) {
		other := ParentRef{Group: Group, Kind: "Gateway", Namespace: "infra", Name: "internal"}
		a, b := parentRoute(publicGateway), parentRoute(other)
		a.Name, b.Name = "a", "b"
		equal(t, "attached", attachedTo([]Route{a, b}, "infra", "public"), []Route{a})
	})
	t.Run("no routes of the Gateway", func(t *testing.T) {
		equal(t, "attached", attachedTo([]Route{parentRoute()}, "infra", "public"), []Route{})
	})
}

func TestClassCounts(t *testing.T) {
	t.Run("Gateways of two classes", func(t *testing.T) {
		gws := []unstructured.Unstructured{
			{Object: map[string]any{"spec": map[string]any{"gatewayClassName": "edge"}}},
			{Object: map[string]any{"spec": map[string]any{"gatewayClassName": "internal"}}},
			{Object: map[string]any{"spec": map[string]any{"gatewayClassName": "edge"}}},
		}
		equal(t, "counts", classCounts(gws), map[string]int{"edge": 2, "internal": 1})
	})
	t.Run("a Gateway without a class", func(t *testing.T) {
		gws := []unstructured.Unstructured{{Object: map[string]any{"spec": map[string]any{}}}}
		equal(t, "counts", classCounts(gws), map[string]int{"": 1})
	})
	t.Run("no Gateways", func(t *testing.T) {
		equal(t, "counts", classCounts(nil), map[string]int{})
	})
}

func TestSortGateways(t *testing.T) {
	gws := []Gateway{{Namespace: "shop", Name: "a"}, {Namespace: "infra", Name: "z"}, {Namespace: "infra", Name: "b"}}
	sortGateways(gws)
	equal(t, "sorted", gws, []Gateway{{Namespace: "infra", Name: "b"}, {Namespace: "infra", Name: "z"}, {Namespace: "shop", Name: "a"}})
}
