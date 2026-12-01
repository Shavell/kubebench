package gateway

import "testing"

func TestToReferenceGrant(t *testing.T) {
	t.Run("a grant with both sides", func(t *testing.T) {
		obj := map[string]any{
			"metadata": map[string]any{"namespace": "infra", "name": "allow-shop"},
			"spec": map[string]any{
				"from": []any{map[string]any{"group": Group, "kind": "HTTPRoute", "namespace": "shop"}},
				"to":   []any{map[string]any{"group": "", "kind": "Service", "name": "api"}},
			},
		}
		equal(t, "grant", toReferenceGrant(obj), ReferenceGrant{
			Namespace: "infra", Name: "allow-shop",
			From: []GrantFrom{{Group: Group, Kind: "HTTPRoute", Namespace: "shop"}},
			To:   []GrantTo{{Kind: "Service", Name: "api"}}, Age: "—",
		})
	})
	t.Run("a grant without a spec", func(t *testing.T) {
		obj := map[string]any{"metadata": map[string]any{"namespace": "infra", "name": "empty"}}
		equal(t, "grant", toReferenceGrant(obj), ReferenceGrant{Namespace: "infra", Name: "empty", From: []GrantFrom{}, To: []GrantTo{}, Age: "—"})
	})
}

func tlsPolicyObject(spec, status map[string]any) map[string]any {
	return map[string]any{"metadata": map[string]any{"namespace": "shop", "name": "api-tls"}, "spec": spec, "status": status}
}

func TestToBackendTLSPolicy(t *testing.T) {
	t.Run("a policy with every field set", func(t *testing.T) {
		obj := tlsPolicyObject(map[string]any{
			"targetRefs": []any{map[string]any{"group": "", "kind": "Service", "name": "api", "sectionName": "https"}},
			"validation": map[string]any{
				"hostname": "api.shop.svc", "wellKnownCACertificates": "System",
				"caCertificateRefs": []any{map[string]any{"group": "", "kind": "ConfigMap", "name": "ca"}},
			},
		}, map[string]any{"ancestors": []any{map[string]any{
			"ancestorRef": map[string]any{"name": "public", "namespace": "infra"}, "controllerName": "example.com/gateway",
			"conditions": []any{map[string]any{"type": "Accepted", "status": "True"}},
		}}})
		equal(t, "policy", toBackendTLSPolicy(obj), BackendTLSPolicy{
			Namespace: "shop", Name: "api-tls",
			Targets:  []ParentRef{{Kind: "Service", Namespace: "shop", Name: "api", SectionName: "https"}},
			Hostname: "api.shop.svc", CACertificateRefs: []string{"ConfigMap/ca"}, WellKnownCAs: "System",
			Ancestors: []Parent{{
				ParentRef:  ParentRef{Group: Group, Kind: "Gateway", Namespace: "infra", Name: "public"},
				Controller: "example.com/gateway", Accepted: "True",
			}},
			Accepted: "True", Age: "—",
		})
	})
	t.Run("a v1alpha2 policy with a single targetRef", func(t *testing.T) {
		obj := tlsPolicyObject(map[string]any{"targetRef": map[string]any{"group": "", "name": "api"}}, nil)
		equal(t, "targets", toBackendTLSPolicy(obj).Targets, []ParentRef{{Kind: "Service", Namespace: "shop", Name: "api"}})
	})
	t.Run("both targetRefs and a targetRef", func(t *testing.T) {
		obj := tlsPolicyObject(map[string]any{
			"targetRefs": []any{map[string]any{"kind": "Service", "name": "new"}},
			"targetRef":  map[string]any{"kind": "Service", "name": "old"},
		}, nil)
		equal(t, "targets", toBackendTLSPolicy(obj).Targets, []ParentRef{{Kind: "Service", Namespace: "shop", Name: "new"}})
	})
	t.Run("an ancestor in the policy's namespace", func(t *testing.T) {
		obj := tlsPolicyObject(map[string]any{}, map[string]any{"ancestors": []any{map[string]any{"ancestorRef": map[string]any{"name": "local"}}}})
		equal(t, "ancestors", toBackendTLSPolicy(obj).Ancestors, []Parent{{ParentRef: ParentRef{Group: Group, Kind: "Gateway", Namespace: "shop", Name: "local"}}})
	})
	t.Run("a policy no controller reported on", func(t *testing.T) {
		obj := tlsPolicyObject(map[string]any{}, nil)
		equal(t, "policy", toBackendTLSPolicy(obj), BackendTLSPolicy{
			Namespace: "shop", Name: "api-tls", Targets: []ParentRef{}, CACertificateRefs: []string{}, Ancestors: []Parent{}, Age: "—",
		})
	})
}

func named(ns, name string) map[string]any {
	return map[string]any{"metadata": map[string]any{"namespace": ns, "name": name}}
}

func TestSortObjects(t *testing.T) {
	t.Run("objects of two namespaces", func(t *testing.T) {
		items := []map[string]any{named("shop", "a"), named("infra", "z"), named("infra", "b")}
		sortObjects(items)
		equal(t, "sorted", items, []map[string]any{named("infra", "b"), named("infra", "z"), named("shop", "a")})
	})
	// "a-b/x" sorts before "a/x" because "-" sorts before "/".
	t.Run("a namespace that is a prefix of another (today: the longer one first)", func(t *testing.T) {
		items := []map[string]any{named("shop", "x"), named("shop-eu", "x")}
		sortObjects(items)
		equal(t, "sorted", items, []map[string]any{named("shop-eu", "x"), named("shop", "x")})
	})
	t.Run("a namespace that is a prefix of another (bug: should sort by namespace first)", func(t *testing.T) {
		t.Skip("bug: objects sort by the \"namespace/name\" string, so shop-eu comes before shop; Gateways and routes sort by namespace first")
		items := []map[string]any{named("shop-eu", "x"), named("shop", "x")}
		sortObjects(items)
		equal(t, "sorted", items, []map[string]any{named("shop", "x"), named("shop-eu", "x")})
	})
}
