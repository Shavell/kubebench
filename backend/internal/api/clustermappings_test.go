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

// Group mappings follow a renamed cluster: its groups keep their access at
// the next sign-in, and the audit row says how many mappings moved.
func TestRenamedClusterKeepsItsGroupMappings(t *testing.T) {
	e, idp := oidcEnv(t, nil)
	signedIn(t, e, oidcSignIn(t, e, idp, claimsOf("sub-carol", "carol", "kb-ops")), "carol")
	if role := clusterRoleOf(t, e, "carol", e.cluster); role != store.ClusterRoleOperator {
		t.Fatalf("role before the rename = %q", role)
	}

	expect(t, e.do(http.MethodPatch, fmt.Sprintf("/api/clusters/%d", e.cluster), "admin",
		map[string]any{"name": "renamed"}), http.StatusOK, "")
	if got, want := auditDetail(t, e, "PATCH /api/clusters/{id}"), `{"groupMappingsMoved":2,"name":"renamed"}`; got != want {
		t.Fatalf("audit detail = %s, want %s", got, want)
	}
	list := decode[[]mappingView](t, e.do(http.MethodGet, "/api/settings/auth/mappings", "admin", nil))
	for _, m := range list {
		if m.Role != store.RoleAdmin && (m.Cluster != "renamed" || !m.ClusterExists) {
			t.Fatalf("mapping not moved: %+v", m)
		}
	}

	signedIn(t, e, oidcSignIn(t, e, idp, claimsOf("sub-carol", "carol", "kb-ops")), "carol")
	if role := clusterRoleOf(t, e, "carol", e.cluster); role != store.ClusterRoleOperator {
		t.Fatalf("role after the rename = %q, want operator", role)
	}
}

// A rename that would merge the cluster's mappings into ones defined for
// the new name is refused with 409.
func TestRenameOntoDefinedMappingsConflicts(t *testing.T) {
	e, _ := oidcEnv(t, nil)
	if _, err := e.store.CreateGroupMapping(store.GroupMapping{Group: "KB-OPS", Role: store.ClusterRoleViewer, Cluster: "renamed"}); err != nil {
		t.Fatal(err)
	}
	rec := e.do(http.MethodPatch, fmt.Sprintf("/api/clusters/%d", e.cluster), "admin", map[string]any{"name": "renamed"})
	expect(t, rec, http.StatusConflict, plugin.CodeConflict)
	if body := rec.Body.String(); !strings.Contains(body, `"reason":"clusters.rename_mapping_conflict"`) || !strings.Contains(body, "kb-ops") {
		t.Fatalf("conflict body = %s", body)
	}
	if c, err := e.store.GetCluster(e.cluster); err != nil || c.Name != "test" {
		t.Fatalf("cluster = %+v (err %v)", c, err)
	}
}

// Deleting a cluster deletes its mappings: a cluster added later under the
// same name is not granted to the old cluster's groups.
func TestDeletedClusterTakesItsGroupMappings(t *testing.T) {
	e, idp := oidcEnv(t, nil)
	expect(t, e.do(http.MethodDelete, "/api/clusters?name=test", "admin", nil), http.StatusOK, "")
	if got, want := auditDetail(t, e, "DELETE /api/clusters"), `{"groupMappingsDeleted":2}`; got != want {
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

// With KUBEBENCH_AUTH_REQUIRE_GROUP, a mapping to a cluster that is not in
// the inventory grants nothing, so it does not admit the user.
func TestPendingMappingsDoNotSatisfyRequireGroup(t *testing.T) {
	e, idp := oidcEnv(t, map[string]string{"KUBEBENCH_AUTH_REQUIRE_GROUP": "true"})
	if _, err := e.store.CreateGroupMapping(store.GroupMapping{Group: "future", Role: store.ClusterRoleViewer, Cluster: "not-yet"}); err != nil {
		t.Fatal(err)
	}
	refusedWith(t, oidcSignIn(t, e, idp, claimsOf("sub-fred", "fred", "future")), identity.ClassNoMatchingGroup)

	p := decode[previewView](t, e.do(http.MethodPost, "/api/settings/auth/preview", "admin",
		map[string]any{"source": "oidc", "username": "fred", "groups": []string{"future"}}))
	if p.Allowed || p.Reason != identity.ClassNoMatchingGroup || len(p.Clusters) != 1 || p.Clusters[0].Exists {
		t.Fatalf("preview = %+v", p)
	}

	// Once a cluster of that name exists, the mapping admits the user.
	if _, err := e.store.AddCluster(store.Cluster{Name: "not-yet", Source: store.SourceAddress, Address: "https://later.example"}); err != nil {
		t.Fatal(err)
	}
	signedIn(t, e, oidcSignIn(t, e, idp, claimsOf("sub-fred", "fred", "future")), "fred")
}
