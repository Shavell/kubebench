package api

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/plugin"
	"kubebench/internal/plugins/helm"
	"kubebench/internal/store"
)

// globalAdminRoutes are the plugin routes about KubeBench's server-wide
// state (plugin.Global): a global admin reaches them whatever the active
// cluster is, its pin, role, read-only flag or the plugin's Detect.
var globalAdminRoutes = map[string]bool{
	"POST /api/plugins/helm/repos":          true,
	"DELETE /api/plugins/helm/repos/{name}": true,
	"POST /api/plugins/helm/repos/update":   true,
}

func startedHelmEnv(t *testing.T) *testEnv {
	t.Helper()
	p := helm.New()
	if err := plugin.StartAll(context.Background(), t.TempDir(), []plugin.Plugin{p}); err != nil {
		t.Fatal(err)
	}
	return newTestEnv(t, nil, p)
}

// The Helm repository admin routes do not depend on the caller's
// cluster: they work with no active cluster, on a read-only cluster, on a
// cluster where the plugin is unavailable and with any pin, and their
// audit rows name no cluster. They still need a global admin and the
// plugin enabled.
func TestHelmRepositoryRoutesAreGlobal(t *testing.T) {
	// reached runs the three routes as admin; each answers from its
	// handler: no repositories to update, no such repository, an invalid
	// URL.
	reached := func(t *testing.T, e *testEnv, user string) {
		t.Helper()
		expect(t, e.do(http.MethodPost, "/api/plugins/helm/repos/update", user, nil), http.StatusOK, "")
		if row := e.lastAudit(); row.Action != "POST /api/plugins/helm/repos/update" || row.Cluster != "" || row.Status != http.StatusOK {
			t.Fatalf("update row %+v", row)
		}
		expect(t, e.do(http.MethodDelete, "/api/plugins/helm/repos/nope", user, nil), http.StatusNotFound, plugin.CodeNotFound)
		expect(t, e.do(http.MethodPost, "/api/plugins/helm/repos", user, map[string]string{"name": "r", "url": "ftp://example.com"}),
			http.StatusBadRequest, plugin.CodeBadRequest)
		if row := e.lastAudit(); row.Target != "repo/r" || row.Cluster != "" {
			t.Fatalf("add row %+v", row)
		}
	}

	t.Run("read-only cluster", func(t *testing.T) {
		e := startedHelmEnv(t)
		readOnly := true
		if err := e.store.UpdateCluster(e.cluster, store.ClusterUpdate{ReadOnly: &readOnly}); err != nil {
			t.Fatal(err)
		}
		reached(t, e, "admin")
	})

	t.Run("plugin unavailable on the cluster", func(t *testing.T) {
		e := startedHelmEnv(t)
		e.cs.PrependReactor("list", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, errors.New("secrets are not served")
		})
		expect(t, e.do(http.MethodGet, "/api/plugins/helm/releases", "admin", nil), http.StatusServiceUnavailable, plugin.CodePluginUnavailable)
		reached(t, e, "admin")
	})

	t.Run("no active cluster", func(t *testing.T) {
		e := startedHelmEnv(t)
		if _, err := e.store.DeleteClusterAndMappings(e.cluster); err != nil {
			t.Fatal(err)
		}
		expect(t, e.do(http.MethodGet, "/api/plugins/helm/repos", "admin", nil), http.StatusConflict, plugin.CodeNoCluster)
		reached(t, e, "admin")
	})

	t.Run("pin of another cluster", func(t *testing.T) {
		e := startedHelmEnv(t)
		req := e.request(http.MethodPost, "/api/plugins/helm/repos/update", "admin", nil)
		req.Header.Set("X-KubeBench-Cluster", "424242")
		expect(t, e.serve(req), http.StatusOK, "")
	})

	t.Run("still gated", func(t *testing.T) {
		e := startedHelmEnv(t)
		for _, user := range []string{"alice", "bob"} {
			expect(t, e.do(http.MethodPost, "/api/plugins/helm/repos/update", user, nil), http.StatusForbidden, plugin.CodeAdminRequired)
		}
		if err := e.store.SetPluginEnabled("helm", false); err != nil {
			t.Fatal(err)
		}
		expect(t, e.do(http.MethodPost, "/api/plugins/helm/repos/update", "admin", nil), http.StatusNotFound, plugin.CodePluginDisabled)
		if m := e.mutations(); len(m) != 0 {
			t.Fatalf("refused requests reached the cluster: %v", m)
		}
	})
}
