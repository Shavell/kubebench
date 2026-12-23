package api

import (
	"net/http"
	"testing"

	"kubebench/internal/plugin"
	"kubebench/internal/plugins/helm"
)

// helmStatus is the Helm plugin's availability GET /api/plugins reports
// to user.
func helmStatus(t *testing.T, ie *impersonationEnv, user string) plugin.Status {
	t.Helper()
	rec := ie.do(http.MethodGet, "/api/plugins", user, nil)
	expect(t, rec, http.StatusOK, "")
	for _, p := range decode[pluginCatalog](t, rec).Plugins {
		if p.ID == "helm" {
			return p.Status
		}
	}
	t.Fatalf("GET /api/plugins as %s lists no helm plugin", user)
	return plugin.Status{}
}

// With impersonation (§7.20), Detect runs on each user's view and its
// result is cached per identity: a user whose RBAC lets Helm's Detect
// list release Secrets does not make the plugin available to a user whose
// RBAC does not, in either order, and the gate of the plugin's routes
// follows the same per-identity result.
func TestDetectCachedPerIdentity(t *testing.T) {
	ie := newImpersonationEnv(t, helm.New())
	ie.rules["kubebench:alice"] = []string{"list secrets *"}
	ie.enable(t, map[string]any{"enabled": true})

	for _, step := range []struct {
		user      string
		available bool
	}{
		{"alice", true}, {"admin", false}, {"alice", true}, {"admin", false},
	} {
		if st := helmStatus(t, ie, step.user); st.Available != step.available {
			t.Fatalf("%s: helm status %+v, want available %v", step.user, st, step.available)
		}
	}
	expect(t, ie.do(http.MethodGet, "/api/plugins/helm/releases", "admin", nil), http.StatusServiceUnavailable, plugin.CodePluginUnavailable)
	// Alice passes the Detect gate; the plugin, never started here, then
	// answers that it is not ready.
	expect(t, ie.do(http.MethodGet, "/api/plugins/helm/releases", "alice", nil), http.StatusServiceUnavailable, plugin.CodeInternal)

	// Each identity's Detect ran on its own view, never on the stored
	// credential.
	for _, user := range []string{"kubebench:alice", "kubebench:admin"} {
		if !listed(ie.view(user), "secrets") {
			t.Fatalf("Detect never listed Secrets as %s", user)
		}
	}
	if listed(ie.cs, "secrets") {
		t.Fatal("Detect listed Secrets with the stored credential")
	}
}
