package store

import "testing"

func TestClusterImpersonationSettings(t *testing.T) {
	s, _ := openTemp(t)
	id, err := s.AddCluster(Cluster{Name: "prod", Source: SourceKubeconfig, Kubeconfig: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := s.GetCluster(id); c.Impersonation != (Impersonation{}) {
		t.Fatalf("a new cluster impersonates: %+v", c.Impersonation)
	}
	var stored string
	if err := s.db.QueryRow(`SELECT impersonation FROM clusters WHERE id = ?`, id).Scan(&stored); err != nil || stored != "" {
		t.Fatalf("stored = %q, %v; want empty", stored, err)
	}

	on := Impersonation{Enabled: true, UserPrefix: "kubebench:", GroupPrefix: "oidc:", RoleGroup: true, SourceExtra: true}
	if err := s.UpdateCluster(id, ClusterUpdate{Impersonation: &on}); err != nil {
		t.Fatal(err)
	}
	c, err := s.GetCluster(id)
	if err != nil || c.Impersonation != on {
		t.Fatalf("after update = %+v, %v", c.Impersonation, err)
	}
	// Records stay comparable: the runtime cache relies on it.
	before := *c
	off := on
	off.Enabled = false
	if err := s.UpdateCluster(id, ClusterUpdate{Impersonation: &off}); err != nil {
		t.Fatal(err)
	}
	if after, _ := s.GetCluster(id); *after == before || after.Impersonation.Enabled {
		t.Fatalf("turning impersonation off changed nothing: %+v", after.Impersonation)
	}

	added, err := s.AddCluster(Cluster{Name: "stage", Source: SourceKubeconfig, Kubeconfig: "k", Impersonation: on})
	if err != nil {
		t.Fatal(err)
	}
	if c, _ := s.ClusterByName("stage"); c.ID != added || c.Impersonation != on {
		t.Fatalf("added = %+v", c)
	}
}

func TestUserGroups(t *testing.T) {
	s, _ := openTemp(t)
	local, err := s.CreateUser("alice", "password1", RoleUser, false)
	if err != nil {
		t.Fatal(err)
	}
	if groups, err := s.UserGroups(local); err != nil || len(groups) != 0 {
		t.Fatalf("local groups = %v, %v", groups, err)
	}
	u, err := s.SignInExternal(ExternalAccount{Source: UserSourceOIDC, Subject: "s1", Username: "bob", Role: RoleUser,
		Groups: []string{"dev", "ops"}})
	if err != nil {
		t.Fatal(err)
	}
	if groups, err := s.UserGroups(u.ID); err != nil || len(groups) != 2 || groups[0] != "dev" || groups[1] != "ops" {
		t.Fatalf("external groups = %v, %v", groups, err)
	}
	if _, err := s.UserGroups(9999); err != ErrNotFound {
		t.Fatalf("unknown user: %v", err)
	}
}

func TestAuditImpersonation(t *testing.T) {
	s, _ := openTemp(t)
	if err := s.InsertAudit(AuditEntry{Username: "alice", Action: "DELETE /api/resource", Status: 200,
		ImpersonatedUser: "kubebench:alice", ImpersonatedGroups: "kubebench:role:operator"}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertAudit(AuditEntry{Username: "admin", Action: "POST /api/users", Status: 200}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListAudit(AuditQuery{Limit: 10})
	if err != nil || len(rows) != 2 {
		t.Fatalf("rows = %v, %v", rows, err)
	}
	if rows[0].ImpersonatedUser != "" || rows[1].ImpersonatedUser != "kubebench:alice" ||
		rows[1].ImpersonatedGroups != "kubebench:role:operator" {
		t.Fatalf("rows = %+v", rows)
	}
}
