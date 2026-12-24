package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kubebench/internal/kube"
	"kubebench/internal/kube/kubetest"
	"kubebench/internal/plugin"
	accessplugin "kubebench/internal/plugins/access"
	"kubebench/internal/plugins/argocd"
	"kubebench/internal/plugins/helm"
	"kubebench/internal/plugins/notes"
	"kubebench/internal/plugins/security"
	"kubebench/internal/plugins/storage"
)

// available is a plugin whose Detect always answers available, so that
// requests reach its handlers on the fake cluster.
type available struct{ plugin.Plugin }

func (available) Detect(context.Context, *kube.Runtime) plugin.Status {
	return plugin.Status{Available: true}
}

// raw sends body as it is, with contentType unless that is empty.
func (e *testEnv) raw(method, target, user, contentType, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: e.tokens[user]})
	if u, err := e.store.UserBySession(context.Background(), e.tokens[user]); err == nil && u.ActiveClusterID != nil {
		req.Header.Set("X-KubeBench-Cluster", fmt.Sprint(*u.ActiveClusterID))
	}
	return e.serve(req)
}

// expectReason checks status, code and reason of an error response.
func expectReason(t *testing.T, what string, rec *httptest.ResponseRecorder, status int, code, reasonCode string) plugin.ErrorBody {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("%s: status = %d, want %d; body %s", what, rec.Code, status, rec.Body.String())
	}
	body := decode[plugin.ErrorBody](t, rec)
	if body.Code != code || body.Reason != reasonCode {
		t.Fatalf("%s: error = %s, want code %q reason %q", what, rec.Body.String(), code, reasonCode)
	}
	return body
}

// requestEnv is a test env with every built-in plugin that reads a JSON
// body, each reported available.
func requestEnv(t *testing.T) *testEnv {
	t.Helper()
	h := helm.New()
	if err := plugin.StartAll(context.Background(), t.TempDir(), []plugin.Plugin{h}); err != nil {
		t.Fatal(err)
	}
	return newTestEnv(t, nil,
		available{h}, available{&argocd.Plugin{}}, available{&notes.Plugin{}}, available{accessplugin.New()},
		available{security.New()}, available{&storage.Plugin{}})
}

// jsonRoute is a route that reads a JSON body, with a user allowed to
// call it.
type jsonRoute struct {
	method, path, user string
	// optional: an empty body is no request at all, not an error.
	optional bool
}

var jsonRoutes = []jsonRoute{
	{http.MethodPost, "/api/users", "admin", false},
	{http.MethodPatch, "/api/auth/me", "alice", false},
	{http.MethodPost, "/api/namespaces", "alice", false},
	{http.MethodPost, "/api/pods/bulk-delete", "alice", false},
	{http.MethodPost, "/api/plugins/helm/charts/oci/values", "alice", false},
	{http.MethodPost, "/api/plugins/argocd/applications/argocd/web/sync", "alice", true},
	{http.MethodPost, "/api/plugins/notes/notes/personal", "alice", false},
	{http.MethodPost, "/api/plugins/access/review", "alice", false},
	{http.MethodPost, "/api/plugins/security/accept", "alice", false},
	{http.MethodPost, "/api/plugins/security/scan", "alice", true},
	{http.MethodPost, "/api/plugins/storage/pvcs", "alice", false},
}

// One malformed body gets one answer, whichever core route or plugin
// reads it: the same status, code and reason.
func TestMalformedBodiesGetOneAnswer(t *testing.T) {
	e := requestEnv(t)
	huge := `{"x":"` + strings.Repeat("a", 9<<20) + `"}`
	for _, rt := range jsonRoutes {
		name := rt.method + " " + rt.path
		expectReason(t, name+" text/plain", e.raw(rt.method, rt.path, rt.user, "text/plain", `{}`),
			http.StatusUnsupportedMediaType, plugin.CodeBadRequest, "request.json_required")
		expectReason(t, name+" without Content-Type", e.raw(rt.method, rt.path, rt.user, "", `{}`),
			http.StatusUnsupportedMediaType, plugin.CodeBadRequest, "request.json_required")
		expectReason(t, name+" form", e.raw(rt.method, rt.path, rt.user, "application/x-www-form-urlencoded", `a=b`),
			http.StatusUnsupportedMediaType, plugin.CodeBadRequest, "request.json_required")
		expectReason(t, name+" unknown field", e.raw(rt.method, rt.path, rt.user, "application/json", `{"noSuchField":1}`),
			http.StatusBadRequest, plugin.CodeBadRequest, "request.invalid_json")
		expectReason(t, name+" syntax", e.raw(rt.method, rt.path, rt.user, "application/json; charset=utf-8", `{"a":`),
			http.StatusBadRequest, plugin.CodeBadRequest, "request.invalid_json")
		expectReason(t, name+" trailing data", e.raw(rt.method, rt.path, rt.user, "application/json", `{} {}`),
			http.StatusBadRequest, plugin.CodeBadRequest, "request.trailing_data")
		body := expectReason(t, name+" too large", e.raw(rt.method, rt.path, rt.user, "application/json", huge),
			http.StatusRequestEntityTooLarge, plugin.CodeBadRequest, "request.too_large")
		if size, _ := body.Params["size"].(string); !strings.HasSuffix(size, "iB") {
			t.Fatalf("%s: too large params = %v", name, body.Params)
		}
		if !rt.optional {
			for _, empty := range []string{"", " \n", "null"} {
				expectReason(t, name+" empty "+empty, e.raw(rt.method, rt.path, rt.user, "application/json", empty),
					http.StatusBadRequest, plugin.CodeBadRequest, "request.body_required")
			}
		}
	}
}

// The edit route reads its larger body with the same reader.
func TestMalformedEditBodies(t *testing.T) {
	cm := kubetest.Object("v1", "ConfigMap", "shop", "cm1", map[string]any{"data": map[string]any{"a": "1"}})
	e, _ := editingEnv(t, cm)
	const target = "/api/resource/edit?apiVersion=v1&kind=ConfigMap&ns=shop&name=cm1"
	expectReason(t, "text/plain", e.raw(http.MethodPost, target, "alice", "text/plain", `{}`),
		http.StatusUnsupportedMediaType, plugin.CodeBadRequest, "request.json_required")
	expectReason(t, "unknown field", e.raw(http.MethodPost, target, "alice", "application/json", `{"original":"","edit":""}`),
		http.StatusBadRequest, plugin.CodeBadRequest, "request.invalid_json")
	body := expectReason(t, "too large", e.raw(http.MethodPost, target, "alice", "application/json", `{"edited":"`+strings.Repeat("a", 2*maxManifestBytes)+`"}`),
		http.StatusRequestEntityTooLarge, plugin.CodeBadRequest, "request.too_large")
	if body.Params["size"] != plugin.SizeText(2*maxManifestBytes) {
		t.Fatalf("too large params = %v", body.Params)
	}
}

// One malformed boolean or query string gets one answer too.
func TestMalformedQueriesGetOneAnswer(t *testing.T) {
	e := requestEnv(t)
	for _, tc := range []struct {
		method, path, field string
	}{
		{http.MethodDelete, "/api/pods?ns=default&name=web-1&force=1", "force"},
		{http.MethodGet, "/api/logs?ns=default&name=web-1&previous=yes", "previous"},
		{http.MethodGet, "/api/logs/stream?ns=default&pod=web-1&previous=t", "previous"},
		{http.MethodPost, "/api/nodes/cordon?name=n1&unschedulable=TRUE", "unschedulable"},
		{http.MethodPost, "/api/proxy/ingresses/default/web?default=1", "default"},
		{http.MethodGet, "/api/plugins/access/graph?system=1", "system"},
		{http.MethodPost, "/api/plugins/argocd/applications/argocd/web/refresh?hard=1", "hard"},
		{http.MethodDelete, "/api/plugins/argocd/applications/argocd/web?cascade=true&cascade=false", "cascade"},
		{http.MethodDelete, "/api/plugins/helm/releases/shop/web?keepHistory=1", "keepHistory"},
	} {
		body := expectReason(t, tc.method+" "+tc.path, e.raw(tc.method, tc.path, "alice", "", ""),
			http.StatusBadRequest, plugin.CodeBadRequest, "field.boolean")
		if body.Params["field"] != tc.field {
			t.Fatalf("%s %s: params = %v", tc.method, tc.path, body.Params)
		}
	}
	for _, path := range []string{
		"/api/deployments?ns=de%zzfault",
		"/api/plugins/access/graph?namespace=a;b",
		"/api/plugins/notes/notes?q=%",
	} {
		expectReason(t, "GET "+path, e.raw(http.MethodGet, path, "alice", "", ""),
			http.StatusBadRequest, plugin.CodeBadRequest, "request.invalid_query")
	}
	if m := e.mutations(); len(m) != 0 {
		t.Fatalf("malformed requests reached the cluster: %v", m)
	}
}
