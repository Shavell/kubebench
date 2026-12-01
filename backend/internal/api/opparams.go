package api

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

// Helpers of the workload and node operations (§7.3): query parameters
// and the reporting of KubeBench's own refusals.

// requiredParam returns a query parameter that must be present.
func requiredParam(q url.Values, key string) (string, error) {
	v := q.Get(key)
	if v == "" {
		return "", badRequest(reason.FieldRequired, reason.Params{"field": key})
	}
	return v, nil
}

// boolFlag parses an optional true/false query parameter.
func boolFlag(q url.Values, key string, fallback bool) (bool, error) {
	raw := q.Get(key)
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, badRequest(reason.FieldBoolean, reason.Params{"field": key})
	}
	return v, nil
}

// boundedInt parses an optional integer query parameter in [lowest, highest].
func boundedInt(q url.Values, key string, fallback, lowest, highest int) (int, error) {
	raw := q.Get(key)
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < lowest || n > highest {
		return 0, badRequest(reason.FieldRange, reason.Params{"field": key, "min": lowest, "max": highest})
	}
	return n, nil
}

// writeOpError reports a failed operation: a refusal of KubeBench itself
// (kube.OpError) with its own status and code, anything else as an error of
// the cluster.
func writeOpError(w http.ResponseWriter, err error) {
	var op *kube.OpError
	if !errors.As(err, &op) {
		plugin.WriteK8sError(w, err)
		return
	}
	status, code := opErrorStatus(op.Kind)
	plugin.WriteError(w, status, code, op)
}

// opErrorStatus is the status and §3.3 code of a refusal of kind.
func opErrorStatus(kind kube.OpErrorKind) (int, string) {
	switch kind {
	case kube.OpInvalid:
		return http.StatusBadRequest, plugin.CodeBadRequest
	case kube.OpNotFound:
		return http.StatusNotFound, plugin.CodeNotFound
	case kube.OpConflict:
		return http.StatusConflict, plugin.CodeConflict
	case kube.OpProtected:
		return http.StatusForbidden, plugin.CodeForbidden
	case kube.OpUnavailable:
		return http.StatusServiceUnavailable, plugin.CodeCapabilityUnavailable
	default:
		return http.StatusInternalServerError, plugin.CodeInternal
	}
}

// respondOp answers an operation that returns no data.
func respondOp(w http.ResponseWriter, err error) {
	if err != nil {
		writeOpError(w, err)
		return
	}
	writeOK(w)
}

// writeOpResult answers with an operation's result, or its error.
func writeOpResult(w http.ResponseWriter, v any, err error) {
	if err != nil {
		writeOpError(w, err)
		return
	}
	plugin.WriteJSON(w, v)
}
