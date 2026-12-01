package admission

import (
	"testing"

	"kubebench/internal/plugin"
)

func TestDetect(t *testing.T) {
	equal(t, "status", (&Plugin{}).Detect(t.Context(), nil), plugin.Status{Available: true})
}

type recordingRouter map[string]plugin.Access

func (r recordingRouter) Handle(method, path string, access plugin.Access, _ plugin.HandlerFunc) {
	r[method+" "+path] = access
}

// The plugin is read-only: policies are changed through the resource editor.
func TestRoutes(t *testing.T) {
	routes := recordingRouter{}
	(&Plugin{}).Routes(routes)
	equal(t, "routes", routes, recordingRouter{
		"GET /overview": plugin.AccessRead,
		"GET /policies/{group}/{resource}/{name}": plugin.AccessRead,
	})
}
