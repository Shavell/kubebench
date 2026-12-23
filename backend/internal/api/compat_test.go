package api

import (
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"kubebench/internal/plugin"
	"kubebench/internal/reason"
	"kubebench/internal/store"
)

// The names docs/compatibility.md freezes for 1.0 are kept in
// testdata/compat: routes with their access levels, audit actions, error
// codes and reason codes. A name that disappears from the code fails these
// tests, because scripts, log pipelines and translations depend on it; a
// new one fails them too, until it is added, so that every name the server
// uses is on the list. The lists include the names of experimental routes,
// which may change (the document says which). After a deliberate change,
// run `make contract-update`, which runs
//
//	go test ./internal/api -run TestCompatibility -update-compat
//
// and refuses to drop a route or code that the CHANGELOG's Unreleased
// "### Removed" section does not name.
var updateCompat = flag.Bool("update-compat", false, "rewrite testdata/compat from the code")

// TestCompatibilityRoutes records every route, built-in plugins included,
// with its access level and its dry-run and global flags.
// TestRouteTableMatchesAPIDocs checks the same table against docs/api.md;
// this list also catches a route that goes from both.
func TestCompatibilityRoutes(t *testing.T) {
	e := allPluginsEnv(t)
	var got []string
	for _, rt := range e.srv.routeTable {
		entry := []string{rt.method, rt.path, accessNames[rt.level]}
		if rt.dryRun {
			entry = append(entry, "dry-run")
		}
		if rt.global {
			entry = append(entry, "global")
		}
		got = append(got, strings.Join(entry, " "))
	}
	if len(got) < 50 {
		t.Fatalf("only %d routes", len(got))
	}
	compareSnapshot(t, "routes.txt", got, routeKey)
}

// The key of a snapshot entry names what a client depends on; the rest of
// the entry describes it. Dropping a key is a removal, changing the rest
// is not.
var (
	// "GET /api/x read dry-run" → "GET /api/x".
	routeKey = func(entry string) string {
		fields := strings.Fields(entry)
		return strings.Join(fields[:min(2, len(fields))], " ")
	}
	// "GET /api/x -> GET /api/x" → "GET /api/x" (the route), "sign-in -> auth.signin" → "sign-in".
	auditKey = func(entry string) string { key, _, _ := strings.Cut(entry, " -> "); return key }
	// "cluster.read_only cluster" → "cluster.read_only".
	firstWord = func(entry string) string { return strings.Fields(entry)[0] }
)

// TestCompatibilityAuditActions records the audit action of every audited
// route as the router writes it: each route is called by a user it
// refuses (refused attempts are audited like the others), and the row
// names the action. The handler-written sign-in and password rows are
// added the same way.
func TestCompatibilityAuditActions(t *testing.T) {
	e := allPluginsEnv(t)
	lastID := int64(0)
	newAction := func(what string) string {
		t.Helper()
		rows, err := e.store.ListAudit(t.Context(), store.AuditQuery{Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) == 0 || rows[0].ID <= lastID {
			t.Fatalf("%s wrote no audit row", what)
		}
		lastID = rows[0].ID
		return rows[0].Action
	}

	var got []string
	for _, rt := range e.srv.routeTable {
		if !audited(rt.level, rt.method) {
			continue
		}
		user, code := "bob", plugin.CodeForbiddenRole
		if rt.level == accessAdmin {
			user, code = "alice", plugin.CodeAdminRequired
		}
		pattern := rt.method + " " + rt.path
		expect(t, e.do(rt.method, routeTarget(rt.path), user, nil), http.StatusForbidden, code)
		got = append(got, pattern+" -> "+newAction(pattern))
	}
	if len(got) < 50 {
		t.Fatalf("only %d audited routes", len(got))
	}

	expect(t, e.do(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "alice", "password": "wrong-password"}),
		http.StatusUnauthorized, plugin.CodeUnauthenticated)
	got = append(got, "sign-in -> "+newAction("a sign-in"))
	expect(t, e.do(http.MethodPost, "/api/auth/password", "alice", map[string]string{"currentPassword": "wrong-password", "newPassword": "another-password"}),
		http.StatusForbidden, plugin.CodeForbidden)
	got = append(got, "password change -> "+newAction("a password change"))

	compareSnapshot(t, "audit-actions.txt", got, auditKey)
}

// TestCompatibilityErrorCodes records the §3.3 error codes
// (plugin.Code* in internal/plugin/respond.go).
func TestCompatibilityErrorCodes(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "plugin", "respond.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		for i, name := range spec.Names {
			if !strings.HasPrefix(name.Name, "Code") || i >= len(spec.Values) {
				continue
			}
			if lit, ok := spec.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, value)
			}
		}
		return true
	})
	if len(got) < 10 {
		t.Fatalf("read only %d error codes from respond.go", len(got))
	}
	compareSnapshot(t, "error-codes.txt", got, firstWord)
}

// TestCompatibilityReasons records every reason code the binary defines
// (plugins included) with the parameters its English text uses.
func TestCompatibilityReasons(t *testing.T) {
	var got []string
	for code, english := range reason.Catalog() {
		params := slices.Sorted(slices.Values(reason.Placeholders(english)))
		got = append(got, strings.TrimSpace(code+" "+strings.Join(slices.Compact(params), " ")))
	}
	compareSnapshot(t, "reasons.txt", got, firstWord)
}

// compareSnapshot compares got with testdata/compat/<name>, one entry per
// line ('#' starts a comment), or rewrites the file with -update-compat.
// The rewrite refuses to drop an entry whose key (see routeKey) is gone
// unless the CHANGELOG lists that key as removed (removedInChangelog).
func compareSnapshot(t *testing.T, name string, got []string, key func(string) string) {
	t.Helper()
	path := filepath.Join("testdata", "compat", name)
	slices.Sort(got)
	got = slices.Compact(got)
	want, err := readCompatSnapshot(path)
	if err != nil && !(*updateCompat && os.IsNotExist(err)) {
		t.Fatalf("%v (create it with make contract-update)", err)
	}
	if *updateCompat {
		changelog, err := os.ReadFile(filepath.Join("..", "..", "..", "CHANGELOG.md"))
		if err != nil {
			t.Fatal(err)
		}
		documented := removedInChangelog(string(changelog))
		for _, k := range droppedKeys(want, got, key) {
			if !documented[k] {
				t.Errorf("%s: %q is gone. Removing it breaks clients (docs/compatibility.md): name it as `%s` under "+
					"\"### Removed\" in the CHANGELOG's [Unreleased] section, then run make contract-update again", path, k, k)
			}
		}
		if t.Failed() {
			return
		}
		header := "# Frozen for 1.0 (docs/compatibility.md). Generated by\n" +
			"# make contract-update\n"
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(header+strings.Join(got, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("%s: %q is gone. Keep it (an audit action can be pinned in auditActions); only a name of an experimental "+
				"route, or one deprecated before (docs/compatibility.md), may go, named under \"### Removed\" in the CHANGELOG: "+
				"then update the file with make contract-update", path, w)
		}
	}
	for _, g := range got {
		if !slices.Contains(want, g) {
			t.Errorf("%s: %q is new; add it with make contract-update", path, g)
		}
	}
}

// readCompatSnapshot reads the entries of a snapshot file.
func readCompatSnapshot(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var entries []string
	for _, line := range strings.Split(string(data), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			entries = append(entries, line)
		}
	}
	return entries, nil
}

// droppedKeys returns the keys of the entries of want that no entry of got
// has: what a client could depend on and the code no longer has.
func droppedKeys(want, got []string, key func(string) string) []string {
	kept := map[string]bool{}
	for _, g := range got {
		kept[key(g)] = true
	}
	var dropped []string
	for _, w := range want {
		if k := key(w); !kept[k] && !slices.Contains(dropped, k) {
			dropped = append(dropped, k)
		}
	}
	return dropped
}

var backquoted = regexp.MustCompile("`([^`]+)`")

// removedInChangelog returns the backquoted names of the "### Removed"
// section of the CHANGELOG's [Unreleased] release, whitespace collapsed (a
// name may wrap). A removal is announced in the release that makes it.
func removedInChangelog(changelog string) map[string]bool {
	names := map[string]bool{}
	unreleased, removed := false, false
	var section strings.Builder
	for _, line := range strings.Split(changelog, "\n") {
		switch {
		case strings.HasPrefix(line, "## "):
			unreleased = strings.HasPrefix(line, "## [Unreleased]")
			removed = false
			continue
		case strings.HasPrefix(line, "### "):
			removed = unreleased && strings.TrimSpace(line) == "### Removed"
			continue
		}
		if removed {
			section.WriteString(line + "\n")
		}
	}
	for _, m := range backquoted.FindAllStringSubmatch(section.String(), -1) {
		names[strings.Join(strings.Fields(m[1]), " ")] = true
	}
	return names
}

// make contract-update drops an entry only when its key is gone and the
// Unreleased "### Removed" section names it; a changed entry whose key
// stays (a new access level, other parameters) is not a removal.
func TestCompatibilitySnapshotRemovals(t *testing.T) {
	want := []string{"GET /api/a read", "POST /api/b write dry-run", "DELETE /api/c admin"}
	got := []string{"GET /api/a write", "DELETE /api/d admin"}
	if d := droppedKeys(want, got, routeKey); !slices.Equal(d, []string{"POST /api/b", "DELETE /api/c"}) {
		t.Fatalf("droppedKeys = %q", d)
	}
	if d := droppedKeys([]string{"cluster.read_only cluster", "x.y"}, []string{"cluster.read_only name"}, firstWord); !slices.Equal(d, []string{"x.y"}) {
		t.Fatalf("droppedKeys = %q", d)
	}
	if d := droppedKeys([]string{"sign-in -> auth.signin"}, []string{"sign-in -> auth.signin"}, auditKey); len(d) != 0 {
		t.Fatalf("droppedKeys = %q", d)
	}

	changelog := "# Changelog\n\n## [Unreleased]\n\n### Added\n\n- `GET /api/new`.\n\n### Removed\n\n" +
		"- API: `POST\n  /api/b` and the reason `x.y`.\n\n### Fixed\n\n- `DELETE /api/fixed`.\n\n" +
		"## [0.13.0] - 2026-12-01\n\n### Removed\n\n- `DELETE /api/c`.\n"
	names := removedInChangelog(changelog)
	for _, name := range []string{"POST /api/b", "x.y"} {
		if !names[name] {
			t.Errorf("%q is not named as removed in %v", name, names)
		}
	}
	for _, name := range []string{"GET /api/new", "DELETE /api/fixed", "DELETE /api/c"} {
		if names[name] {
			t.Errorf("%q counts as removed, but it is not under Unreleased > Removed", name)
		}
	}
}
