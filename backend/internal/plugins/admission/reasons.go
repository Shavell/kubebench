package admission

import "kubebench/internal/reason"

// Reasons of the admission plugin's own refusals (docs/design-v0.5.md §3.3).
var (
	reasonNotServed = reason.Define("admission.not_served", "the cluster does not serve {{resource}}.{{group}}")
	reasonNotPolicy = reason.Define("admission.not_policy", "{{resource}}.{{group}} is not an admission policy resource")
	reasonNamespace = reason.Define("admission.invalid_namespace", "\"{{value}}\" is not a valid namespace name")
)
