package gateway

import (
	"fmt"
	"net/http"

	"k8s.io/apimachinery/pkg/util/validation"

	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

// namespaceParam reads the optional ?ns= filter.
func namespaceParam(r *http.Request) (string, error) {
	ns := r.URL.Query().Get("ns")
	if ns != "" && len(validation.IsDNS1123Label(ns)) > 0 {
		return "", reason.New(reasonNamespace, reason.Params{"value": ns})
	}
	return ns, nil
}

func badRequest(w http.ResponseWriter, err error) {
	plugin.WriteError(w, http.StatusBadRequest, plugin.CodeBadRequest, err)
}

// refText is "kind/name", or "kind/namespace/name" for a reference to
// another namespace (certificate and CA references).
func refText(kind, namespace, name string) string {
	if namespace == "" {
		return fmt.Sprintf("%s/%s", kind, name)
	}
	return fmt.Sprintf("%s/%s/%s", kind, namespace, name)
}
