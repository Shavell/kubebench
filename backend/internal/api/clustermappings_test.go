package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"kubebench/internal/identity"
	"kubebench/internal/plugin"
	"kubebench/internal/store"
)

// clusterRoleOf is the role the user has on the cluster ("" for none).
func clusterRoleOf(t *testing.T, e *testEnv, username string, clusterID int64) string {
	t.Helper()
	u, err := e.store.UserByUsername(username)
	if err != nil {
		t.Fatal(err)
	}
	role, err := e.store.ClusterRole(u, clusterID)
	if err != nil {
		t.Fatal(err)
	}
	return role
}

// auditDetail is the detail of the last audit row of action.
func auditDetail(t *testing.T, e *testEnv, action string) string {
	t.Helper()
	detail, found := "", false
	for _, r := range e.audit() {
		if r.Action == action {
			detail, found = r.Detail, true
		}
	}
	if !found {
		t.Fatalf("no audit row %q", action)
	}
	return detail
}

// Group mappings hold their cluster's ID: a renamed cluster keeps them,
// and its groups keep their access at the next sign-in.
func TestRenamedClusterKeepsItsGroupMappings(t *testing.T) {
	e, idp := oidcEnv(t, nil)
	signedIn(t, e, oidcSignIn(t, e, idp, claimsOf("sub-carol", "carol", "kb-ops")), "carol")
	if role := clusterRoleOf(t, e, "carol", e.cluster); role != store.ClusterRoleOperator {
		t.Fatalf("role before the rename = %q", role)
	}
	// Pending for the new name, with the group of a mapping of the renamed
	// cluster: not a conflict, and it stays pending.
	if _, err := e.store.CreateGroupMapping(store.GroupMapping{Group: "KB-OPS", Role: store.ClusterRoleViewer, Cluster: "renamed"}); err != nil {
		t.Fatal(err)
	}

	expect(t, e.do(http.MethodPatch, fmt.Sprintf("/api/clusters/%d", e.cluster), "admin",
		map[string]any{"name": "renamed"}), http.StatusOK, "")
	if got, want := auditDetail(t, e, "PATCH /api/clusters/{id}"), `{"name":"renamed"}`; got != want {
		t.Fatalf("audit detail = %s, want %s", got, want)
	}
	list := decode[[]mappingView](t, e.do(http.MethodGet, "/api/settings/auth/mappings", "admin", nil))
	bound := 0
	for _, m := range list {
		switch {
		case m.Role == store.RoleAdmin:
		case m.Pending:
			if m.Group != "KB-OPS" || m.ClusterID != nil || !m.ClusterExists {
				t.Fatalf("pending mapping = %+v", m)
			}
		default:
			if m.Cluster != "renamed" || m.ClusterID == nil || *m.ClusterID != e.cluster || !m.ClusterExists {
				t.Fatalf("mapping lost its cluster: %+v", m)
			}
			bound++
		}
	}
	if bound != 2 {
		t.Fatalf("mappings = %+v", list)
	}

	signedIn(t, e, oidcSignIn(t, e, idp, claimsOf("sub-carol", "carol", "kb-ops")), "carol")
	if role := clusterRoleOf(t, e, "carol", e.cluster); role != store.ClusterRoleOperator {
		t.Fatalf("role after the rename = %q, want operator", role)
	}
}

// Deleting a cluster deletes its mappings: a cluster added later under the
// same name is not granted to the old cluster's groups.
func TestDeletedClusterTakesItsGroupMappings(t *testing.T) {
	e, idp := oidcEnv(t, nil)
	expect(t, e.do(http.MethodDelete, fmt.Sprintf("/api/clusters/%d", e.cluster), "admin", nil), http.StatusOK, "")
	if got, want := auditDetail(t, e, "DELETE /api/clusters/{id}"), `{"groupMappingsDeleted":2}`; got != want {
		t.Fatalf("audit detail = %s, want %s", got, want)
	}
	list := decode[[]mappingView](t, e.do(http.MethodGet, "/api/settings/auth/mappings", "admin", nil))
	if len(list) != 1 || list[0].Role != store.RoleAdmin {
		t.Fatalf("mappings = %+v, want only the admin mapping", list)
	}

	again, err := e.store.AddCluster(store.Cluster{Name: "test", Source: store.SourceAddress, Address: "https://other.example"})
	if err != nil {
		t.Fatal(err)
	}
	signedIn(t, e, oidcSignIn(t, e, idp, claimsOf("sub-carol", "carol", "kb-ops")), "carol")
	if role := clusterRoleOf(t, e, "carol", again); role != "" {
		t.Fatalf("the new cluster of the old name was granted as %q", role)
	}
}

// A mapping created with a cluster name is bound to that cluster's ID; one
// with an unknown name is pending; an unknown ID is refused.
func TestCreateMappingBindsByName(t *testing.T) {
	e, _ := oidcEnv(t, nil)
	type created struct {
		ID        int64  `json:"id"`
		ClusterID *int64 `json:"clusterId"`
		Pending   bool   `json:"pending"`
	}
	got := decode[created](t, e.do(http.MethodPost, "/api/settings/auth/mappings", "admin",
		map[string]any{"group": "auditors", "role": "viewer", "cluster": "test"}))
	if got.ClusterID == nil || *got.ClusterID != e.cluster || got.Pending {
		t.Fatalf("by name = %+v", got)
	}
	if want := fmt.Sprintf(`{"cluster":"test","clusterId":%d,"role":"viewer","source":""}`, e.cluster); auditDetail(t, e, "POST /api/settings/auth/mappings") != want {
		t.Fatalf("audit = %s, want %s", auditDetail(t, e, "POST /api/settings/auth/mappings"), want)
	}
	got = decode[created](t, e.do(http.MethodPost, "/api/settings/auth/mappings", "admin",
		map[string]any{"group": "auditors", "role": "viewer", "cluster": "not-yet"}))
	if got.ClusterID != nil || !got.Pending {
		t.Fatalf("by an unknown name = %+v", got)
	}
	rec := e.do(http.MethodPost, "/api/settings/auth/mappings", "admin",
		map[string]any{"group": "auditors", "role": "operator", "clusterId": e.cluster + 100})
	expect(t, rec, http.StatusBadRequest, plugin.CodeBadRequest)
	if !strings.Contains(rec.Body.String(), `"reason":"mappings.no_such_cluster"`) {
		t.Fatalf("unknown cluster ID = %s", rec.Body)
	}
}

// A mapping to a name without a cluster is pending: it does not admit the
// user with KUBEBENCH_AUTH_REQUIRE_GROUP, not even once a cluster of that
// name is added, until an admin binds it to that cluster.
func TestPendingMappingsGrantNothingUntilBound(t *testing.T) {
	e, idp := oidcEnv(t, map[string]string{"KUBEBENCH_AUTH_REQUIRE_GROUP": "true"})
	m, err := e.store.CreateGroupMapping(store.GroupMapping{Group: "future", Role: store.ClusterRoleViewer, Cluster: "not-yet"})
	if err != nil {
		t.Fatal(err)
	}
	refusedWith(t, oidcSignIn(t, e, idp, claimsOf("sub-fred", "fred", "future")), identity.ClassNoMatchingGroup)

	preview := func() previewView {
		t.Helper()
		return decode[previewView](t, e.do(http.MethodPost, "/api/settings/auth/preview", "admin",
			map[string]any{"source": "oidc", "username": "fred", "groups": []string{"future"}}))
	}
	if p := preview(); p.Allowed || p.Reason != identity.ClassNoMatchingGroup || len(p.Clusters) != 1 ||
		p.Clusters[0].Exists || !p.Clusters[0].Pending || p.Clusters[0].Cluster != "not-yet" {
		t.Fatalf("preview = %+v", p)
	}

	later, err := e.store.AddCluster(store.Cluster{Name: "not-yet", Source: store.SourceAddress, Address: "https://later.example"})
	if err != nil {
		t.Fatal(err)
	}
	refusedWith(t, oidcSignIn(t, e, idp, claimsOf("sub-fred", "fred", "future")), identity.ClassNoMatchingGroup)
	list := decode[[]mappingView](t, e.do(http.MethodGet, "/api/settings/auth/mappings", "admin", nil))
	for _, v := range list {
		if v.ID == m.ID && (!v.Pending || !v.ClusterExists) {
			t.Fatalf("pending mapping = %+v, want pending with a cluster to bind", v)
		}
	}

	expect(t, e.do(http.MethodPut, fmt.Sprintf("/api/settings/auth/mappings/%d", m.ID), "admin",
		map[string]any{"group": "future", "role": "viewer", "clusterId": later}), http.StatusOK, "")
	if p := preview(); !p.Allowed || len(p.Clusters) != 1 || !p.Clusters[0].Exists || p.Clusters[0].ClusterID == nil || *p.Clusters[0].ClusterID != later {
		t.Fatalf("preview after binding = %+v", p)
	}
	signedIn(t, e, oidcSignIn(t, e, idp, claimsOf("sub-fred", "fred", "future")), "fred")
	if role := clusterRoleOf(t, e, "fred", later); role != store.ClusterRoleViewer {
		t.Fatalf("role after binding = %q", role)
	}
}
