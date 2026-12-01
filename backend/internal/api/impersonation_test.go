package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
	"kubebench/internal/store"
)

// code is the reason code defined under id.
func code(t *testing.T, id string) reason.Code {
	t.Helper()
	c, ok := reason.Lookup(id)
	if !ok {
		t.Fatalf("no reason %s", id)
	}
	return c
}

func TestImpersonationError(t *testing.T) {
	t.Run("a reserved user name: 403", func(t *testing.T) {
		err := reason.New(code(t, "impersonation.reserved_user"), reason.Params{"user": "system:admin"})
		want := &apiError{status: http.StatusForbidden, code: plugin.CodeForbidden, reason: err.Code, params: err.Params}
		if got := impersonationError(err); !reflect.DeepEqual(got, want) {
			t.Fatalf("impersonationError = %#v, want %#v", got, want)
		}
	})

	t.Run("a credential that may not impersonate: 503", func(t *testing.T) {
		err := reason.New(code(t, "impersonation.not_permitted"), reason.Params{"cluster": "prod", "resource": "users", "name": "kubebench:bob"})
		want := &apiError{status: http.StatusServiceUnavailable, code: plugin.CodeCapabilityUnavailable, reason: err.Code, params: err.Params}
		if got := impersonationError(err); !reflect.DeepEqual(got, want) {
			t.Fatalf("impersonationError = %#v, want %#v", got, want)
		}
	})

	t.Run("an error without a reason: 503 with its message", func(t *testing.T) {
		err := errors.New("cluster prod: no client factory for impersonation")
		why := reason.From(err)
		want := &apiError{status: http.StatusServiceUnavailable, code: plugin.CodeCapabilityUnavailable, reason: why.Code, params: why.Params}
		if got := impersonationError(err); !reflect.DeepEqual(got, want) {
			t.Fatalf("impersonationError = %#v, want %#v", got, want)
		}
	})

	t.Run("a deadline: the error itself", func(t *testing.T) {
		err := fmt.Errorf("check: %w", context.DeadlineExceeded)
		if got := impersonationError(err); got != err {
			t.Fatalf("impersonationError = %#v, want the deadline", got)
		}
	})
}

func TestAuditIdentity(t *testing.T) {
	row := store.AuditEntry{Username: "alice", Action: "GET /api/pods", Status: 200}
	for _, tc := range []struct {
		name     string
		identity *kube.Identity
		want     store.AuditEntry
	}{
		{"the stored credential", nil, row},
		{"a user without groups", &kube.Identity{User: "kubebench:alice"},
			store.AuditEntry{Username: "alice", Action: "GET /api/pods", Status: 200, ImpersonatedUser: "kubebench:alice"}},
		{"a user with groups", &kube.Identity{User: "kubebench:alice", Groups: []string{"kubebench:role:operator", "oidc:dev"}},
			store.AuditEntry{Username: "alice", Action: "GET /api/pods", Status: 200, ImpersonatedUser: "kubebench:alice",
				ImpersonatedGroups: "kubebench:role:operator,oidc:dev"}},
		{"groups of 512 characters", &kube.Identity{User: "u", Groups: []string{strings.Repeat("g", 255), strings.Repeat("h", 256)}},
			store.AuditEntry{Username: "alice", Action: "GET /api/pods", Status: 200, ImpersonatedUser: "u",
				ImpersonatedGroups: strings.Repeat("g", 255) + "," + strings.Repeat("h", 256)}},
		{"groups of 513 characters: cut", &kube.Identity{User: "u", Groups: []string{strings.Repeat("g", 256), strings.Repeat("h", 256)}},
			store.AuditEntry{Username: "alice", Action: "GET /api/pods", Status: 200, ImpersonatedUser: "u",
				ImpersonatedGroups: strings.Repeat("g", 256) + "," + strings.Repeat("h", 254) + "…"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := row
			(&call{identity: tc.identity}).auditIdentity(&got)
			if got != tc.want {
				t.Fatalf("row = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDescribeIdentity(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   *kube.Identity
		want *impersonationView
	}{
		{"the stored credential", nil, nil},
		{"a user without groups: an empty list", &kube.Identity{User: "kubebench:alice"},
			&impersonationView{User: "kubebench:alice", Groups: []string{}}},
		{"every field", &kube.Identity{User: "bob", Groups: []string{"oidc:dev"}, Extra: map[string][]string{kube.SourceExtraKey: {"oidc"}}},
			&impersonationView{User: "bob", Groups: []string{"oidc:dev"}, Extra: map[string][]string{kube.SourceExtraKey: {"oidc"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := describeIdentity(tc.id); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("describeIdentity = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestImpersonationSettingsApply(t *testing.T) {
	configured := store.Impersonation{Enabled: true, UserPrefix: "kb:", ExternalUserPrefix: "sso:", GroupPrefix: "oidc:", RoleGroup: true, SourceExtra: true}
	for _, tc := range []struct {
		name    string
		body    impersonationSettings
		current store.Impersonation
		want    store.Impersonation
	}{
		{"nothing set on settings never configured: the default user prefix", impersonationSettings{}, store.Impersonation{},
			store.Impersonation{UserPrefix: store.DefaultImpersonationUserPrefix}},
		{"nothing set on configured settings: unchanged", impersonationSettings{}, configured, configured},
		{"enabled on settings never configured", impersonationSettings{Enabled: ptr(true)}, store.Impersonation{},
			store.Impersonation{Enabled: true, UserPrefix: "kubebench:"}},
		{"turned off: the prefixes kept", impersonationSettings{Enabled: ptr(false)}, configured,
			store.Impersonation{UserPrefix: "kb:", ExternalUserPrefix: "sso:", GroupPrefix: "oidc:", RoleGroup: true, SourceExtra: true}},
		{"every field", impersonationSettings{Enabled: ptr(true), UserPrefix: ptr("u:"), ExternalUserPrefix: ptr("e:"),
			GroupPrefix: ptr("g:"), RoleGroup: ptr(true), SourceExtra: ptr(true)}, store.Impersonation{},
			store.Impersonation{Enabled: true, UserPrefix: "u:", ExternalUserPrefix: "e:", GroupPrefix: "g:", RoleGroup: true, SourceExtra: true}},
		{"the user prefix cleared", impersonationSettings{UserPrefix: ptr("")}, configured,
			store.Impersonation{Enabled: true, ExternalUserPrefix: "sso:", GroupPrefix: "oidc:", RoleGroup: true, SourceExtra: true}},
		{"the role group and source extra turned off", impersonationSettings{RoleGroup: ptr(false), SourceExtra: ptr(false)}, configured,
			store.Impersonation{Enabled: true, UserPrefix: "kb:", ExternalUserPrefix: "sso:", GroupPrefix: "oidc:"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.body.apply(tc.current)
			if err != nil || got != tc.want {
				t.Fatalf("apply = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}

	for _, field := range []string{"userPrefix", "externalUserPrefix", "groupPrefix"} {
		t.Run("an invalid "+field+": 400, the current settings", func(t *testing.T) {
			var body impersonationSettings
			raw := fmt.Sprintf(`{"enabled":false,%q:"system:"}`, field)
			if err := json.Unmarshal([]byte(raw), &body); err != nil {
				t.Fatal(err)
			}
			got, err := body.apply(configured)
			want := &apiError{status: http.StatusBadRequest, code: plugin.CodeBadRequest, reason: kube.ReasonImpersonationPrefix,
				params: reason.Params{"field": field, "value": "system:", "detail": "system: is reserved for the cluster's own users and groups"}}
			if got != configured || !reflect.DeepEqual(err, want) {
				t.Fatalf("apply = %+v, %#v; want the current settings, %#v", got, err, want)
			}
		})
	}
}

func TestDecodeImpersonation(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want *impersonationSettings
	}{
		{"absent", "", nil},
		{"null", "null", nil},
		{"an empty object", "{}", &impersonationSettings{}},
		{"every field", `{"enabled":true,"userPrefix":"u:","externalUserPrefix":"e:","groupPrefix":"g:","roleGroup":false,"sourceExtra":true}`,
			&impersonationSettings{Enabled: ptr(true), UserPrefix: ptr("u:"), ExternalUserPrefix: ptr("e:"), GroupPrefix: ptr("g:"),
				RoleGroup: ptr(false), SourceExtra: ptr(true)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeImpersonation(json.RawMessage(tc.raw))
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("decodeImpersonation = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}

	t.Run("a field of the wrong type: 400", func(t *testing.T) {
		got, err := decodeImpersonation(json.RawMessage(`{"enabled":"yes"}`))
		want := badRequest(reasonImpersonationBody, reason.Params{
			"detail": "json: cannot unmarshal string into Go struct field impersonationSettings.enabled of type bool"})
		if got != nil || !reflect.DeepEqual(err, want) {
			t.Fatalf("decodeImpersonation = %+v, %#v; want %#v", got, err, want)
		}
	})
}

func TestValidCheckCount(t *testing.T) {
	tooMany := badRequest(reasonTooManyChecks, reason.Params{"max": maxAccessChecks})
	for _, tc := range []struct {
		name string
		n    int
		want error
	}{
		{"no checks", 0, tooMany},
		{"one check", 1, nil},
		{"63 checks", 63, nil},
		{"64 checks", 64, nil},
		{"65 checks", 65, tooMany},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := validCheckCount(tc.n); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("validCheckCount(%d) = %#v, want %#v", tc.n, got, tc.want)
			}
		})
	}
}

func TestValidCheck(t *testing.T) {
	missing := badRequest(reason.FieldRequired, reason.Params{"field": "checks[].verb, checks[].resource"})
	for _, tc := range []struct {
		name string
		q    kube.AccessCheck
		want error
	}{
		{"a verb and a resource", kube.AccessCheck{Verb: "get", Resource: "pods"}, nil},
		{"every field", kube.AccessCheck{Verb: "create", Group: "", Resource: "pods", Subresource: "exec", Namespace: "default", Name: "web-1"}, nil},
		{"no verb", kube.AccessCheck{Resource: "pods"}, missing},
		{"no resource", kube.AccessCheck{Verb: "get"}, missing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := validCheck(tc.q); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("validCheck = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestImpersonationChanged(t *testing.T) {
	on := store.Impersonation{Enabled: true, UserPrefix: "kubebench:"}
	off := store.Impersonation{UserPrefix: "kubebench:"}
	for _, tc := range []struct {
		name       string
		opened     store.Impersonation
		openedRole string
		current    store.Impersonation
		role       string
		want       bool
	}{
		{"nothing changed, impersonation on", on, "operator", on, "operator", false},
		{"nothing changed, impersonation off", off, "operator", off, "operator", false},
		{"turned on", off, "operator", on, "operator", true},
		{"turned off", on, "operator", off, "operator", true},
		{"a prefix changed", on, "operator", store.Impersonation{Enabled: true, UserPrefix: "kb:"}, "operator", true},
		{"a prefix changed while off", off, "operator", store.Impersonation{UserPrefix: "kb:"}, "operator", true},
		{"another role, impersonation on", on, "operator", on, "viewer", true},
		{"another role, impersonation off", off, "operator", off, "viewer", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := impersonationChanged(tc.opened, tc.openedRole, tc.current, tc.role); got != tc.want {
				t.Fatalf("impersonationChanged = %v, want %v", got, tc.want)
			}
		})
	}
}
