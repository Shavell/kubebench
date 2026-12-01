package gateway

import "testing"

func TestNormalizeParent(t *testing.T) {
	t.Run("a parentRef with only a name", func(t *testing.T) {
		ref := map[string]any{"name": "public"}
		equal(t, "parent", normalizeParent(ref, "shop"), ParentRef{Group: Group, Kind: "Gateway", Namespace: "shop", Name: "public"})
	})
	t.Run("a parentRef with every field set", func(t *testing.T) {
		ref := map[string]any{"group": "example.com", "kind": "Mesh", "namespace": "infra", "name": "mesh", "sectionName": "http", "port": int64(8080)}
		equal(t, "parent", normalizeParent(ref, "shop"), ParentRef{Group: "example.com", Kind: "Mesh", Namespace: "infra", Name: "mesh", SectionName: "http", Port: 8080})
	})
	t.Run("a parentRef of the core group", func(t *testing.T) {
		ref := map[string]any{"group": "", "kind": "Service", "name": "api"}
		equal(t, "parent", normalizeParent(ref, "shop"), ParentRef{Group: "", Kind: "Service", Namespace: "shop", Name: "api"})
	})
	t.Run("no parentRef", func(t *testing.T) {
		equal(t, "parent", normalizeParent(nil, "shop"), ParentRef{Group: Group, Kind: "Gateway", Namespace: "shop"})
	})
}

func TestReportedParent(t *testing.T) {
	ref := ParentRef{Group: Group, Kind: "Gateway", Namespace: "infra", Name: "public"}
	t.Run("a parent that accepted the route", func(t *testing.T) {
		st := map[string]any{"controllerName": "example.com/gateway", "conditions": []any{
			map[string]any{"type": "Accepted", "status": "True"}, map[string]any{"type": "ResolvedRefs", "status": "True"},
		}}
		equal(t, "parent", reportedParent(ref, st), Parent{ParentRef: ref, Controller: "example.com/gateway", Accepted: "True", ResolvedRefs: "True"})
	})
	t.Run("a parent with two conditions that are not True", func(t *testing.T) {
		st := map[string]any{"conditions": []any{
			map[string]any{"type": "Accepted", "status": "True"},
			map[string]any{"type": "ResolvedRefs", "status": "False", "reason": "BackendNotFound", "message": "api not found"},
			map[string]any{"type": "Programmed", "status": "Unknown", "reason": "Pending", "message": "waiting"},
		}}
		equal(t, "parent", reportedParent(ref, st), Parent{ParentRef: ref, Accepted: "True", ResolvedRefs: "False", Reason: "BackendNotFound", Message: "api not found"})
	})
	t.Run("a status entry without conditions", func(t *testing.T) {
		equal(t, "parent", reportedParent(ref, map[string]any{}), Parent{ParentRef: ref})
	})
}

func routeObject(spec, status map[string]any) map[string]any {
	return map[string]any{"metadata": map[string]any{"namespace": "shop", "name": "web"}, "spec": spec, "status": status}
}

func TestParents(t *testing.T) {
	public := ParentRef{Group: Group, Kind: "Gateway", Namespace: "infra", Name: "public"}
	t.Run("a parentRef its controller reported on with the defaults written out", func(t *testing.T) {
		obj := routeObject(
			map[string]any{"parentRefs": []any{map[string]any{"name": "public", "namespace": "infra"}}},
			map[string]any{"parents": []any{map[string]any{
				"parentRef":  map[string]any{"group": Group, "kind": "Gateway", "namespace": "infra", "name": "public"},
				"conditions": []any{map[string]any{"type": "Accepted", "status": "True"}},
			}}},
		)
		equal(t, "parents", parents(obj, "shop"), []Parent{{ParentRef: public, Accepted: "True"}})
	})
	t.Run("a parentRef no controller reported on", func(t *testing.T) {
		obj := routeObject(map[string]any{"parentRefs": []any{map[string]any{"name": "public", "namespace": "infra"}}}, nil)
		equal(t, "parents", parents(obj, "shop"), []Parent{{ParentRef: public}})
	})
	t.Run("a status entry for another section of the parent", func(t *testing.T) {
		obj := routeObject(
			map[string]any{"parentRefs": []any{map[string]any{"name": "public", "namespace": "infra", "sectionName": "https"}}},
			map[string]any{"parents": []any{map[string]any{
				"parentRef":  map[string]any{"name": "public", "namespace": "infra", "sectionName": "http"},
				"conditions": []any{map[string]any{"type": "Accepted", "status": "True"}},
			}}},
		)
		https := public
		https.SectionName = "https"
		equal(t, "parents", parents(obj, "shop"), []Parent{{ParentRef: https}})
	})
	t.Run("a parentRef in the route's namespace", func(t *testing.T) {
		obj := routeObject(
			map[string]any{"parentRefs": []any{map[string]any{"name": "local"}}},
			map[string]any{"parents": []any{map[string]any{
				"parentRef":  map[string]any{"name": "local"},
				"conditions": []any{map[string]any{"type": "Accepted", "status": "False", "reason": "NotAllowedByListeners"}},
			}}},
		)
		equal(t, "parents", parents(obj, "shop"), []Parent{{
			ParentRef: ParentRef{Group: Group, Kind: "Gateway", Namespace: "shop", Name: "local"}, Accepted: "False", Reason: "NotAllowedByListeners",
		}})
	})
	t.Run("no parentRefs", func(t *testing.T) {
		equal(t, "parents", parents(routeObject(map[string]any{}, nil), "shop"), []Parent{})
	})
}

func acceptedBy(statuses ...string) []Parent {
	out := []Parent{}
	for _, s := range statuses {
		out = append(out, Parent{Accepted: s})
	}
	return out
}

func TestAccepted(t *testing.T) {
	t.Run("no parents", func(t *testing.T) {
		equal(t, "accepted", accepted(acceptedBy()), "")
	})
	t.Run("every parent accepted it", func(t *testing.T) {
		equal(t, "accepted", accepted(acceptedBy("True", "True")), "True")
	})
	t.Run("one parent refused it", func(t *testing.T) {
		equal(t, "accepted", accepted(acceptedBy("True", "False", "True")), "False")
	})
	t.Run("one parent refused it and one did not report", func(t *testing.T) {
		equal(t, "accepted", accepted(acceptedBy("", "False")), "False")
	})
	t.Run("one parent accepted it and one did not report", func(t *testing.T) {
		equal(t, "accepted", accepted(acceptedBy("True", "")), "Unknown")
	})
	t.Run("a parent that reported Unknown", func(t *testing.T) {
		equal(t, "accepted", accepted(acceptedBy("Unknown")), "Unknown")
	})
	t.Run("no parent reported", func(t *testing.T) {
		equal(t, "accepted", accepted(acceptedBy("", "")), "")
	})
}
