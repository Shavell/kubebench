package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"
)

// Round trips of what impersonation (§7.20) stores: a cluster's settings,
// the impersonated identity of audit rows, an external user's groups and
// schema v10.

// stored is c as the store reads it back after AddCluster gave it id.
func stored(c Cluster, id int64) Cluster {
	c.ID = id
	if c.Origin == "" {
		c.Origin = defaultOrigin(c.Source)
	}
	return c
}

func TestClusterImpersonationRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cluster Cluster
	}{
		{"a cluster without settings", Cluster{Name: "plain", Source: SourceKubeconfig, Kubeconfig: "k"}},
		{"a cluster with every setting", Cluster{Name: "every", Source: SourceKubeconfig, Kubeconfig: "k", Impersonation: everySetting}},
		{"a cluster with settings turned off", Cluster{Name: "off", Source: SourceKubeconfig, Kubeconfig: "k",
			Impersonation: Impersonation{UserPrefix: "kubebench:", GroupPrefix: "oidc:"}}},
	} {
		t.Run(tc.name+", by id", func(t *testing.T) {
			s, _ := openTemp(t)
			id, err := s.AddCluster(tc.cluster)
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.GetCluster(id)
			if err != nil || *got != stored(tc.cluster, id) {
				t.Fatalf("GetCluster = %+v, %v; want %+v", got, err, stored(tc.cluster, id))
			}
		})
		t.Run(tc.name+", by name", func(t *testing.T) {
			s, _ := openTemp(t)
			id, err := s.AddCluster(tc.cluster)
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.ClusterByName(tc.cluster.Name)
			if err != nil || *got != stored(tc.cluster, id) {
				t.Fatalf("ClusterByName = %+v, %v; want %+v", got, err, stored(tc.cluster, id))
			}
		})
	}

	t.Run("a cluster with every setting, listed", func(t *testing.T) {
		s, _ := openTemp(t)
		admin := &User{ID: 1, Username: "admin", Role: RoleAdmin}
		c := Cluster{Name: "listed", Source: SourceKubeconfig, Kubeconfig: "k", Impersonation: everySetting}
		id, err := s.AddCluster(c)
		if err != nil {
			t.Fatal(err)
		}
		list, err := s.ListClusters(admin)
		if err != nil || len(list) != 1 || list[0].Cluster != stored(c, id) {
			t.Fatalf("ListClusters = %+v, %v; want %+v", list, err, stored(c, id))
		}
	})

	t.Run("a cluster whose stored settings are not JSON", func(t *testing.T) {
		s, _ := openTemp(t)
		id, err := s.AddCluster(Cluster{Name: "corrupt", Source: SourceKubeconfig, Kubeconfig: "k"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE clusters SET impersonation = 'on' WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
		_, err = s.GetCluster(id)
		if err == nil || err.Error() != `impersonation settings of cluster "corrupt": invalid character 'o' looking for beginning of value` {
			t.Fatalf("GetCluster error = %v", err)
		}
	})
}

func TestUpdateClusterImpersonationRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings Impersonation
	}{
		{"settings with every field set", everySetting},
		{"settings turned off with their prefixes", Impersonation{UserPrefix: "kubebench:", GroupPrefix: "oidc:"}},
		{"settings cleared", Impersonation{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := openTemp(t)
			c := Cluster{Name: "prod", Source: SourceKubeconfig, Kubeconfig: "k", Impersonation: Impersonation{Enabled: true, UserPrefix: "old:"}}
			id, err := s.AddCluster(c)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.UpdateCluster(id, ClusterUpdate{Impersonation: &tc.settings}); err != nil {
				t.Fatal(err)
			}
			c.Impersonation = tc.settings
			if got, err := s.GetCluster(id); err != nil || *got != stored(c, id) {
				t.Fatalf("GetCluster = %+v, %v; want %+v", got, err, stored(c, id))
			}
		})
	}

	t.Run("an update without settings", func(t *testing.T) {
		s, _ := openTemp(t)
		c := Cluster{Name: "prod", Source: SourceKubeconfig, Kubeconfig: "k", Impersonation: everySetting}
		id, err := s.AddCluster(c)
		if err != nil {
			t.Fatal(err)
		}
		name := "renamed"
		if err := s.UpdateCluster(id, ClusterUpdate{Name: &name}); err != nil {
			t.Fatal(err)
		}
		c.Name = name
		if got, err := s.GetCluster(id); err != nil || *got != stored(c, id) {
			t.Fatalf("GetCluster = %+v, %v; want %+v", got, err, stored(c, id))
		}
	})
}

func TestAuditImpersonationRoundTrip(t *testing.T) {
	at := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		entry AuditEntry
	}{
		{"a row sent with the stored credential", AuditEntry{Time: at, Username: "admin", Cluster: "prod",
			Action: "POST /api/users", Target: "user/bob", Status: 200, Detail: "{}"}},
		{"a row sent as an impersonated user and groups", AuditEntry{Time: at, Username: "alice", Cluster: "prod",
			Action: "DELETE /api/resource", Target: "pod/default/web-1", Status: 200, Detail: "{}",
			ImpersonatedUser: "kubebench:alice", ImpersonatedGroups: "kubebench:role:operator,oidc:dev"}},
		{"a row sent as an impersonated user without groups", AuditEntry{Time: at, Username: "bob", Cluster: "prod",
			Action: "GET /api/pods", Status: 503, ImpersonatedUser: "kubebench:bob"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := openTemp(t)
			if err := s.InsertAudit(tc.entry); err != nil {
				t.Fatal(err)
			}
			rows, err := s.ListAudit(t.Context(), AuditQuery{Limit: 10})
			if err != nil || len(rows) != 1 || rows[0].ID <= 0 {
				t.Fatalf("ListAudit = %+v, %v", rows, err)
			}
			want := tc.entry
			want.ID = rows[0].ID // assigned by the database
			if !rows[0].Time.Equal(at) {
				t.Fatalf("time = %v, want %v", rows[0].Time, at)
			}
			want.Time = rows[0].Time
			if !reflect.DeepEqual(rows[0], want) {
				t.Fatalf("row = %+v, want %+v", rows[0], want)
			}
		})
	}
}

func TestUserGroupsRoundTrip(t *testing.T) {
	t.Run("a local user", func(t *testing.T) {
		s, _ := openTemp(t)
		id, err := s.CreateUser("alice", "password1", RoleUser, false)
		if err != nil {
			t.Fatal(err)
		}
		if groups, err := s.UserGroups(id); err != nil || !reflect.DeepEqual(groups, []string{}) {
			t.Fatalf("UserGroups = %#v, %v; want none", groups, err)
		}
	})

	t.Run("an external user with groups", func(t *testing.T) {
		s, _ := openTemp(t)
		u, err := s.SignInExternal(ExternalAccount{Source: UserSourceOIDC, Subject: "s1", Username: "bob", Role: RoleUser,
			Groups: []string{"ops", "dev"}})
		if err != nil {
			t.Fatal(err)
		}
		if groups, err := s.UserGroups(u.ID); err != nil || !reflect.DeepEqual(groups, []string{"ops", "dev"}) {
			t.Fatalf("UserGroups = %#v, %v", groups, err)
		}
	})

	t.Run("an external user without groups", func(t *testing.T) {
		s, _ := openTemp(t)
		u, err := s.SignInExternal(ExternalAccount{Source: UserSourceLDAP, Subject: "s2", Username: "carol", Role: RoleUser})
		if err != nil {
			t.Fatal(err)
		}
		if groups, err := s.UserGroups(u.ID); err != nil || !reflect.DeepEqual(groups, []string{}) {
			t.Fatalf("UserGroups = %#v, %v; want none", groups, err)
		}
	})

	t.Run("an unknown user", func(t *testing.T) {
		s, _ := openTemp(t)
		if groups, err := s.UserGroups(9999); !errors.Is(err, ErrNotFound) || groups != nil {
			t.Fatalf("UserGroups = %#v, %v; want ErrNotFound", groups, err)
		}
	})

	t.Run("a user whose stored groups are not JSON", func(t *testing.T) {
		s, _ := openTemp(t)
		id, err := s.CreateUser("dave", "password1", RoleUser, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(`UPDATE users SET external_groups = 'x' WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
		groups, err := s.UserGroups(id)
		want := "groups of user " + strconv.FormatInt(id, 10) + ": invalid character 'x' looking for beginning of value"
		if err == nil || err.Error() != want || groups != nil {
			t.Fatalf("UserGroups = %#v, %v; want %q", groups, err, want)
		}
	})
}

// TestMigrateV10 upgrades a v9 database: existing clusters get no
// settings and existing audit rows no impersonated identity.
func TestMigrateV10(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v9.db")
	old, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_time_format=sqlite")
	if err != nil {
		t.Fatal(err)
	}
	v9 := &Store{db: old}
	for v := range 9 {
		if err := v9.withTx(func(tx *sql.Tx) error { return migrations[v](tx) }); err != nil {
			t.Fatalf("v%d: %v", v+1, err)
		}
	}
	for _, q := range []string{
		`PRAGMA user_version = 9`,
		`INSERT INTO clusters (name, source, kubeconfig) VALUES ('prod', 'kubeconfig', 'k')`,
		`INSERT INTO audit_log (ts, username, cluster, action, target, status, detail)
		 VALUES ('2026-11-14 12:00:00.000+00:00', 'alice', 'prod', 'GET /api/pods', '', 200, '')`,
	} {
		if _, err := old.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	old.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if v := schemaVersion(t, s); v != len(migrations) {
		t.Fatalf("user_version = %d, want %d", v, len(migrations))
	}
	if c, err := s.ClusterByName("prod"); err != nil || c.Impersonation != (Impersonation{}) {
		t.Fatalf("cluster = %+v, %v; want no settings", c, err)
	}
	rows, err := s.ListAudit(t.Context(), AuditQuery{Limit: 10})
	if err != nil || len(rows) != 1 || rows[0].ImpersonatedUser != "" || rows[0].ImpersonatedGroups != "" {
		t.Fatalf("audit = %+v, %v; want no impersonated identity", rows, err)
	}
}
