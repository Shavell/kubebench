package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestSignInExternalCreatesAndUpdates(t *testing.T) {
	s, _ := openTemp(t)
	prod, _ := s.AddCluster(Cluster{Name: "prod", Source: SourceAddress, Address: "https://prod"})
	dev, _ := s.AddCluster(Cluster{Name: "dev", Source: SourceAddress, Address: "https://dev"})

	u, err := s.SignInExternal(ExternalAccount{
		Source: UserSourceOIDC, Subject: "sub-1", Username: "alice", DisplayName: "Alice", Email: "a@x.test",
		Groups: []string{"ops"}, Role: RoleUser,
		ClusterRoles: map[int64]string{prod: ClusterRoleOperator, dev + 100: ClusterRoleViewer},
	})
	if err != nil {
		t.Fatal(err)
	}
	if u.Source != UserSourceOIDC || u.DisplayName != "Alice" || u.Email != "a@x.test" || u.MustChangePassword {
		t.Fatalf("created %+v", u)
	}
	if role, _ := s.ClusterRole(u, prod); role != ClusterRoleOperator {
		t.Fatalf("prod role %q", role)
	}

	// Same subject, new username and groups: the account is updated and
	// its assignments replaced.
	u2, err := s.SignInExternal(ExternalAccount{
		Source: UserSourceOIDC, Subject: "sub-1", Username: "alice2", Role: RoleAdmin,
		ClusterRoles: map[int64]string{dev: ClusterRoleViewer},
	})
	if err != nil {
		t.Fatal(err)
	}
	if u2.ID != u.ID || u2.Username != "alice2" || u2.Role != RoleAdmin {
		t.Fatalf("updated %+v", u2)
	}
	assignments, _ := s.Assignments()
	if len(assignments) != 1 || assignments[0].ClusterID != dev || assignments[0].Role != ClusterRoleViewer {
		t.Fatalf("assignments %+v", assignments)
	}

	ext, err := s.ExternalUserByUsername("alice2")
	if err != nil || ext.LastSignIn == nil || len(ext.Groups) != 0 {
		t.Fatalf("external user %+v, %v", ext, err)
	}
}

func TestSignInExternalNeverTakesOverAnAccount(t *testing.T) {
	s, _ := openTemp(t)
	if _, err := s.CreateUser("admin", "password-1", RoleAdmin, false); err != nil {
		t.Fatal(err)
	}
	_, err := s.SignInExternal(ExternalAccount{Source: UserSourceOIDC, Subject: "x", Username: "admin", Role: RoleAdmin})
	if !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("local name: %v", err)
	}
	if _, err := s.SignInExternal(ExternalAccount{Source: UserSourceOIDC, Subject: "a", Username: "alice", Role: RoleUser}); err != nil {
		t.Fatal(err)
	}
	// The same name from another subject or source is refused too.
	for _, a := range []ExternalAccount{
		{Source: UserSourceOIDC, Subject: "b", Username: "alice", Role: RoleUser},
		{Source: UserSourceLDAP, Subject: "a", Username: "alice", Role: RoleUser},
	} {
		if _, err := s.SignInExternal(a); !errors.Is(err, ErrUsernameTaken) {
			t.Fatalf("%+v: %v", a, err)
		}
	}
}

// Usernames that differ only in case name the same account: an external
// "Admin" never appears next to the local "admin", and no new local
// account can be created as a case variant of another.
func TestUsernamesConflictIgnoringCase(t *testing.T) {
	s, _ := openTemp(t)
	if _, err := s.CreateUser("admin", "password-1", RoleAdmin, false); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Admin", "ADMIN"} {
		if _, err := s.SignInExternal(ExternalAccount{Source: UserSourceOIDC, Subject: "x", Username: name, Role: RoleAdmin}); !errors.Is(err, ErrUsernameTaken) {
			t.Fatalf("external %q: %v", name, err)
		}
		if _, err := s.CreateUser(name, "password-1", RoleUser, false); !errors.Is(err, ErrConflict) {
			t.Fatalf("local %q: %v", name, err)
		}
	}
	// An external account whose provider changes the case of its name
	// keeps its account.
	carol, err := s.SignInExternal(ExternalAccount{Source: UserSourceOIDC, Subject: "c", Username: "carol", Role: RoleUser})
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.SignInExternal(ExternalAccount{Source: UserSourceOIDC, Subject: "c", Username: "Carol", Role: RoleUser})
	if err != nil || again.ID != carol.ID || again.Username != "Carol" {
		t.Fatalf("renamed = %+v, %v", again, err)
	}
	if u, err := s.UserByUsername("ADMIN"); err != nil || u.Username != "admin" {
		t.Fatalf("UserByUsername = %+v, %v", u, err)
	}
	if u, err := s.ExternalUserByUsername("CAROL"); err != nil || u.ID != carol.ID {
		t.Fatalf("ExternalUserByUsername = %+v, %v", u, err)
	}
}

func TestExternalUsersHaveNoPassword(t *testing.T) {
	s, _ := openTemp(t)
	if _, err := s.SignInExternal(ExternalAccount{Source: UserSourceLDAP, Subject: "cn=a", Username: "alice", Role: RoleUser}); err != nil {
		t.Fatal(err)
	}
	for _, pw := range []string{"", "anything"} {
		if _, err := s.Authenticate("alice", pw); !errors.Is(err, ErrNotFound) {
			t.Fatalf("password %q: %v", pw, err)
		}
	}
	if _, err := s.ExternalUserByUsername("nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestLastLocalAdminIsKept(t *testing.T) {
	s, _ := openTemp(t)
	local, _ := s.CreateUser("admin", "password-1", RoleAdmin, false)
	ext, err := s.SignInExternal(ExternalAccount{Source: UserSourceOIDC, Subject: "a", Username: "boss", Role: RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	// An external admin does not count as the break-glass admin.
	if err := s.SetUserRole(local, RoleUser); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("demote: %v", err)
	}
	if err := s.DeleteUser(local); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("delete: %v", err)
	}
	// External admins can always be demoted or deleted.
	if err := s.SetUserRole(ext.ID, RoleUser); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteUser(ext.ID); err != nil {
		t.Fatal(err)
	}
}

func TestRevokeExternalSessionsAndIDToken(t *testing.T) {
	s, _ := openTemp(t)
	u, _ := s.SignInExternal(ExternalAccount{Source: UserSourceOIDC, Subject: "a", Username: "alice", Role: RoleUser})
	token, err := s.CreateExternalSession(u.ID, time.Hour, "id-token")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.SessionIDToken(token); got != "id-token" {
		t.Fatalf("id token %q", got)
	}
	if ok, err := s.RevokeExternalSessions(UserSourceOIDC, "a"); !ok || err != nil {
		t.Fatalf("revoke: %v %v", ok, err)
	}
	if _, err := s.UserBySession(context.Background(), token); !errors.Is(err, ErrNotFound) {
		t.Fatal("session survived")
	}
	if ok, _ := s.RevokeExternalSessions(UserSourceOIDC, "unknown"); ok {
		t.Fatal("unknown subject reported")
	}
}

func TestGroupMappings(t *testing.T) {
	s, _ := openTemp(t)
	created, err := s.CreateGroupMapping(GroupMapping{Group: " kb-admins ", Role: RoleAdmin})
	if err != nil {
		t.Fatal(err)
	}
	id := created.ID
	if _, err := s.CreateGroupMapping(GroupMapping{Group: "KB-ADMINS", Role: RoleAdmin}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate: %v", err)
	}
	for _, bad := range []GroupMapping{
		{Group: "", Role: RoleAdmin},
		{Group: "g", Role: RoleAdmin, Cluster: "prod"},
		{Group: "g", Role: ClusterRoleViewer},
		{Group: "g", Role: "owner", Cluster: "prod"},
		{Group: "g", Role: RoleAdmin, Source: "saml"},
	} {
		if _, err := s.CreateGroupMapping(bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if _, err := s.UpdateGroupMapping(GroupMapping{ID: id, Group: "ops", Role: ClusterRoleOperator, Cluster: "prod", Source: UserSourceLDAP}); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListGroupMappings()
	if len(list) != 1 || list[0].Group != "ops" || list[0].Cluster != "prod" || list[0].Source != UserSourceLDAP {
		t.Fatalf("list %+v", list)
	}
	if err := s.DeleteGroupMapping(id); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteGroupMapping(id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestSeedGroupMappingsOnce(t *testing.T) {
	s, _ := openTemp(t)
	seeds := []GroupMapping{{Group: "kb-admins", Role: RoleAdmin}, {Group: "ops", Role: ClusterRoleViewer, Cluster: "prod"}}
	if ok, err := s.SeedGroupMappings(seeds); !ok || err != nil {
		t.Fatalf("first seed: %v %v", ok, err)
	}
	list, _ := s.ListGroupMappings()
	if err := s.DeleteGroupMapping(list[0].ID); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SeedGroupMappings(seeds); ok || err != nil {
		t.Fatalf("second seed: %v %v", ok, err)
	}
	after, _ := s.ListGroupMappings()
	if len(after) != 1 {
		t.Fatalf("a deleted seed came back: %+v", after)
	}
	if _, err := s.SeedGroupMappings([]GroupMapping{{Group: "x", Role: "owner"}}); err == nil {
		t.Fatal("invalid seed accepted")
	}
	groups := []string{}
	for _, m := range after {
		groups = append(groups, m.Group)
	}
	if !slices.Equal(groups, []string{"ops"}) {
		t.Fatalf("groups %v", groups)
	}
}

// After seeding, a change of the configured mappings is reported (with the
// configured mappings the store lacks); mappings added or removed in the
// UI are not a change of the configuration.
func TestGroupMappingsDrift(t *testing.T) {
	s, _ := openTemp(t)
	admins := GroupMapping{Group: "kb-admins", Role: RoleAdmin}
	ops := GroupMapping{Group: "ops", Role: ClusterRoleViewer, Cluster: "prod"}
	drift := func(configured ...GroupMapping) *MappingsDrift {
		t.Helper()
		d, err := s.GroupMappingsDrift(configured)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}

	if d := drift(admins); d != nil {
		t.Fatalf("drift before any seeding: %+v", d)
	}
	if ok, err := s.SeedGroupMappings([]GroupMapping{admins, ops}); !ok || err != nil {
		t.Fatalf("seed: %v %v", ok, err)
	}
	// The same set, in another order, case and spacing: unchanged.
	if d := drift(GroupMapping{Group: " OPS ", Role: ClusterRoleViewer, Cluster: "prod"}, admins); d != nil {
		t.Fatalf("drift for the seeded set: %+v", d)
	}

	// UI changes are not configuration changes.
	if _, err := s.CreateGroupMapping(GroupMapping{Group: "devs", Role: ClusterRoleOperator, Cluster: "dev"}); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListGroupMappings()
	for _, m := range list {
		if m.Group == "ops" {
			if err := s.DeleteGroupMapping(m.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if d := drift(admins, ops); d != nil {
		t.Fatalf("drift after UI changes: %+v", d)
	}

	// A changed configuration: a new mapping that the store lacks.
	auditors := GroupMapping{Group: "auditors", Role: ClusterRoleViewer, Cluster: "prod"}
	d := drift(admins, ops, auditors)
	if d == nil || !d.Changed || d.Configured != 3 || d.Stored != 2 || d.SeededAt.IsZero() {
		t.Fatalf("drift = %+v", d)
	}
	if want := []GroupMapping{auditors, ops}; !slices.Equal(d.Missing, want) {
		t.Fatalf("missing = %+v, want %+v", d.Missing, want)
	}

	// The admin mapping removed from the configuration: still a change,
	// though nothing configured is missing.
	if d := drift(ops); d == nil || !d.Changed || d.Configured != 1 || len(d.Missing) != 1 {
		t.Fatalf("drift without the admin mapping = %+v", d)
	}
	// The whole configuration removed.
	if d := drift(); d == nil || !d.Changed || d.Configured != 0 || len(d.Missing) != 0 {
		t.Fatalf("drift without configuration = %+v", d)
	}
}

// A database seeded before fingerprints were stored reports only the
// configured mappings that it lacks.
func TestGroupMappingsDriftWithoutFingerprint(t *testing.T) {
	s, _ := openTemp(t)
	admins := GroupMapping{Group: "kb-admins", Role: RoleAdmin}
	if ok, err := s.SeedGroupMappings([]GroupMapping{admins}); !ok || err != nil {
		t.Fatalf("seed: %v %v", ok, err)
	}
	if _, err := s.db.Exec(`DELETE FROM app_settings WHERE key = ?`, settingMappingsSeededHash); err != nil {
		t.Fatal(err)
	}
	for _, configured := range [][]GroupMapping{{admins}, {}} {
		if d, err := s.GroupMappingsDrift(configured); d != nil || err != nil {
			t.Fatalf("drift for %+v = %+v, %v", configured, d, err)
		}
	}
	ops := GroupMapping{Group: "ops", Role: ClusterRoleViewer, Cluster: "prod"}
	d, err := s.GroupMappingsDrift([]GroupMapping{admins, ops})
	if err != nil || d == nil || d.Changed || !slices.Equal(d.Missing, []GroupMapping{ops}) {
		t.Fatalf("drift = %+v, %v", d, err)
	}
}
