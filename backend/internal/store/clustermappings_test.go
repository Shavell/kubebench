package store

import (
	"errors"
	"slices"
	"testing"
)

func mustMapping(t *testing.T, s *Store, group, source, role, cluster string) GroupMapping {
	t.Helper()
	m, err := s.CreateGroupMapping(GroupMapping{Group: group, Source: source, Role: role, Cluster: cluster})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// mappingClusters lists the mappings as "group/source→cluster", with
// " (pending)" for a mapping that is not bound to a cluster.
func mappingClusters(t *testing.T, s *Store) []string {
	t.Helper()
	mappings, err := s.ListGroupMappings()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range mappings {
		line := m.Group + "/" + m.Source + "→" + m.Cluster
		if m.Pending() {
			line += " (pending)"
		}
		out = append(out, line)
	}
	slices.Sort(out)
	return out
}

// A mapping created with the name of a cluster in the inventory is bound
// to that cluster's ID; one naming no cluster is pending.
func TestMappingsBindToTheClusterOfTheirName(t *testing.T) {
	s, _ := openTemp(t)
	prod := mustCluster(t, s, "prod")
	bound := mustMapping(t, s, "ops", "", ClusterRoleOperator, "prod")
	if bound.ClusterID != prod || bound.Pending() || bound.Cluster != "prod" {
		t.Fatalf("mapping to prod = %+v, want it bound to cluster %d", bound, prod)
	}
	pending := mustMapping(t, s, "auditors", "", ClusterRoleViewer, "later")
	if pending.ClusterID != 0 || !pending.Pending() || pending.Cluster != "later" {
		t.Fatalf("mapping to an unknown name = %+v, want it pending", pending)
	}
	admin := mustMapping(t, s, "admins", "", RoleAdmin, "")
	if admin.ClusterID != 0 || admin.Pending() {
		t.Fatalf("admin mapping = %+v", admin)
	}
	// By ID, the name given is ignored.
	byID, err := s.CreateGroupMapping(GroupMapping{Group: "devs", Role: ClusterRoleViewer, ClusterID: prod, Cluster: "ignored"})
	if err != nil || byID.ClusterID != prod || byID.Cluster != "prod" {
		t.Fatalf("mapping by ID = %+v (err %v)", byID, err)
	}
	if _, err := s.CreateGroupMapping(GroupMapping{Group: "devs", Role: ClusterRoleViewer, ClusterID: prod + 100}); !errors.Is(err, ErrNoSuchCluster) {
		t.Fatalf("mapping to a missing cluster ID: %v", err)
	}
	// The same group and source twice on one cluster conflicts, whether
	// the cluster is named or given by ID.
	if _, err := s.CreateGroupMapping(GroupMapping{Group: "OPS", Role: ClusterRoleViewer, ClusterID: prod}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate by ID: %v", err)
	}
	if _, err := s.CreateGroupMapping(GroupMapping{Group: "Auditors", Role: ClusterRoleOperator, Cluster: "later"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate pending mapping: %v", err)
	}
}

// Group mappings hold their cluster's ID: a renamed cluster keeps its
// mappings without moving anything, and mappings pending for the new name
// stay pending.
func TestRenamedClusterKeepsItsMappings(t *testing.T) {
	s, _ := openTemp(t)
	prod := mustCluster(t, s, "prod")
	mustCluster(t, s, "dev")
	mustMapping(t, s, "ops", "", ClusterRoleOperator, "prod")
	mustMapping(t, s, "devs", UserSourceOIDC, ClusterRoleViewer, "prod")
	mustMapping(t, s, "devs", "", ClusterRoleViewer, "dev")
	mustMapping(t, s, "admins", "", RoleAdmin, "")
	// Pending for the new name, with the group and source of a mapping of
	// the renamed cluster: no conflict, the two are different mappings.
	mustMapping(t, s, "OPS", "", ClusterRoleViewer, "production")

	name := "production"
	if err := s.UpdateCluster(prod, ClusterUpdate{Name: &name}); err != nil {
		t.Fatal(err)
	}
	want := []string{"OPS/→production (pending)", "admins/→", "devs/oidc→production", "devs/→dev", "ops/→production"}
	if got := mappingClusters(t, s); !slices.Equal(got, want) {
		t.Fatalf("mappings = %v, want %v", got, want)
	}
	for _, m := range mustList(t, s) {
		if m.Group != "OPS" && m.Cluster == "production" && m.ClusterID != prod {
			t.Fatalf("mapping %+v lost its cluster", m)
		}
	}
}

func mustList(t *testing.T, s *Store) []GroupMapping {
	t.Helper()
	list, err := s.ListGroupMappings()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// Deleting a cluster deletes its mappings; a cluster added later under the
// same name inherits nothing, and pending mappings of that name stay
// pending.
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
	want := []string{"admins/→", "devs/→dev (pending)"}
	if got := mappingClusters(t, s); !slices.Equal(got, want) {
		t.Fatalf("mappings = %v, want %v", got, want)
	}
	if _, err := s.DeleteClusterAndMappings(prod); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting a missing cluster: %v", err)
	}

	again := mustCluster(t, s, "prod")
	mustCluster(t, s, "dev")
	for _, m := range mustList(t, s) {
		if m.ClusterID != 0 {
			t.Fatalf("mapping %+v was bound to a cluster added later (prod is now %d)", m, again)
		}
	}
}

// A pending mapping is bound by an explicit update that names the
// cluster; until then a cluster added under its name gets nothing.
func TestPendingMappingIsBoundExplicitly(t *testing.T) {
	s, _ := openTemp(t)
	m := mustMapping(t, s, "auditors", "", ClusterRoleViewer, "later")
	later := mustCluster(t, s, "later")
	if got, _ := s.GetGroupMapping(m.ID); !got.Pending() {
		t.Fatalf("mapping %+v was bound by adding the cluster", got)
	}
	m.ClusterID = later
	bound, err := s.UpdateGroupMapping(m)
	if err != nil || bound.ClusterID != later || bound.Pending() {
		t.Fatalf("bound = %+v (err %v)", bound, err)
	}
	if got, _ := s.GetGroupMapping(m.ID); got.ClusterID != later || got.Cluster != "later" {
		t.Fatalf("stored = %+v", got)
	}
}

// Seeding binds a configured mapping to the cluster of its name when the
// inventory has one at that moment; the others stay pending.
func TestSeedBindsExistingClusters(t *testing.T) {
	s, _ := openTemp(t)
	prod := mustCluster(t, s, "prod")
	seeds := []GroupMapping{
		{Group: "ops", Role: ClusterRoleOperator, Cluster: "prod"},
		{Group: "ops", Role: ClusterRoleViewer, Cluster: "later"},
	}
	if ok, err := s.SeedGroupMappings(seeds); !ok || err != nil {
		t.Fatalf("seed: %v %v", ok, err)
	}
	for _, m := range mustList(t, s) {
		switch m.Cluster {
		case "prod":
			if m.ClusterID != prod {
				t.Errorf("seeded mapping %+v not bound to prod", m)
			}
		case "later":
			if !m.Pending() {
				t.Errorf("seeded mapping %+v not pending", m)
			}
		}
	}
}
