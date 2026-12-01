package gateway

import "kubebench/internal/reason"

// Reasons of the Gateway API plugin's own refusals (docs/design-v0.5.md §3.3).
var (
	reasonNotInstalled = reason.Define("gateway.not_installed", "the Gateway API is not installed: the cluster does not serve {{group}} Gateways")
	reasonDiscovery    = reason.Define("gateway.discovery_failed", "cannot discover the Gateway API: {{detail}}")
	reasonNotServed    = reason.Define("gateway.not_served", "the cluster does not serve {{resource}}.{{group}}")
	reasonNotRoute     = reason.Define("gateway.not_route", "{{resource}} is not a Gateway API route resource")
	reasonNamespace    = reason.Define("gateway.invalid_namespace", "\"{{value}}\" is not a valid namespace name")
)
