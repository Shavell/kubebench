// Package gateway is the built-in Gateway API plugin (docs/design-v0.5.md
// §7.17).
//
// It reads the gateway.networking.k8s.io resources the cluster serves
// (GatewayClasses, Gateways, HTTPRoutes and GRPCRoutes, and the TLSRoutes,
// TCPRoutes, UDPRoutes, ReferenceGrants and BackendTLSPolicies of the
// experimental channel where installed) and joins them: routes attached
// to each Gateway, each route's acceptance by each parent, and whether a
// backend Service exists. It is read-only; objects are edited through the
// resource editor.
package gateway

import (
	"context"
	"net/http"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

// ID is the plugin id: its routes are served under /api/plugins/gateway/.
const ID = "gateway"

// version is the plugin's own version, shown in the Extensions view.
const version = "0.9.0"

func init() { plugin.Register(&Plugin{}) }

// Plugin implements plugin.Plugin.
type Plugin struct{}

func (*Plugin) Manifest() plugin.Manifest {
	return plugin.Manifest{
		ID:          ID,
		Name:        "Gateway API",
		Version:     version,
		Description: "Gateway API classes, Gateways and routes: listeners, attached routes, acceptance per parent and backends.",
		Category:    "tools",
	}
}

// Detect reports the plugin available when the cluster serves Gateways.
// It asks discovery directly rather than the runtime's cached copy, so
// installing the Gateway API CRDs is noticed once the cached result
// expires.
func (*Plugin) Detect(_ context.Context, rt *kube.Runtime) plugin.Status {
	kinds, err := servedKinds(rt.CS.Discovery())
	if err != nil {
		return plugin.Unavailable(reasonDiscovery, reason.Params{"detail": err.Error()})
	}
	if _, ok := kinds["gateways"]; !ok {
		return plugin.Unavailable(reasonNotInstalled, reason.Params{"group": Group})
	}
	return plugin.Status{Available: true}
}

// Routes registers the plugin API: read routes only.
func (*Plugin) Routes(r plugin.Router) {
	r.Handle(http.MethodGet, "/kinds", plugin.AccessRead, listKinds)
	r.Handle(http.MethodGet, "/gatewayclasses", plugin.AccessRead, listGatewayClasses)
	r.Handle(http.MethodGet, "/gateways", plugin.AccessRead, listGateways)
	r.Handle(http.MethodGet, "/gateways/{ns}/{name}", plugin.AccessRead, getGateway)
	r.Handle(http.MethodGet, "/routes", plugin.AccessRead, listRoutes)
	r.Handle(http.MethodGet, "/routes/{resource}/{ns}/{name}", plugin.AccessRead, getRoute)
	r.Handle(http.MethodGet, "/referencegrants", plugin.AccessRead, listReferenceGrants)
	r.Handle(http.MethodGet, "/backendtlspolicies", plugin.AccessRead, listBackendTLSPolicies)
}
