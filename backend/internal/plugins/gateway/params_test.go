package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"kubebench/internal/reason"
)

type paramResult struct {
	NS  string
	Err error
}

func readNamespace(target string) paramResult {
	ns, err := namespaceParam(httptest.NewRequest("GET", target, nil))
	return paramResult{ns, err}
}

func invalidNamespace(value string) paramResult {
	return paramResult{Err: reason.New(reasonNamespace, reason.Params{"value": value})}
}

func TestNamespaceParam(t *testing.T) {
	t.Run("no ns", func(t *testing.T) {
		equal(t, "ns", readNamespace("/gateways"), paramResult{})
	})
	t.Run("a namespace name", func(t *testing.T) {
		equal(t, "ns", readNamespace("/gateways?ns=shop-1"), paramResult{NS: "shop-1"})
	})
	t.Run("a name of 63 characters", func(t *testing.T) {
		name := strings.Repeat("a", 63)
		equal(t, "ns", readNamespace("/gateways?ns="+name), paramResult{NS: name})
	})
	t.Run("a name of 64 characters", func(t *testing.T) {
		name := strings.Repeat("a", 64)
		equal(t, "ns", readNamespace("/gateways?ns="+name), invalidNamespace(name))
	})
	t.Run("upper case letters", func(t *testing.T) {
		equal(t, "ns", readNamespace("/gateways?ns=Shop"), invalidNamespace("Shop"))
	})
	t.Run("characters outside ASCII", func(t *testing.T) {
		equal(t, "ns", readNamespace("/gateways?ns=%C3%BCber"), invalidNamespace("über"))
	})
}

func TestRefText(t *testing.T) {
	t.Run("a reference in the same namespace", func(t *testing.T) {
		equal(t, "ref", refText("Secret", "", "wildcard"), "Secret/wildcard")
	})
	t.Run("a reference to another namespace", func(t *testing.T) {
		equal(t, "ref", refText("Secret", "certs", "wildcard"), "Secret/certs/wildcard")
	})
}
