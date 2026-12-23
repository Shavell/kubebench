package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// databaseAt creates a database at schema version (the released steps up
// to it, as that release left it) and returns it open, without the store.
func databaseAt(t *testing.T, version int) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubebench.db")
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_time_format=sqlite")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	for v := range version {
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if err := migrations[v](tx); err != nil {
			t.Fatalf("step %d: %v", v+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, v+1)); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	return db, path
}

// Upgrading a v10 database binds its group mappings to the clusters their
// names resolve to; names without a cluster stay pending. Mapping IDs,
// the next ID, the audit log and the backup of the old schema are kept.
func TestUpgradeFromV10BindsMappings(t *testing.T) {
	db, path := databaseAt(t, 10)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	exec(`INSERT INTO clusters (id, name, source) VALUES (3, 'prod', 'kubeconfig'), (5, 'dev', 'kubeconfig')`)
	exec(`INSERT INTO auth_group_mappings (id, group_name, source, role, cluster, created_at, updated_at) VALUES
	      (1, 'kb-admins', '', 'admin', '', '2026-01-01 00:00:00+00:00', '2026-01-01 00:00:00+00:00'),
	      (2, 'ops', 'oidc', 'operator', 'prod', '2026-01-01 00:00:00+00:00', '2026-01-02 00:00:00+00:00'),
	      (4, 'devs', '', 'viewer', 'dev', '2026-01-01 00:00:00+00:00', '2026-01-01 00:00:00+00:00'),
	      (7, 'auditors', '', 'viewer', 'later', '2026-01-01 00:00:00+00:00', '2026-01-01 00:00:00+00:00')`)
	// A mapping deleted before the upgrade: its ID is not reused.
	exec(`INSERT INTO auth_group_mappings (id, group_name, source, role, cluster, created_at, updated_at) VALUES
	      (9, 'gone', '', 'admin', '', '2026-01-01 00:00:00+00:00', '2026-01-01 00:00:00+00:00')`)
	exec(`DELETE FROM auth_group_mappings WHERE id = 9`)
	exec(`INSERT INTO audit_log (ts, username, cluster, action, target, status) VALUES
	      ('2026-01-01 00:00:00+00:00', 'admin', 'prod', 'POST /api/clusters', 'cluster/prod', 200)`)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := schemaVersion(t, s); v != len(migrations) {
		t.Fatalf("user_version = %d", v)
	}
	if _, err := os.Stat(backupPath(path, 10, len(migrations))); err != nil {
		t.Fatalf("no backup of the v10 database: %v", err)
	}

	got := map[int64]GroupMapping{}
	for _, m := range mustList(t, s) {
		got[m.ID] = m
	}
	want := map[int64]GroupMapping{
		1: {ID: 1, Group: "kb-admins", Role: RoleAdmin},
		2: {ID: 2, Group: "ops", Source: UserSourceOIDC, Role: ClusterRoleOperator, ClusterID: 3, Cluster: "prod"},
		4: {ID: 4, Group: "devs", Role: ClusterRoleViewer, ClusterID: 5, Cluster: "dev"},
		7: {ID: 7, Group: "auditors", Role: ClusterRoleViewer, Cluster: "later"},
	}
	if len(got) != len(want) {
		t.Fatalf("mappings = %+v", got)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("mapping %d = %+v, want %+v", id, got[id], w)
		}
	}
	if !got[7].Pending() {
		t.Error("the mapping to an unknown name is not pending")
	}

	// The bound mappings now follow the cluster's ID.
	name := "production"
	if err := s.UpdateCluster(3, ClusterUpdate{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if m, _ := s.GetGroupMapping(2); m.ClusterID != 3 || m.Cluster != "production" {
		t.Fatalf("mapping after the rename = %+v", m)
	}
	next := mustMapping(t, s, "new", "", ClusterRoleViewer, "dev")
	if next.ID <= 9 {
		t.Fatalf("new mapping got ID %d, which a deleted mapping had", next.ID)
	}
	rows, err := s.ListAudit(t.Context(), AuditQuery{Limit: 10})
	if err != nil || len(rows) != 1 || rows[0].Action != "POST /api/clusters" || rows[0].Cluster != "prod" {
		t.Fatalf("audit = %+v (err %v)", rows, err)
	}

	var indexes []string
	r, err := s.db.Query(`SELECT name FROM sqlite_master WHERE type = 'index' AND tbl_name IN ('auth_group_mappings', 'audit_log') AND sql IS NOT NULL ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for r.Next() {
		var n string
		if err := r.Scan(&n); err != nil {
			t.Fatal(err)
		}
		indexes = append(indexes, n)
	}
	for _, want := range []string{"idx_audit_cluster_id", "idx_audit_user_id", "idx_auth_group_mappings_bound", "idx_auth_group_mappings_cluster", "idx_auth_group_mappings_unbound"} {
		if !slices.Contains(indexes, want) {
			t.Errorf("index %s missing: %v", want, indexes)
		}
	}
}

// A fresh database and an upgraded one have the same group mappings table.
func TestMappingsSchemaMatchesAfterUpgrade(t *testing.T) {
	fresh, _ := openTemp(t)
	db, path := databaseAt(t, 10)
	db.Close()
	upgraded, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	schema := func(s *Store) string {
		t.Helper()
		var sql string
		if err := s.db.QueryRow(`SELECT sql FROM sqlite_master WHERE name = 'auth_group_mappings'`).Scan(&sql); err != nil {
			t.Fatal(err)
		}
		return sql
	}
	if a, b := schema(fresh), schema(upgraded); a != b {
		t.Fatalf("schemas differ:\n%s\n%s", a, b)
	}
}

// The audit log's user and cluster filters walk an index newest first
// instead of scanning the table.
func TestAuditFiltersUseIndexes(t *testing.T) {
	s, _ := openTemp(t)
	plan := func(where string) string {
		t.Helper()
		rows, err := s.db.Query(`EXPLAIN QUERY PLAN SELECT id FROM audit_log WHERE `+where+` ORDER BY id DESC LIMIT 10`, "x")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, detail)
		}
		return strings.Join(lines, "; ")
	}
	for where, index := range map[string]string{
		"username = ?": "idx_audit_user_id",
		"cluster = ?":  "idx_audit_cluster_id",
	} {
		p := plan(where)
		if !strings.Contains(p, index) || strings.Contains(p, "TEMP B-TREE") {
			t.Errorf("%s: plan %q, want %s without a sort", where, p, index)
		}
	}
}
