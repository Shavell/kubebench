// Package admission is the built-in admission policy plugin
// (docs/design-v0.5.md §7.19).
//
// It reads, next to the admission webhook configurations, the policies
// the cluster enforces at admission: ValidatingAdmissionPolicies and
// MutatingAdmissionPolicies with their bindings, Kyverno ClusterPolicies,
// Policies and policy reports, and Gatekeeper ConstraintTemplates and
// constraints with their violations, each where the cluster serves it.
// It is read-only; policies are edited through the resource editor.
package admission

import (
	"context"
	"net/http"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
)

// ID is the plugin id: its routes are served under /api/plugins/admission/.
const ID = "admission"

// version is the plugin's own version, shown in the Extensions view.
const version = "0.9.0"

func init() { plugin.Register(&Plugin{}) }

// Plugin implements plugin.Plugin.
type Plugin struct{}

func (*Plugin) Manifest() plugin.Manifest {
	return plugin.Manifest{
		ID:          ID,
		Name:        "Admission",
		Version:     version,
		Description: "Admission webhooks and policies: ValidatingAdmissionPolicies, Kyverno and Gatekeeper, with status and violations.",
		Category:    "security",
	}
}

// Detect reports the plugin always available: every cluster has admission
// webhook configurations, and the overview says which policy engines the
// cluster serves.
func (*Plugin) Detect(context.Context, *kube.Runtime) plugin.Status {
	return plugin.Status{Available: true}
}

// Routes registers the plugin API: read routes only.
func (*Plugin) Routes(r plugin.Router) {
	r.Handle(http.MethodGet, "/overview", plugin.AccessRead, getOverview)
	r.Handle(http.MethodGet, "/policies/{group}/{resource}/{name}", plugin.AccessRead, getPolicy)
}
