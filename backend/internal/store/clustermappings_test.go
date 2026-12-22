package store

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"kubebench/internal/reason"
)

func mustMapping(t *testing.T, s *Store, group, source, role, cluster string) {
	t.Helper()
	if _, err := s.CreateGroupMapping(GroupMapping{Group: group, Source: source, Role: role, Cluster: cluster}); err != nil {
		t.Fatal(err)
	}
}

// mappingClusters lists the mappings as "group/source→cluster".
func mappingClusters(t *testing.T, s *Store) []string {
	t.Helper()
	mappings, err := s.ListGroupMappings()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range mappings {
		out = append(out, m.Group+"/"+m.Source+"→"+m.Cluster)
	}
	slices.Sort(out)
	return out
}

// Group mappings name their cluster: renaming the cluster takes its
// mappings along, so the groups keep their access.
func TestRenamingAClusterMovesItsMappings(t *testing.T) {
	s, _ := openTemp(t)
	prod := mustCluster(t, s, "prod")
	mustCluster(t, s, "dev")
	mustMapping(t, s, "ops", "", ClusterRoleOperator, "prod")
	mustMapping(t, s, "devs", UserSourceOIDC, ClusterRoleViewer, "prod")
	mustMapping(t, s, "devs", "", ClusterRoleViewer, "dev")
	mustMapping(t, s, "admins", "", RoleAdmin, "")
	// A mapping defined ahead for a cluster that does not exist yet.
	mustMapping(t, s, "auditors", "", ClusterRoleViewer, "production")

	name := "production"
	moved, err := s.UpdateClusterAndMappings(prod, ClusterUpdate{Name: &name})
	if err != nil {
		t.Fatal(err)
	}
	if moved != 2 {
		t.Fatalf("moved %d mappings, want 2", moved)
	}
	want := []string{"admins/→", "auditors/→production", "devs/oidc→production", "devs/→dev", "ops/→production"}
	if got := mappingClusters(t, s); !slices.Equal(got, want) {
		t.Fatalf("mappings = %v, want %v", got, want)
	}
	// Changes other than the name move nothing.
	readOnly := true
	if moved, err := s.UpdateClusterAndMappings(prod, ClusterUpdate{ReadOnly: &readOnly}); err != nil || moved != 0 {
		t.Fatalf("moved %d (err %v)", moved, err)
	}
}

// A rename whose mappings would collide with ones already defined for the
// new name is refused as a whole, naming the groups.
func TestRenamingOntoMappingsOfTheNewNameConflicts(t *testing.T) {
	s, _ := openTemp(t)
	prod := mustCluster(t, s, "prod")
	mustMapping(t, s, "ops", "", ClusterRoleOperator, "prod")
	mustMapping(t, s, "Devs", UserSourceLDAP, ClusterRoleViewer, "prod")
	mustMapping(t, s, "OPS", "", ClusterRoleViewer, "production")
	mustMapping(t, s, "devs", UserSourceLDAP, ClusterRoleOperator, "production")
	mustMapping(t, s, "devs", UserSourceOIDC, ClusterRoleOperator, "production") // another source: no clash
	before := mappingClusters(t, s)

	name := "production"
	_, err := s.UpdateClusterAndMappings(prod, ClusterUpdate{Name: &name})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("rename = %v, want a conflict", err)
	}
	code, params, ok := reason.Of(err)
	if !ok || code != reasonRenameMappingConflict || !strings.Contains(err.Error(), "Devs, ops") {
		t.Fatalf("conflict = %v (code %v, params %v)", err, code, params)
	}
	if got := mappingClusters(t, s); !slices.Equal(got, before) {
		t.Fatalf("mappings changed: %v", got)
	}
	if c, err := s.GetCluster(prod); err != nil || c.Name != "prod" {
		t.Fatalf("cluster = %+v (err %v), want it still named prod", c, err)
	}
}

// Deleting a cluster deletes its mappings, so a new cluster added later
// under the same name is not granted to the old cluster's groups.
func TestDeletingAClusterDeletesItsMappings(t *testing.T) {
	s, _ := openTemp(t)
	prod := mustCluster(t, s, "prod")
	mustMapping(t, s, "ops", "", ClusterRoleOperator, "prod")
	mustMapping(t, s, "devs", "", ClusterRoleViewer, "prod")
	mustMapping(t, s, "devs", "", ClusterRoleViewer, "dev")
	mustMapping(t, s, "admins", "", RoleAdmin, "")

	deleted, err := s.DeleteClusterAndMappings(prod)
	if err != nil || deleted != 2 {
		t.Fatalf("deleted %d mappings (err %v), want 2", deleted, err)
	}
	want := []string{"admins/→", "devs/→dev"}
	if got := mappingClusters(t, s); !slices.Equal(got, want) {
		t.Fatalf("mappings = %v, want %v", got, want)
	}
	if _, err := s.DeleteClusterAndMappings(prod); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting a missing cluster: %v", err)
	}
}
