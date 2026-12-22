package api

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kubebench/internal/identity"
	"kubebench/internal/plugin"
	"kubebench/internal/store"
)

// captureLog collects the server log of the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev, flags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev); log.SetFlags(flags) })
	return &buf
}

func rowsOf(e *testEnv, action string) []store.AuditEntry {
	var out []store.AuditEntry
	for _, r := range e.audit() {
		if r.Action == action {
			out = append(out, r)
		}
	}
	return out
}

// Local sign-ins, the break-glass path, are audited and logged with the
// client address, like external ones; repeated refusals of a blocked
// login write one row per block, not one per attempt.
func TestLocalSignInIsAudited(t *testing.T) {
	e := newTestEnv(t, nil)
	logs := captureLog(t)
	expect(t, e.serve(loginRequest("admin", testPassword)), http.StatusOK, "")
	expect(t, e.serve(loginRequest("alice", "wrong-password")), http.StatusUnauthorized, plugin.CodeUnauthenticated)
	for range loginMaxFailures - 1 {
		e.serve(loginRequest("alice", "wrong-password"))
	}
	for range 3 {
		expect(t, e.serve(loginRequest("alice", testPassword)), http.StatusTooManyRequests, plugin.CodeRateLimited)
	}
	long := strings.Repeat("z", 5000)
	e.serve(loginRequest(long, "wrong-password"))

	rows := rowsOf(e, auditSignInAction)
	// Newest first.
	want := []struct {
		user   string
		status int
		detail string
	}{
		{strings.Repeat("z", maxSignInName-1) + "…", http.StatusUnauthorized, `{"address":"192.0.2.1","reason":"invalid_credentials","source":"local"}`},
		{"alice", http.StatusTooManyRequests, `{"address":"192.0.2.1","reason":"rate_limited","source":"local"}`},
	}
	for range loginMaxFailures {
		want = append(want, struct {
			user   string
			status int
			detail string
		}{"alice", http.StatusUnauthorized, `{"address":"192.0.2.1","reason":"invalid_credentials","source":"local"}`})
	}
	want = append(want, struct {
		user   string
		status int
		detail string
	}{"admin", http.StatusOK, `{"address":"192.0.2.1","source":"local"}`})
	if len(rows) != len(want) {
		t.Fatalf("%d sign-in rows, want %d: %+v", len(rows), len(want), rows)
	}
	for i, w := range want {
		r := rows[i]
		if r.Username != w.user || r.Target != "user/"+w.user || r.Status != w.status || r.Detail != w.detail {
			t.Fatalf("row %d = %+v, want %+v", i, r, w)
		}
	}
	out := logs.String()
	if !strings.Contains(out, `local sign-in of "admin" from 192.0.2.1: success`) ||
		strings.Count(out, `local sign-in of "alice" from 192.0.2.1: rate_limited`) != 1 ||
		strings.Count(out, `local sign-in of "alice" from 192.0.2.1: invalid_credentials`) != loginMaxFailures {
		t.Fatalf("log:\n%s", out)
	}
	if strings.Contains(out, "wrong-password") || strings.Contains(out, testPassword) {
		t.Fatalf("the log holds a password:\n%s", out)
	}
	for _, r := range e.audit() {
		if strings.Contains(r.Detail+r.Target, "wrong-password") || strings.Contains(r.Detail+r.Target, testPassword) {
			t.Fatalf("an audit row holds a password: %+v", r)
		}
	}
}

// Changing one's own password, also the forced change, is audited with
// its outcome and the number of other sessions it ended; never the
// password.
func TestChangePasswordIsAudited(t *testing.T) {
	e := newTestEnv(t, nil)
	rec := e.serve(loginRequest("alice", testPassword)) // a second session
	expect(t, rec, http.StatusOK, "")
	change := func(current, next string) *httptest.ResponseRecorder {
		return e.do(http.MethodPost, "/api/auth/password", "alice",
			map[string]string{"currentPassword": current, "newPassword": next})
	}
	expect(t, change("wrong-password", "another-password"), http.StatusForbidden, plugin.CodeForbidden)
	if err := e.store.SetMustChangePassword(e.users["alice"], true); err != nil {
		t.Fatal(err)
	}
	expect(t, change(testPassword, "another-password"), http.StatusOK, "")

	rows := rowsOf(e, auditPasswordAction)
	if len(rows) != 2 {
		t.Fatalf("password rows = %+v", rows)
	}
	if r := rows[0]; r.Username != "alice" || r.Target != "user/alice" || r.Status != http.StatusOK ||
		r.Detail != `{"address":"192.0.2.1","forced":true,"sessionsEnded":1}` {
		t.Fatalf("change row = %+v", r)
	}
	if r := rows[1]; r.Username != "alice" || r.Status != http.StatusForbidden ||
		r.Detail != `{"address":"192.0.2.1","reason":"wrong_password"}` {
		t.Fatalf("refusal row = %+v", r)
	}
	for _, r := range e.audit() {
		if strings.Contains(r.Detail, "wrong-password") || strings.Contains(r.Detail, "another-password") ||
			strings.Contains(r.Detail, testPassword) {
			t.Fatalf("an audit row holds a password: %+v", r)
		}
	}
}

// A provider error on the callback is request input: it must not be able
// to end the log line and forge another one, nor change the refusal.
func TestOIDCCallbackErrorCannotForgeLogLines(t *testing.T) {
	e, _ := oidcEnv(t, nil)
	logs := captureLog(t)
	log.SetFlags(0)
	req := httptest.NewRequest(http.MethodGet, oidcCallbackPath+
		"?error=access_denied%0D%0A[auth]%20forged&error_description=x%0D%0A[audit]%20forged"+strings.Repeat("y", 4000), nil)
	refusedWith(t, e.serve(req), identity.ClassProviderError)
	out := logs.String()
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 1 || strings.Contains(out, "\r") {
		t.Fatalf("one refusal wrote %d log lines:\n%q", len(lines), out)
	}
	if !strings.HasPrefix(lines[0], "[auth] external sign-in refused:") || len(lines[0]) > 1024 {
		t.Fatalf("log line = %q", lines[0])
	}
	rows := rowsOf(e, auditSignInAction)
	if len(rows) != 1 || rows[0].Detail != `{"address":"192.0.2.1","reason":"provider_error","source":"oidc"}` {
		t.Fatalf("audit rows = %+v", rows)
	}
}

// Failed local, directory and OIDC sign-ins of one client IP count toward
// one per-IP limit (KUBEBENCH_LOGIN_MAX_FAILURES_PER_IP).
func TestSignInFailuresCountPerIPAcrossSources(t *testing.T) {
	e, idp := oidcEnv(t, map[string]string{"KUBEBENCH_LOGIN_MAX_FAILURES_PER_IP": "5"})
	e.srv.ident.passwords[store.UserSourceLDAP] = fakeDirectory{}
	expect(t, e.serve(loginRequest("alice", "wrong-password")), http.StatusUnauthorized, plugin.CodeUnauthenticated)
	expect(t, e.serve(loginRequest("bob", "wrong-password")), http.StatusUnauthorized, plugin.CodeUnauthenticated)
	expect(t, e.serve(directoryLogin("dora", "wrong")), http.StatusUnauthorized, plugin.CodeUnauthenticated)
	expect(t, e.serve(directoryLogin("eve", "wrong")), http.StatusUnauthorized, plugin.CodeUnauthenticated)
	expect(t, e.serve(loginRequest("admin", testPassword)), http.StatusOK, "") // a success does not reset the count
	idp.SetNonce("another-sign-in")
	refusedWith(t, oidcSignIn(t, e, idp, claimsOf("s1", "carol", "kb-dev")), identity.ClassInvalidRequest)
	idp.SetNonce("")

	rec := e.serve(loginRequest("alice", testPassword))
	expect(t, rec, http.StatusTooManyRequests, plugin.CodeRateLimited)
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
	expect(t, e.serve(directoryLogin("dora", "secret-pw")), http.StatusTooManyRequests, plugin.CodeRateLimited)
	refusedWith(t, oidcSignIn(t, e, idp, claimsOf("s1", "carol", "kb-dev")), identity.ClassRateLimited)
	other := loginRequest("alice", testPassword)
	other.RemoteAddr = "192.0.2.99:1234"
	expect(t, e.serve(other), http.StatusOK, "")
}

// Password checks run a bounded number at a time: more concurrent local
// sign-ins are refused at once instead of queueing for the CPU.
func TestLoginConcurrencyIsBounded(t *testing.T) {
	e := newTestEnv(t, nil)
	if cap(e.srv.passwordChecks) < 2 {
		t.Fatalf("%d concurrent password checks", cap(e.srv.passwordChecks))
	}
	for range cap(e.srv.passwordChecks) {
		e.srv.passwordChecks <- struct{}{}
	}
	rec := e.serve(loginRequest("alice", testPassword))
	expect(t, rec, http.StatusTooManyRequests, plugin.CodeRateLimited)
	if rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("Retry-After = %q", rec.Header().Get("Retry-After"))
	}
	<-e.srv.passwordChecks
	expect(t, e.serve(loginRequest("alice", testPassword)), http.StatusOK, "")
}
