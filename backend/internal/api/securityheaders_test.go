package api

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"kubebench/internal/plugin"
)

// wantSecurityHeaders checks the headers every response of KubeBench's own
// pages and API carries; hsts says whether Strict-Transport-Security is
// expected.
func wantSecurityHeaders(t *testing.T, rec *httptest.ResponseRecorder, hsts bool) {
	t.Helper()
	h := rec.Header()
	for name, want := range map[string]string{
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "frame-ancestors 'none'",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "same-origin",
	} {
		if got := h.Values(name); len(got) != 1 || got[0] != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	got := h.Get("Strict-Transport-Security")
	switch {
	case hsts && got != "max-age=31536000":
		t.Errorf("Strict-Transport-Security = %q, want max-age=31536000", got)
	case !hsts && got != "":
		t.Errorf("Strict-Transport-Security = %q over plain HTTP", got)
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := newTestEnv(t, nil)
	spa := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("app")) })
	e.handler = e.srv.Handler(spa)

	t.Run("the app", func(t *testing.T) {
		wantSecurityHeaders(t, e.do(http.MethodGet, "/workloads/pods", "", nil), false)
	})
	t.Run("an API answer", func(t *testing.T) {
		rec := e.do(http.MethodGet, "/api/auth/me", "alice", nil)
		expect(t, rec, http.StatusOK, "")
		wantSecurityHeaders(t, rec, false)
	})
	t.Run("an API error", func(t *testing.T) {
		rec := e.do(http.MethodGet, "/api/nope", "alice", nil)
		expect(t, rec, http.StatusNotFound, plugin.CodeNotFound)
		wantSecurityHeaders(t, rec, false)
	})
	t.Run("a refused cross-origin request", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/logout", nil)
		req.Header.Set("Origin", "https://evil.example")
		rec := e.serve(req)
		expect(t, rec, http.StatusForbidden, plugin.CodeForbidden)
		wantSecurityHeaders(t, rec, false)
	})
	t.Run("over TLS", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/workloads/pods", nil)
		req.TLS = &tls.ConnectionState{}
		wantSecurityHeaders(t, e.serve(req), true)
	})
	t.Run("X-Forwarded-Proto from an untrusted client", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/workloads/pods", nil)
		req.Header.Set("X-Forwarded-Proto", "https")
		wantSecurityHeaders(t, e.serve(req), false)
	})
	t.Run("the service proxy frames its own pages", func(t *testing.T) {
		rec := e.do(http.MethodGet, "/proxy/no-such-token/", "alice", nil)
		if rec.Header().Get("X-Frame-Options") == "DENY" || rec.Header().Get("Content-Security-Policy") == "frame-ancestors 'none'" {
			t.Fatalf("proxy answer headers = %v", rec.Header())
		}
	})
}

func TestSecurityHeadersBehindATrustedProxy(t *testing.T) {
	e := newTestEnv(t, map[string]string{"KUBEBENCH_TRUST_PROXY": "true"})
	req := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	wantSecurityHeaders(t, e.serve(req), true)
	// Secure cookies forced on do not make a plain HTTP request a TLS one.
	e = newTestEnv(t, map[string]string{"KUBEBENCH_SECURE_COOKIES": "true"})
	wantSecurityHeaders(t, e.serve(httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)), false)
}

func TestSecurityHeadersLeaveTheHandlersOwn(t *testing.T) {
	e := newTestEnv(t, nil)
	h := e.srv.securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "sandbox")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plugins/x/page", nil))
	if got := rec.Header().Values("Content-Security-Policy"); len(got) != 1 || got[0] != "sandbox" {
		t.Fatalf("Content-Security-Policy = %q", got)
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("X-Frame-Options = %q", rec.Header().Get("X-Frame-Options"))
	}
}
