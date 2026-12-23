package api

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"kubebench/internal/plugin"
	_ "kubebench/internal/plugins/all" // TestRouteAccessTable mounts every built-in plugin
	"kubebench/internal/store"
)

func TestPermissionMatrix(t *testing.T) {
	e := newTestEnv(t, nil)
	for _, tc := range []struct {
		user, method, target string
		status               int
		code                 string
	}{
		// Reads: any role on the cluster.
		{"bob", http.MethodGet, "/api/pods?ns=default", http.StatusOK, ""},
		{"alice", http.MethodGet, "/api/deployments", http.StatusOK, ""},
		{"admin", http.MethodGet, "/api/namespaces", http.StatusOK, ""},
		// Writes and exec: operator or admin.
		{"bob", http.MethodDelete, "/api/pods?ns=default&name=web-1", http.StatusForbidden, plugin.CodeForbiddenRole},
		{"bob", http.MethodPost, "/api/deployments/scale?ns=default&name=web&replicas=5", http.StatusForbidden, plugin.CodeForbiddenRole},
		{"bob", http.MethodPost, "/api/deployments/restart?ns=default&name=web", http.StatusForbidden, plugin.CodeForbiddenRole},
		{"bob", http.MethodPost, "/api/exec?ns=default&pod=web-1&cmd=id", http.StatusForbidden, plugin.CodeForbiddenRole},
		// Admin routes: global admins only, whatever the cluster role.
		{"alice", http.MethodGet, "/api/users", http.StatusForbidden, plugin.CodeAdminRequired},
		{"bob", http.MethodGet, "/api/audit", http.StatusForbidden, plugin.CodeAdminRequired},
		{"alice", http.MethodPatch, "/api/clusters/1", http.StatusForbidden, plugin.CodeAdminRequired},
		{"alice", http.MethodPut, "/api/plugins/argocd", http.StatusForbidden, plugin.CodeAdminRequired},
		{"admin", http.MethodGet, "/api/users", http.StatusOK, ""},
		// Sessions.
		{"", http.MethodGet, "/api/pods", http.StatusUnauthorized, plugin.CodeUnauthenticated},
		{"", http.MethodGet, "/api/info", http.StatusUnauthorized, plugin.CodeUnauthenticated},
	} {
		t.Run(tc.user+" "+tc.method+" "+tc.target, func(t *testing.T) {
			expect(t, e.do(tc.method, tc.target, tc.user, nil), tc.status, tc.code)
		})
	}
	// The denials above were decided before any Kubernetes request.
	if m := e.mutations(); len(m) != 0 {
		t.Fatalf("denied requests reached the cluster: %v", m)
	}

	expect(t, e.do(http.MethodPost, "/api/deployments/scale?ns=default&name=web&replicas=5", "alice", nil), http.StatusOK, "")
	expect(t, e.do(http.MethodDelete, "/api/pods?ns=default&name=web-1", "alice", nil), http.StatusOK, "")
	expect(t, e.do(http.MethodPost, "/api/deployments/restart?ns=default&name=web", "admin", nil), http.StatusOK, "")
	if got := e.replicas(); got != 5 {
		t.Fatalf("operator scale: replicas = %d", got)
	}
	if n := len(e.mutations()); n != 3 {
		t.Fatalf("allowed mutations reached the cluster %d times, want 3", n)
	}
}

func TestReadOnlyClusterRefusesEveryone(t *testing.T) {
	e := newTestEnv(t, nil)
	expect(t, e.do(http.MethodPatch, "/api/clusters/1", "admin", map[string]any{"readOnly": true}), http.StatusOK, "")

	for _, user := range []string{"admin", "alice", "bob"} {
		expect(t, e.do(http.MethodDelete, "/api/pods?ns=default&name=web-1", user, nil), http.StatusForbidden, plugin.CodeClusterReadOnly)
		expect(t, e.do(http.MethodPost, "/api/deployments/scale?ns=default&name=web&replicas=0", user, nil), http.StatusForbidden, plugin.CodeClusterReadOnly)
		expect(t, e.do(http.MethodPost, "/api/exec?ns=default&pod=web-1&cmd=id", user, nil), http.StatusForbidden, plugin.CodeClusterReadOnly)
		expect(t, e.do(http.MethodGet, "/api/pods", user, nil), http.StatusOK, "")
	}
	if m := e.mutations(); len(m) != 0 || e.replicas() != 2 {
		t.Fatalf("a read-only cluster was changed: %v", m)
	}
	// Admin routes manage KubeBench itself and stay available.
	expect(t, e.do(http.MethodPatch, "/api/clusters/1", "admin", map[string]any{"readOnly": false}), http.StatusOK, "")
	expect(t, e.do(http.MethodDelete, "/api/pods?ns=default&name=web-1", "alice", nil), http.StatusOK, "")
}

func TestPasswordChangeRequiredGating(t *testing.T) {
	e := newTestEnv(t, nil)
	if err := e.store.SetMustChangePassword(e.users["alice"], true); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/api/pods", "/api/nodes", "/api/k8s/api/v1/namespaces"} {
		expect(t, e.do(http.MethodGet, target, "alice", nil), http.StatusForbidden, plugin.CodePasswordChangeRequired)
	}
	expect(t, e.do(http.MethodDelete, "/api/pods?ns=default&name=web-1", "alice", nil), http.StatusForbidden, plugin.CodePasswordChangeRequired)
	// /api/auth/* and /api/info stay open, so the app can ask for a new password.
	info := decode[map[string]any](t, e.do(http.MethodGet, "/api/info", "alice", nil))
	if info["mustChangePassword"] != true {
		t.Fatalf("info = %v", info)
	}
	expect(t, e.do(http.MethodGet, "/api/auth/me", "alice", nil), http.StatusOK, "")
	expect(t, e.do(http.MethodPost, "/api/auth/password", "alice",
		map[string]string{"currentPassword": testPassword, "newPassword": "a-brand-new-one"}), http.StatusOK, "")
	expect(t, e.do(http.MethodGet, "/api/pods", "alice", nil), http.StatusOK, "")

	// Admins are gated too.
	if err := e.store.SetMustChangePassword(e.users["admin"], true); err != nil {
		t.Fatal(err)
	}
	expect(t, e.do(http.MethodGet, "/api/users", "admin", nil), http.StatusForbidden, plugin.CodePasswordChangeRequired)
}

func TestSessionErrors(t *testing.T) {
	e := newTestEnv(t, nil)
	e.tokens["ghost"] = "no-such-session"
	expect(t, e.do(http.MethodGet, "/api/pods", "ghost", nil), http.StatusUnauthorized, plugin.CodeSessionExpired)
	expect(t, e.do(http.MethodPost, "/api/auth/logout", "bob", nil), http.StatusOK, "")
	expect(t, e.do(http.MethodGet, "/api/pods", "bob", nil), http.StatusUnauthorized, plugin.CodeSessionExpired)
}

func TestActiveClusterProblems(t *testing.T) {
	e := newTestEnv(t, nil)
	// Assignment revoked after activation: requests refuse rather than
	// switching to another cluster behind the UI's back.
	if err := e.store.SetAssignments(e.users["alice"], nil); err != nil {
		t.Fatal(err)
	}
	expect(t, e.do(http.MethodGet, "/api/pods", "alice", nil), http.StatusConflict, plugin.CodeNoCluster)
	expect(t, e.do(http.MethodDelete, "/api/pods?ns=default&name=web-1", "alice", nil), http.StatusConflict, plugin.CodeNoCluster)

	e.addUser("carol", store.RoleUser, "")
	if err := e.store.SetAssignments(e.users["carol"], nil); err != nil {
		t.Fatal(err)
	}
	expect(t, e.do(http.MethodGet, "/api/pods", "carol", nil), http.StatusConflict, plugin.CodeNoCluster)
	if len(e.mutations()) != 0 {
		t.Fatal("a request without a usable cluster reached Kubernetes")
	}
}

func TestUnknownAPIRoutesAnswerJSON(t *testing.T) {
	e := newTestEnv(t, nil)
	expect(t, e.do(http.MethodGet, "/api/nope", "admin", nil), http.StatusNotFound, plugin.CodeNotFound)
	rec := e.do(http.MethodPut, "/api/pods", "admin", nil)
	expect(t, rec, http.StatusMethodNotAllowed, plugin.CodeBadRequest)
	if allow := rec.Header().Get("Allow"); allow != "GET, DELETE" {
		t.Fatalf("Allow = %q", allow)
	}
}

func TestSPAServesOtherPaths(t *testing.T) {
	e := newTestEnv(t, nil)
	spa := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("app")) })
	e.handler = e.srv.Handler(spa)
	if rec := e.do(http.MethodGet, "/workloads/pods", "", nil); rec.Code != http.StatusOK || rec.Body.String() != "app" {
		t.Fatalf("SPA path: %d %s", rec.Code, rec.Body.String())
	}
	expect(t, e.do(http.MethodGet, "/api/nope", "admin", nil), http.StatusNotFound, plugin.CodeNotFound)
	expect(t, e.do(http.MethodGet, "/healthz", "", nil), http.StatusOK, "")
}

// accessNames are the names docs/api.md uses for the access levels.
var accessNames = map[access]string{
	accessPublic: "public", accessAuthed: "authed", accessRead: "read",
	accessWrite: "write", accessExec: "exec", accessAdmin: "admin",
	accessContribute: "contribute", accessBrowse: "browse",
}

// nonMutatingLevels lists the routes that take a method other than GET
// and still do not require write, exec or admin access, with the level
// they are registered at and why that is enough. Every other POST, PUT,
// PATCH or DELETE route must be write, exec or admin, so that a route
// added at read level by mistake fails TestRouteAccessTable. A row whose
// route is gone or now needs more fails it too.
var nonMutatingLevels = map[string]access{
	// Sign-in and the caller's own account and session.
	"POST /api/auth/login":    accessPublic,
	"POST /api/auth/logout":   accessAuthed,
	"POST /api/auth/password": accessAuthed,
	"PATCH /api/auth/me":      accessAuthed, // lastSeenVersion only
	// The caller's own active cluster; the assignment is checked there.
	"POST /api/clusters/activate": accessAuthed,
	// Access reviews ask Kubernetes and change nothing.
	"POST /api/access/review":         accessRead,
	"POST /api/plugins/access/review": accessRead,
	// Service browser sessions: opening one needs browse (operator or
	// admin, allowed on read-only clusters); closing or proxying one
	// needs only the session that opened it or the grant's token.
	"POST /api/proxy/services/{ns}/{name}/{port}": accessBrowse,
	"POST /api/proxy/pods/{ns}/{name}/{port}":     accessBrowse,
	"POST /api/proxy/ingresses/{ns}/{name}":       accessBrowse,
	"POST /api/proxy/routes/{ns}/{name}":          accessBrowse,
	"DELETE /api/proxy/sessions/{token}":          accessAuthed,
	"POST /proxy/{token}/{path...}":               accessPublic,
	"PUT /proxy/{token}/{path...}":                accessPublic,
	"PATCH /proxy/{token}/{path...}":              accessPublic,
	"DELETE /proxy/{token}/{path...}":             accessPublic,
	"OPTIONS /proxy/{token}/{path...}":            accessPublic,
	// Personal notes are the caller's own KubeBench data; shared notes
	// need contribute (operator or admin).
	"POST /api/plugins/notes/notes/personal":         accessRead,
	"PUT /api/plugins/notes/notes/personal/{id}":     accessRead,
	"PUT /api/plugins/notes/notes/personal/{id}/pin": accessRead,
	"DELETE /api/plugins/notes/notes/personal/{id}":  accessRead,
	"POST /api/plugins/notes/notes/shared":           accessContribute,
	"PUT /api/plugins/notes/notes/shared/{id}":       accessContribute,
	"PUT /api/plugins/notes/notes/shared/{id}/pin":   accessContribute,
	"DELETE /api/plugins/notes/notes/shared/{id}":    accessContribute,
	// A scan only reads the cluster; the report is the caller's own.
	"POST /api/plugins/security/scan": accessRead,
}

// routeTarget fills a route path's wildcards with placeholder values.
func routeTarget(path string) string {
	return wildcardPattern.ReplaceAllStringFunc(path, func(w string) string {
		if strings.HasSuffix(w, "...}") {
			return "x/y"
		}
		return "x"
	})
}

var wildcardPattern = regexp.MustCompile(`\{[^}]+\}`)

// allPluginsEnv is a test server with every built-in plugin mounted and
// enabled.
func allPluginsEnv(t *testing.T) *testEnv {
	t.Helper()
	plugins := plugin.All()
	if len(plugins) == 0 {
		t.Fatal("no built-in plugins registered")
	}
	e := newTestEnv(t, nil, plugins...)
	for _, p := range plugins {
		if err := e.store.SetPluginEnabled(p.Manifest().ID, true); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

// Every route that changes something requires write, exec or admin access
// unless nonMutatingLevels explains why not, and the router refuses those
// routes to viewers and non-admins before any Kubernetes request.
func TestRouteAccessTable(t *testing.T) {
	e := allPluginsEnv(t)
	seen := map[string]bool{}
	pluginRoutes := map[string]int{}
	for _, rt := range e.srv.routeTable {
		pattern := rt.method + " " + rt.path
		if seen[pattern] {
			t.Errorf("%s registered twice", pattern)
		}
		seen[pattern] = true
		if rt.plugin != "" {
			pluginRoutes[rt.plugin]++
		}
		if rt.method == http.MethodGet || rt.method == http.MethodHead {
			continue
		}
		switch rt.level {
		case accessWrite, accessExec, accessAdmin:
			if want, ok := nonMutatingLevels[pattern]; ok {
				t.Errorf("%s is %s now; remove its nonMutatingLevels row (%s)", pattern, accessNames[rt.level], accessNames[want])
			}
		default:
			want, ok := nonMutatingLevels[pattern]
			if !ok {
				t.Errorf("%s changes state at %s access: make it write, exec or admin, or explain it in nonMutatingLevels", pattern, accessNames[rt.level])
			} else if want != rt.level {
				t.Errorf("%s is %s, nonMutatingLevels says %s", pattern, accessNames[rt.level], accessNames[want])
			}
		}
	}
	for pattern := range nonMutatingLevels {
		if !seen[pattern] {
			t.Errorf("nonMutatingLevels names %s, which is not registered", pattern)
		}
	}
	// Only the routes of globalAdminRoutes skip the cluster gates, and
	// they are admin routes of a plugin.
	for _, rt := range e.srv.routeTable {
		pattern := rt.method + " " + rt.path
		switch {
		case rt.global != globalAdminRoutes[pattern]:
			t.Errorf("%s: global %v, globalAdminRoutes says %v", pattern, rt.global, globalAdminRoutes[pattern])
		case rt.global && (rt.level != accessAdmin || rt.plugin == ""):
			t.Errorf("%s is global at %s access (plugin %q)", pattern, accessNames[rt.level], rt.plugin)
		}
	}
	for pattern := range globalAdminRoutes {
		if !seen[pattern] {
			t.Errorf("globalAdminRoutes names %s, which is not registered", pattern)
		}
	}
	for _, p := range plugin.All() {
		if pluginRoutes[p.Manifest().ID] == 0 {
			t.Errorf("plugin %s registered no routes", p.Manifest().ID)
		}
	}

	checked := 0
	for _, rt := range e.srv.routeTable {
		var user, code string
		switch rt.level {
		case accessWrite, accessExec, accessContribute, accessBrowse:
			user, code = "bob", plugin.CodeForbiddenRole
		case accessAdmin:
			user, code = "alice", plugin.CodeAdminRequired
		default:
			continue
		}
		target := routeTarget(rt.path)
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			rec := e.do(rt.method, target, user, nil)
			expect(t, rec, http.StatusForbidden, code)
		})
		checked++
	}
	if checked == 0 {
		t.Fatal("no route was checked")
	}
	if m := e.mutations(); len(m) != 0 {
		t.Fatalf("refused requests reached the cluster: %v", m)
	}
}

// docRoute is a route as a table row of docs/api.md lists it.
type docRoute struct {
	level  string // "" when the table has no access column
	dryRun bool
	line   int
}

var (
	docPluginHeading = regexp.MustCompile("^### .*`(/api/plugins/[a-z0-9-]+)`")
	docMethods       = regexp.MustCompile(`^[A-Z]+(, [A-Z]+)*$`)
)

// apiDocRoutes reads the route tables of docs/api.md: rows whose first
// cell lists methods and whose second cell is a backquoted path, relative
// to the plugin's prefix under a plugin's heading.
func apiDocRoutes(t *testing.T) map[string]docRoute {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "api.md"))
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]docRoute{}
	prefix := ""
	for i, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "#") {
			prefix = ""
			if m := docPluginHeading.FindStringSubmatch(line); m != nil {
				prefix = m[1]
			}
			continue
		}
		cells := strings.Split(line, "|")
		if len(cells) < 4 || strings.TrimSpace(cells[0]) != "" {
			continue
		}
		methods := strings.TrimSpace(cells[1])
		path := strings.Trim(strings.TrimSpace(cells[2]), "`")
		if !docMethods.MatchString(methods) || !strings.HasPrefix(path, "/") {
			continue
		}
		path = prefix + path
		var r docRoute
		r.line = i + 1
		words := strings.FieldsFunc(strings.ReplaceAll(cells[3], "*", ""), func(c rune) bool { return c == ',' || c == ' ' || c == '(' })
		for _, name := range accessNames {
			if len(words) > 0 && words[0] == name {
				r.level = name
				r.dryRun = slices.Contains(words, "dry-run")
			}
		}
		list := strings.Split(methods, ", ")
		for _, method := range list {
			// A GET route serves HEAD as well.
			if method == http.MethodHead && slices.Contains(list, http.MethodGet) {
				continue
			}
			routes[method+" "+path] = r
		}
	}
	return routes
}

// docs/api.md lists every registered route, with its access level where
// the table has an access column, and nothing else.
func TestRouteTableMatchesAPIDocs(t *testing.T) {
	e := allPluginsEnv(t)
	docs := apiDocRoutes(t)
	if len(docs) < 50 {
		t.Fatalf("read only %d routes from docs/api.md", len(docs))
	}
	registered := map[string]bool{}
	for _, rt := range e.srv.routeTable {
		pattern := rt.method + " " + rt.path
		registered[pattern] = true
		doc, ok := docs[pattern]
		if !ok {
			t.Errorf("%s (%s) is not in docs/api.md", pattern, accessNames[rt.level])
			continue
		}
		if doc.level == "" {
			continue
		}
		if doc.level != accessNames[rt.level] || doc.dryRun != rt.dryRun {
			t.Errorf("docs/api.md:%d says %s is %s (dry run %v); it is registered as %s (dry run %v)",
				doc.line, pattern, doc.level, doc.dryRun, accessNames[rt.level], rt.dryRun)
		}
	}
	for pattern, doc := range docs {
		if !registered[pattern] {
			t.Errorf("docs/api.md:%d lists %s, which is not registered", doc.line, pattern)
		}
	}
}
