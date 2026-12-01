package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// TestUpgradeFromV8RecordsOrigin migrates a v0.8 database (schema v8):
// in-cluster and address entries get their origin, kubeconfigs (whose
// origin v0.8 did not record) become unknown.
func TestUpgradeFromV8RecordsOrigin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v8.db")
	old, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := old.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range migrations[:8] {
		if err := step(tx); err != nil {
			t.Fatal(err)
		}
	}
	for _, stmt := range []string{
		`PRAGMA user_version = 8`,
		`INSERT INTO clusters (id, name, source, kubeconfig) VALUES (1, 'prod', 'kubeconfig', 'k')`,
		`INSERT INTO clusters (id, name, source) VALUES (2, 'in-cluster', 'incluster')`,
		`INSERT INTO clusters (id, name, source, address) VALUES (3, 'lab', 'address', 'https://lab:6443')`,
	} {
		if _, err := tx.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	old.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := schemaVersion(t, s); v != len(migrations) || v < 9 {
		t.Fatalf("user_version = %d, want %d", v, len(migrations))
	}
	for id, want := range map[int64]string{1: OriginUnknown, 2: OriginInCluster, 3: OriginAddress} {
		c, err := s.GetCluster(id)
		if err != nil || c.Origin != want {
			t.Fatalf("cluster %d origin = %+v (err %v), want %q", id, c, err, want)
		}
		if c.ServerOwned() {
			t.Fatalf("cluster %d is server-owned after the upgrade", id)
		}
	}
	if _, err := s.db.Exec(`UPDATE clusters SET origin = 'browser' WHERE id = 1`); err == nil {
		t.Fatal("an invalid origin was stored")
	}
}

func TestClusterOrigin(t *testing.T) {
	s, _ := openTemp(t)
	add := func(c Cluster) *Cluster {
		t.Helper()
		id, err := s.AddCluster(c)
		if err != nil {
			t.Fatal(err)
		}
		stored, err := s.GetCluster(id)
		if err != nil {
			t.Fatal(err)
		}
		return stored
	}
	for _, tc := range []struct {
		cluster Cluster
		origin  string
		owned   bool
	}{
		{Cluster{Name: "a", Source: SourceKubeconfig, Kubeconfig: "k", Origin: OriginPasted}, OriginPasted, false},
		{Cluster{Name: "b", Source: SourceKubeconfig, Kubeconfig: "k", Origin: OriginPath}, OriginPath, true},
		{Cluster{Name: "c", Source: SourceKubeconfig, Kubeconfig: "k", Origin: OriginEnvironment}, OriginEnvironment, true},
		{Cluster{Name: "d", Source: SourceKubeconfig, Kubeconfig: "k"}, OriginUnknown, false},
		{Cluster{Name: "e", Source: SourceInCluster}, OriginInCluster, false},
		{Cluster{Name: "f", Source: SourceAddress, Address: "https://f:6443"}, OriginAddress, false},
	} {
		c := add(tc.cluster)
		if c.Origin != tc.origin || c.ServerOwned() != tc.owned {
			t.Fatalf("%s: origin %q owned %v, want %q %v", c.Name, c.Origin, c.ServerOwned(), tc.origin, tc.owned)
		}
	}
}

// Rows of unknown origin whose content is the server's KUBECONFIG are
// adopted as seeded from it; nothing else changes.
func TestAdoptEnvironmentKubeconfig(t *testing.T) {
	s, _ := openTemp(t)
	ids := map[string]int64{}
	for _, c := range []Cluster{
		{Name: "legacy", Source: SourceKubeconfig, Kubeconfig: "seed"},
		{Name: "other", Source: SourceKubeconfig, Kubeconfig: "other"},
		{Name: "pasted", Source: SourceKubeconfig, Kubeconfig: "seed", Origin: OriginPasted},
	} {
		id, err := s.AddCluster(c)
		if err != nil {
			t.Fatal(err)
		}
		ids[c.Name] = id
	}
	n, err := s.AdoptEnvironmentKubeconfig("seed")
	if err != nil || n != 1 {
		t.Fatalf("adopted %d (err %v), want 1", n, err)
	}
	for name, want := range map[string]string{"legacy": OriginEnvironment, "other": OriginUnknown, "pasted": OriginPasted} {
		if c, _ := s.GetCluster(ids[name]); c.Origin != want {
			t.Fatalf("%s origin = %q, want %q", name, c.Origin, want)
		}
	}
	if n, err := s.AdoptEnvironmentKubeconfig("seed"); err != nil || n != 0 {
		t.Fatalf("second adoption = %d (err %v)", n, err)
	}
}
