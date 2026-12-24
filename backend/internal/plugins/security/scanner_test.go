package security

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/runtime"

	"kubebench/internal/plugin"
	"kubebench/internal/store"
)

// A report built with a user's access (impersonation) is kept for
// userScanTTL. After that the user has no last scan again, and the routes
// that need one say so.
func TestUserScanExpires(t *testing.T) {
	e := newImpersonatingEnv(t, map[string][]runtime.Object{"bob": lab()})
	e.as("bob", store.ClusterRoleOperator)
	e.scan(false)
	key := "privileged:Deployment:shop:insecure"

	e.p.now = func() time.Time { return testNow.Add(userScanTTL - time.Second) }
	if body := expect(t, e.do(http.MethodGet, "/report", nil), http.StatusOK, ""); string(body) == "null\n" || string(body) == "null" {
		t.Fatal("the report expired early")
	}

	e.p.now = func() time.Time { return testNow.Add(userScanTTL) }
	if body := string(expect(t, e.do(http.MethodGet, "/report", nil), http.StatusOK, "")); body != "null" && body != "null\n" {
		t.Fatalf("report after its lifetime = %.80s, want null", body)
	}
	expect(t, e.do(http.MethodGet, "/export?format=md", nil), http.StatusNotFound, plugin.CodeNotFound)
	expect(t, e.do(http.MethodPost, "/accept", map[string]any{"key": key, "reason": "r"}), http.StatusConflict, plugin.CodeConflict)

	// A new scan brings it back.
	e.scan(false)
	expect(t, e.do(http.MethodPost, "/accept", map[string]any{"key": key, "reason": "r"}), http.StatusOK, "")
}

// The report of the stored credential, shared by every user of a cluster
// that does not impersonate, is kept until the next scan.
func TestSharedScanIsKept(t *testing.T) {
	e := newEnv(t, lab()...)
	e.scan(false)
	e.p.now = func() time.Time { return testNow.Add(30 * 24 * time.Hour) }
	if body := string(expect(t, e.do(http.MethodGet, "/report", nil), http.StatusOK, "")); body == "null" || body == "null\n" {
		t.Fatal("the shared report expired")
	}
}

// At most maxUserScans reports built with users' access are kept; the
// oldest goes first.
func TestUserScansBounded(t *testing.T) {
	e := newImpersonatingEnv(t, nil)
	user := func(i int) string { return fmt.Sprintf("user-%03d", i) }
	for i := range maxUserScans + 1 {
		e.p.now = func() time.Time { return testNow.Add(time.Duration(i) * time.Second) }
		e.as(user(i), store.ClusterRoleViewer)
		e.scan(false)
	}
	e.p.scans.mu.Lock()
	n := len(e.p.scans.results)
	e.p.scans.mu.Unlock()
	if n > maxUserScans {
		t.Fatalf("%d reports kept, bound %d", n, maxUserScans)
	}
	for _, tc := range []struct {
		user string
		kept bool
	}{{user(0), false}, {user(1), true}, {user(maxUserScans), true}} {
		e.as(tc.user, store.ClusterRoleViewer)
		body := string(expect(t, e.do(http.MethodGet, "/report", nil), http.StatusOK, ""))
		if kept := body != "null" && body != "null\n"; kept != tc.kept {
			t.Errorf("%s's report kept = %v, want %v", tc.user, kept, tc.kept)
		}
	}
}
