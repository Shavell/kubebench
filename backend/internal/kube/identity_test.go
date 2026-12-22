package kube

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"k8s.io/client-go/rest"

	"kubebench/internal/reason"
	"kubebench/internal/store"
)

// sameError reports whether got is want, compared whole (nil only as nil).
func sameError(got, want error) bool {
	if want == nil {
		return got == nil
	}
	return reflect.DeepEqual(got, want)
}

func TestValidatePrefix(t *testing.T) {
	invalid := func(value, detail string) error {
		return reason.New(ReasonImpersonationPrefix, reason.Params{"field": "groupPrefix", "value": value, "detail": detail})
	}
	const tooLong = "longer than 64 bytes"
	const space = "it contains white space or control characters"
	const system = "system: is reserved for the cluster's own users and groups"
	for _, tc := range []struct {
		name  string
		value string
		want  error
	}{
		{"an empty prefix", "", nil},
		{"a plain prefix", "kubebench:", nil},
		{"a prefix with a slash", "corp/", nil},
		{"letters outside ASCII", "kübench:", nil},
		{"a prefix of 63 bytes", strings.Repeat("p", 63), nil},
		{"a prefix of 64 bytes", strings.Repeat("p", 64), nil},
		{"a prefix of 65 bytes", strings.Repeat("p", 65), invalid(strings.Repeat("p", 65), tooLong)},
		{"64 bytes in 32 two-byte letters", strings.Repeat("é", 32), nil},
		{"65 bytes in 33 letters", strings.Repeat("é", 32) + "p", invalid(strings.Repeat("é", 32)+"p", tooLong)},
		{"too long and with a space: the length is named", strings.Repeat("p", 64) + " ", invalid(strings.Repeat("p", 64)+" ", tooLong)},
		{"a space", "a b", invalid("a b", space)},
		{"a tab", "tab\t", invalid("tab\t", space)},
		{"a control character", "a\x01", invalid("a\x01", space)},
		{"a non-breaking space", "a ", invalid("a ", space)},
		{"a zero-width space", "a​", invalid("a​", space)},
		{"the system: prefix", "system:", invalid("system:", system)},
		{"the system: prefix in capitals", "System:x", invalid("System:x", system)},
		{"system without a colon", "systemd-", nil},
		{"system: later in the prefix", "corp:system:", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidatePrefix("groupPrefix", tc.value); !sameError(err, tc.want) {
				t.Fatalf("ValidatePrefix(%q) = %#v, want %#v", tc.value, err, tc.want)
			}
		})
	}
}

func TestValidateGroupPrefix(t *testing.T) {
	const role = "kubebench:role: is reserved for the groups of KubeBench's roles"
	invalid := func(value, detail string) error {
		return reason.New(ReasonImpersonationPrefix, reason.Params{"field": "groupPrefix", "value": value, "detail": detail})
	}
	for _, tc := range []struct {
		name  string
		value string
		want  error
	}{
		{"an empty prefix", "", nil},
		{"kubebench:", "kubebench:", nil},
		{"kubebench:ro", "kubebench:ro", nil},
		{"kubebench:roles:", "kubebench:roles:", nil},
		{"the role group prefix", "kubebench:role:", invalid("kubebench:role:", role)},
		{"the role group prefix in capitals", "KubeBench:Role:x", invalid("KubeBench:Role:x", role)},
		{"the general checks still apply", "system:", invalid("system:", "system: is reserved for the cluster's own users and groups")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateGroupPrefix("groupPrefix", tc.value); !sameError(err, tc.want) {
				t.Fatalf("ValidateGroupPrefix(%q) = %#v, want %#v", tc.value, err, tc.want)
			}
		})
	}
	// The user prefixes name users, not groups: kubebench:role: is fine there.
	if err := ValidatePrefix("userPrefix", "kubebench:role:"); err != nil {
		t.Fatalf("ValidatePrefix(userPrefix) = %v, want nil", err)
	}
}

// groupsOf are n groups g0000, g0001, … in order.
func groupsOf(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%sg%04d", prefix, i)
	}
	return out
}

func TestIdentityFor(t *testing.T) {
	on := store.Impersonation{Enabled: true, UserPrefix: "kubebench:"}
	external := store.Impersonation{Enabled: true, UserPrefix: "kubebench:", GroupPrefix: "oidc:"}
	oidc := func(name string, groups ...string) Subject {
		return Subject{Username: name, Source: store.UserSourceOIDC, Groups: groups}
	}
	for _, tc := range []struct {
		name     string
		settings store.Impersonation
		subject  Subject
		want     *Identity
	}{
		{"a local user", on, Subject{Username: "alice", Source: store.UserSourceLocal, Role: "operator"},
			&Identity{User: "kubebench:alice"}},
		{"a user without a source counts as local",
			store.Impersonation{Enabled: true, UserPrefix: "kubebench:", ExternalUserPrefix: "sso:"}, Subject{Username: "alice"},
			&Identity{User: "kubebench:alice"}},
		{"a local user's groups are left out", external, Subject{Username: "alice", Source: store.UserSourceLocal, Groups: []string{"dev"}},
			&Identity{User: "kubebench:alice"}},
		{"an OIDC user with the external prefix", store.Impersonation{Enabled: true, ExternalUserPrefix: "sso:"}, oidc("bob"),
			&Identity{User: "sso:bob"}},
		{"an LDAP user without an external prefix", on, Subject{Username: "carol", Source: store.UserSourceLDAP},
			&Identity{User: "carol"}},
		{"an external user's groups, prefixed, sorted and once each", external, oidc("bob", "ops", "dev", "ops"),
			&Identity{User: "bob", Groups: []string{"oidc:dev", "oidc:ops"}}},
		{"an external user's groups without a group prefix", on, oidc("bob", "dev"),
			&Identity{User: "bob", Groups: []string{"dev"}}},
		{"the role group", store.Impersonation{Enabled: true, RoleGroup: true}, Subject{Username: "dave", Source: store.UserSourceLocal, Role: "viewer"},
			&Identity{User: "dave", Groups: []string{"kubebench:role:viewer"}}},
		{"the role group without a role", store.Impersonation{Enabled: true, RoleGroup: true}, Subject{Username: "dave", Source: store.UserSourceLocal},
			&Identity{User: "dave"}},
		{"the role group sorted among external groups", store.Impersonation{Enabled: true, RoleGroup: true, GroupPrefix: "x:"},
			Subject{Username: "bob", Source: store.UserSourceOIDC, Groups: []string{"dev"}, Role: "operator"},
			&Identity{User: "bob", Groups: []string{"kubebench:role:operator", "x:dev"}}},
		{"the source extra of a local user", store.Impersonation{Enabled: true, SourceExtra: true}, Subject{Username: "erin", Source: store.UserSourceLocal},
			&Identity{User: "erin", Extra: map[string][]string{SourceExtraKey: {"local"}}}},
		{"the source extra of a user without a source", store.Impersonation{Enabled: true, SourceExtra: true}, Subject{Username: "erin"},
			&Identity{User: "erin", Extra: map[string][]string{SourceExtraKey: {"local"}}}},
		{"the source extra of an OIDC user", store.Impersonation{Enabled: true, SourceExtra: true}, oidc("erin"),
			&Identity{User: "erin", Extra: map[string][]string{SourceExtraKey: {"oidc"}}}},
		{"groups starting with system:, in any case", on, oidc("eve", "system:masters", "System:Nodes", "ok"),
			&Identity{User: "eve", Groups: []string{"ok"}}},
		{"a group prefix that makes groups reserved", store.Impersonation{Enabled: true, GroupPrefix: "system:"}, oidc("eve", "masters"),
			&Identity{User: "eve"}},
		{"an empty group without a group prefix", on, oidc("eve", ""),
			&Identity{User: "eve"}},
		{"an empty group with a group prefix", external, oidc("eve", ""),
			&Identity{User: "eve"}},
		{"groups with white space or control characters", on, oidc("eve", "a b", "tab\t", "a\x01", "ok"),
			&Identity{User: "eve", Groups: []string{"ok"}}},
		{"a group of 256 bytes, prefix included", external, oidc("eve", strings.Repeat("g", 251)),
			&Identity{User: "eve", Groups: []string{"oidc:" + strings.Repeat("g", 251)}}},
		{"a group of 257 bytes, prefix included", external, oidc("eve", strings.Repeat("g", 252)),
			&Identity{User: "eve"}},
		{"255 groups", on, oidc("eve", groupsOf("", 255)...),
			&Identity{User: "eve", Groups: groupsOf("", 255)}},
		{"256 groups", on, oidc("eve", groupsOf("", 256)...),
			&Identity{User: "eve", Groups: groupsOf("", 256)}},
		{"257 groups: the first 256 in order", on, oidc("eve", groupsOf("", 257)...),
			&Identity{User: "eve", Groups: groupsOf("", 256)}},
		{"a prefix keeps a local system:x apart from the cluster's users", on,
			Subject{Username: "system:x", Source: store.UserSourceLocal},
			&Identity{User: "kubebench:system:x"}},
		{"every setting",
			store.Impersonation{Enabled: true, UserPrefix: "kb:", ExternalUserPrefix: "sso:", GroupPrefix: "oidc:", RoleGroup: true, SourceExtra: true},
			Subject{Username: "frank", Source: store.UserSourceLDAP, Groups: []string{"ops"}, Role: "admin"},
			&Identity{User: "sso:frank", Groups: []string{"kubebench:role:admin", "oidc:ops"},
				Extra: map[string][]string{SourceExtraKey: {"ldap"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := IdentityFor(tc.settings, tc.subject)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("IdentityFor = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// The groups starting with RoleGroupPrefix belong to KubeBench: only the
// role group it makes itself is sent, never one an identity provider names.
func TestIdentityForReservesRoleGroups(t *testing.T) {
	oidc := func(role string, groups ...string) Subject {
		return Subject{Username: "eve", Source: store.UserSourceOIDC, Groups: groups, Role: role}
	}
	withRole := func(prefix string) store.Impersonation {
		return store.Impersonation{Enabled: true, GroupPrefix: prefix, RoleGroup: true}
	}
	withoutRole := func(prefix string) store.Impersonation {
		return store.Impersonation{Enabled: true, GroupPrefix: prefix}
	}
	for _, tc := range []struct {
		name     string
		settings store.Impersonation
		subject  Subject
		want     []string
	}{
		{"without a group prefix", withRole(""), oidc("viewer", "kubebench:role:admin", "dev"),
			[]string{"dev", "kubebench:role:viewer"}},
		{"in capitals", withRole(""), oidc("viewer", "KubeBench:Role:Admin", "KUBEBENCH:ROLE:operator", "dev"),
			[]string{"dev", "kubebench:role:viewer"}},
		{"a group prefix of kubebench:", withRole("kubebench:"), oidc("viewer", "role:admin", "dev"),
			[]string{"kubebench:dev", "kubebench:role:viewer"}},
		{"a group prefix of kubebench:ro", withRole("kubebench:ro"), oidc("viewer", "le:admin", "ot"),
			[]string{"kubebench:role:viewer", "kubebench:root"}},
		{"a group prefix in capitals", withRole("KubeBench:"), oidc("viewer", "Role:Admin", "dev"),
			[]string{"KubeBench:dev", "kubebench:role:viewer"}},
		{"a group prefix that is the reserved one", withRole("kubebench:role:"), oidc("viewer", "admin", "dev"),
			[]string{"kubebench:role:viewer"}},
		{"the provider names the user's own role group", withRole(""), oidc("admin", "kubebench:role:admin"),
			[]string{"kubebench:role:admin"}},
		{"without a role", withRole(""), oidc("", "kubebench:role:admin", "dev"),
			[]string{"dev"}},
		{"role group off, without a group prefix", withoutRole(""), oidc("viewer", "kubebench:role:admin", "dev"),
			[]string{"dev"}},
		{"role group off, a group prefix of kubebench:", withoutRole("kubebench:"), oidc("admin", "role:admin", "dev"),
			[]string{"kubebench:dev"}},
		{"kubebench:role without the colon is not reserved", withRole(""), oidc("viewer", "kubebench:roles", "kubebench:role"),
			[]string{"kubebench:role", "kubebench:role:viewer", "kubebench:roles"}},
		{"a local user keeps the role group", withRole("kubebench:"),
			Subject{Username: "alice", Source: store.UserSourceLocal, Groups: []string{"role:admin"}, Role: "operator"},
			[]string{"kubebench:role:operator"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := IdentityFor(tc.settings, tc.subject)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.Groups, tc.want) {
				t.Fatalf("groups = %q, want %q", got.Groups, tc.want)
			}
		})
	}
}

func TestIdentityForRefuses(t *testing.T) {
	reserved := func(user string) error {
		return reason.New(reasonImpersonationReserved, reason.Params{"user": user})
	}
	on := store.Impersonation{Enabled: true, UserPrefix: "kubebench:"}
	for _, tc := range []struct {
		name     string
		settings store.Impersonation
		subject  Subject
		want     error
	}{
		{"an external user named system:admin", on, Subject{Username: "system:admin", Source: store.UserSourceOIDC},
			reserved("system:admin")},
		{"an external user named in capitals", on, Subject{Username: "SYSTEM:kube-controller-manager", Source: store.UserSourceLDAP},
			reserved("SYSTEM:kube-controller-manager")},
		{"an external prefix that makes the name reserved", store.Impersonation{Enabled: true, ExternalUserPrefix: "system:"},
			Subject{Username: "bob", Source: store.UserSourceOIDC}, reserved("system:bob")},
		{"an empty user name (today: refused as the prefix alone)", on, Subject{Source: store.UserSourceLocal},
			reserved("kubebench:")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := IdentityFor(tc.settings, tc.subject)
			if got != nil || !sameError(err, tc.want) {
				t.Fatalf("IdentityFor = %+v, %#v; want %#v", got, err, tc.want)
			}
		})
	}

	t.Run("a user name with a space", func(t *testing.T) {
		_, err := IdentityFor(on, Subject{Username: "John Smith", Source: store.UserSourceOIDC})
		if code, _, _ := reason.Of(err); code != reasonImpersonationUnprintable {
			t.Fatalf("reason = %q, want %q (%v)", code, reasonImpersonationUnprintable, err)
		}
	})
}

func TestIdentityKey(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   Identity
		want string
	}{
		{"a user only", Identity{User: "alice"}, "alice"},
		{"a user and groups", Identity{User: "alice", Groups: []string{"dev", "ops"}}, "alice\x00gdev\x00gops"},
		{"extra keys in sorted order", Identity{User: "alice", Extra: map[string][]string{"z": {"1"}, "a": {"2", "3"}}},
			"alice\x00ea\x00v2\x00v3\x00ez\x00v1"},
		{"a group and an extra key of the same name", Identity{User: "alice", Groups: []string{"x"}, Extra: map[string][]string{"x": nil}},
			"alice\x00gx\x00ex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.id.key(); got != tc.want {
				t.Fatalf("key = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestIdentityConfig(t *testing.T) {
	t.Run("every field", func(t *testing.T) {
		id := Identity{User: "alice", Groups: []string{"dev"}, Extra: map[string][]string{SourceExtraKey: {"local"}}}
		want := rest.ImpersonationConfig{UserName: "alice", Groups: []string{"dev"}, Extra: map[string][]string{SourceExtraKey: {"local"}}}
		if got := id.config(); !reflect.DeepEqual(got, want) {
			t.Fatalf("config = %+v, want %+v", got, want)
		}
	})

	t.Run("the groups are a copy", func(t *testing.T) {
		id := Identity{User: "alice", Groups: []string{"dev"}}
		id.config().Groups[0] = "changed"
		if !slices.Equal(id.Groups, []string{"dev"}) {
			t.Fatalf("groups = %v, want [dev]", id.Groups)
		}
	})
}
