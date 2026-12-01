package api

import (
	"net/http"
	"testing"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
)

func TestOpErrorStatus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		kind   kube.OpErrorKind
		status int
		code   string
	}{
		{"an invalid operation", kube.OpInvalid, http.StatusBadRequest, plugin.CodeBadRequest},
		{"a missing object", kube.OpNotFound, http.StatusNotFound, plugin.CodeNotFound},
		{"a conflict", kube.OpConflict, http.StatusConflict, plugin.CodeConflict},
		{"a protected object", kube.OpProtected, http.StatusForbidden, plugin.CodeForbidden},
		{"an unavailable capability", kube.OpUnavailable, http.StatusServiceUnavailable, plugin.CodeCapabilityUnavailable},
		{"an unknown kind", 0, http.StatusInternalServerError, plugin.CodeInternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, code := opErrorStatus(tc.kind)
			if status != tc.status || code != tc.code {
				t.Fatalf("opErrorStatus(%d) = %d %q, want %d %q", tc.kind, status, code, tc.status, tc.code)
			}
		})
	}
}
