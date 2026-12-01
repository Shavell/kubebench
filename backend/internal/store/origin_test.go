package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

func TestDefaultOrigin(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"a kubeconfig", SourceKubeconfig, OriginUnknown},
		{"the in-cluster account", SourceInCluster, OriginInCluster},
		{"an address", SourceAddress, OriginAddress},
		{"no source", "", OriginUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := defaultOrigin(tc.source); got != tc.want {
				t.Fatalf("defaultOrigin(%q) = %q, want %q", tc.source, got, tc.want)
			}
		})
	}
}

func TestServerOwned(t *testing.T) {
	for _, tc := range []struct {
		name, source, origin string
		want                 bool
	}{
		{"a kubeconfig read from a path", SourceKubeconfig, OriginPath, true},
		{"a kubeconfig seeded from KUBECONFIG", SourceKubeconfig, OriginEnvironment, true},
		{"a pasted kubeconfig", SourceKubeconfig, OriginPasted, false},
		{"a kubeconfig of unknown origin", SourceKubeconfig, OriginUnknown, false},
		{"the in-cluster account", SourceInCluster, OriginInCluster, false},
		{"an address", SourceAddress, OriginAddress, false},
		{"an address marked as read from a path", SourceAddress, OriginPath, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (Cluster{Source: tc.source, Origin: tc.origin}).ServerOwned(); got != tc.want {
				t.Fatalf("ServerOwned() = %v, want %v", got, tc.want)
			}
		})
	}
}

// migrated is a database file with every migration applied, made once
// per run: migrating costs about 10 ms, and 130 ms under the race
// detector, per database.
var migrated = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "kubebench-store-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "kubebench.db")
	s, err := Open(path)
	if err != nil {
		return nil, err
	}
	if err := s.Close(); err != nil { // checkpoints the WAL into the file
		return nil, err
	}
	return os.ReadFile(path)
})

// migratedStore is a store of its own on a copy of migrated.
func migratedStore(t *testing.T) *Store {
	t.Helper()
	content, err := migrated()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "kubebench.db")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// addAndRead adds c and reads it back by ID, with the ID it got.
func addAndRead(t *testing.T, s *Store, c Cluster) (*Cluster, Cluster) {
	t.Helper()
	id, err := s.AddCluster(c)
	if err != nil {
		t.Fatal(err)
	}
	c.ID = id
	got, err := s.GetCluster(id)
	if err != nil {
		t.Fatal(err)
	}
	return got, c
}

func TestClusterOriginRoundTrip(t *testing.T) {
	for _, c := range []Cluster{
		{Name: "pasted", Source: SourceKubeconfig, Kubeconfig: "k", Origin: OriginPasted},
		{Name: "path", Source: SourceKubeconfig, Kubeconfig: "k", Origin: OriginPath},
		{Name: "environment", Source: SourceKubeconfig, Kubeconfig: "k", Origin: OriginEnvironment},
		{Name: "unknown", Source: SourceKubeconfig, Kubeconfig: "k", Origin: OriginUnknown},
		{Name: "incluster", Source: SourceInCluster, Origin: OriginInCluster},
		{Name: "address", Source: SourceAddress, Address: "https://lab:6443", Origin: OriginAddress},
	} {
		t.Run("a cluster of origin "+c.Origin, func(t *testing.T) {
			s := migratedStore(t)
			got, want := addAndRead(t, s, c)
			if *got != want {
				t.Fatalf("read back %+v, want %+v", *got, want)
			}
		})
	}
	t.Run("a kubeconfig added without an origin", func(t *testing.T) {
		s := migratedStore(t)
		got, want := addAndRead(t, s, Cluster{Name: "legacy", Source: SourceKubeconfig, Kubeconfig: "k"})
		want.Origin = OriginUnknown
		if *got != want {
			t.Fatalf("read back %+v, want %+v", *got, want)
		}
	})
	t.Run("read back by name", func(t *testing.T) {
		s := migratedStore(t)
		_, want := addAndRead(t, s, Cluster{Name: "path", Source: SourceKubeconfig, Kubeconfig: "k", Origin: OriginPath})
		got, err := s.ClusterByName("path")
		if err != nil || *got != want {
			t.Fatalf("ClusterByName = %+v, %v; want %+v", got, err, want)
		}
	})
	t.Run("read back in the cluster list", func(t *testing.T) {
		s := migratedStore(t)
		_, want := addAndRead(t, s, Cluster{Name: "path", Source: SourceKubeconfig, Kubeconfig: "k", Origin: OriginPath})
		got, err := s.ListClusters(&User{Role: RoleAdmin})
		if err != nil || len(got) != 1 || got[0] != (UserCluster{Cluster: want, Role: RoleAdmin}) {
			t.Fatalf("ListClusters = %+v, %v; want %+v", got, err, want)
		}
	})
	t.Run("an update keeps the origin", func(t *testing.T) {
		s := migratedStore(t)
		_, want := addAndRead(t, s, Cluster{Name: "path", Source: SourceKubeconfig, Kubeconfig: "k", Origin: OriginPath})
		name := "renamed"
		if err := s.UpdateCluster(want.ID, ClusterUpdate{Name: &name}); err != nil {
			t.Fatal(err)
		}
		want.Name = name
		if got, err := s.GetCluster(want.ID); err != nil || *got != want {
			t.Fatalf("read back %+v, %v; want %+v", got, err, want)
		}
	})
	t.Run("an origin outside the list", func(t *testing.T) {
		s := migratedStore(t)
		_, err := s.AddCluster(Cluster{Name: "browser", Source: SourceKubeconfig, Kubeconfig: "k", Origin: "browser"})
		var se *sqlite.Error
		if !errors.As(err, &se) || se.Code() != sqlite3.SQLITE_CONSTRAINT_CHECK {
			t.Fatalf("error = %v, want a CHECK constraint failure", err)
		}
	})
}

// Each case stores one cluster and adopts the content "seed": the number
// adopted, and the cluster's origin afterwards.
func TestAdoptEnvironmentKubeconfig(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cluster Cluster
		adopted int64
		origin  string
	}{
		{"a kubeconfig of unknown origin holding the content",
			Cluster{Name: "legacy", Source: SourceKubeconfig, Kubeconfig: "seed"}, 1, OriginEnvironment},
		{"a kubeconfig of unknown origin holding other content",
			Cluster{Name: "other", Source: SourceKubeconfig, Kubeconfig: "seed\n"}, 0, OriginUnknown},
		{"a pasted kubeconfig holding the content",
			Cluster{Name: "pasted", Source: SourceKubeconfig, Kubeconfig: "seed", Origin: OriginPasted}, 0, OriginPasted},
		{"a kubeconfig read from a path holding the content",
			Cluster{Name: "path", Source: SourceKubeconfig, Kubeconfig: "seed", Origin: OriginPath}, 0, OriginPath},
		{"an address of unknown origin holding the content",
			Cluster{Name: "address", Source: SourceAddress, Kubeconfig: "seed", Origin: OriginUnknown}, 0, OriginUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := migratedStore(t)
			_, want := addAndRead(t, s, tc.cluster)

			n, err := s.AdoptEnvironmentKubeconfig("seed")

			if err != nil || n != tc.adopted {
				t.Fatalf("adopted %d, %v; want %d", n, err, tc.adopted)
			}
			want.Origin = tc.origin
			if got, err := s.GetCluster(want.ID); err != nil || *got != want {
				t.Fatalf("read back %+v, %v; want %+v", got, err, want)
			}
		})
	}
	t.Run("a second adoption", func(t *testing.T) {
		s := migratedStore(t)
		addAndRead(t, s, Cluster{Name: "legacy", Source: SourceKubeconfig, Kubeconfig: "seed"})
		if _, err := s.AdoptEnvironmentKubeconfig("seed"); err != nil {
			t.Fatal(err)
		}

		n, err := s.AdoptEnvironmentKubeconfig("seed")

		if err != nil || n != 0 {
			t.Fatalf("adopted %d, %v; want 0", n, err)
		}
	})
	t.Run("a closed database", func(t *testing.T) {
		s := migratedStore(t)
		s.Close()

		n, err := s.AdoptEnvironmentKubeconfig("seed")

		if err == nil || err.Error() != "sql: database is closed" || n != 0 {
			t.Fatalf("adopted %d, %v", n, err)
		}
	})
}

// atV8 is a database file at schema v8 (v0.8), made once per run.
var atV8 = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "kubebench-store-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "v8.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	for _, step := range migrations[:8] {
		if err := step(tx); err != nil {
			tx.Rollback()
			return nil, err
		}
	}
	if _, err := tx.Exec(`PRAGMA user_version = 8`); err != nil {
		tx.Rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if err := db.Close(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
})

// v8Database is a copy of atV8 holding row, migrated by Open.
func v8Database(t *testing.T, row string) *Store {
	t.Helper()
	content, err := atV8()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "v8.db")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(row); err != nil {
		t.Fatal(err)
	}
	old.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// The v9 migration records the origin: in-cluster and address entries
// say what they are, kubeconfigs (whose origin v0.8 did not record)
// become unknown.
func TestMigrateV9(t *testing.T) {
	for _, tc := range []struct {
		name, row string
		want      Cluster
	}{
		{"a kubeconfig", `INSERT INTO clusters (id, name, source, kubeconfig) VALUES (1, 'prod', 'kubeconfig', 'k')`,
			Cluster{ID: 1, Name: "prod", Source: SourceKubeconfig, Kubeconfig: "k", Origin: OriginUnknown}},
		{"the in-cluster account", `INSERT INTO clusters (id, name, source) VALUES (1, 'in-cluster', 'incluster')`,
			Cluster{ID: 1, Name: "in-cluster", Source: SourceInCluster, Origin: OriginInCluster}},
		{"an address", `INSERT INTO clusters (id, name, source, address) VALUES (1, 'lab', 'address', 'https://lab:6443')`,
			Cluster{ID: 1, Name: "lab", Source: SourceAddress, Address: "https://lab:6443", Origin: OriginAddress}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := v8Database(t, tc.row)
			if v := schemaVersion(t, s); v != len(migrations) {
				t.Fatalf("user_version = %d, want %d", v, len(migrations))
			}
			if got, err := s.GetCluster(1); err != nil || *got != tc.want {
				t.Fatalf("read back %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}
