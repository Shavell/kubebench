package api

import (
	"net/http"
	"net/url"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/openshift"
	"kubebench/internal/plugin"
	"kubebench/internal/plugins/security"
)

// The security plugin through the router: any role scans and reads
// reports without an audit row; accepting and un-accepting a risk is a
// write, refused for viewers, and audited with the finding as target.
func TestSecurityPluginGates(t *testing.T) {
	e := newTestEnv(t, nil, security.New())
	rows := len(e.audit())

	for _, user := range []string{"bob", "alice"} {
		expect(t, e.do(http.MethodPost, "/api/plugins/security/scan", user, map[string]bool{"includeSystem": false}), http.StatusOK, "")
		expect(t, e.do(http.MethodGet, "/api/plugins/security/report", user, nil), http.StatusOK, "")
		expect(t, e.do(http.MethodGet, "/api/plugins/security/export?format=csv", user, nil), http.StatusOK, "")
	}
	if len(e.audit()) != rows {
		t.Fatalf("read requests were audited: %+v", e.audit())
	}

	key := "default-namespace:Deployment:default:web"
	accept := map[string]string{"key": key, "reason": "batch worker"}
	expect(t, e.do(http.MethodPost, "/api/plugins/security/accept", "bob", accept), http.StatusForbidden, plugin.CodeForbiddenRole)
	if row := e.lastAudit(); row.Username != "bob" || row.Status != http.StatusForbidden || row.Target != "finding" {
		t.Fatalf("refused accept: audit row %+v", row)
	}
	expect(t, e.do(http.MethodPost, "/api/plugins/security/accept", "alice", accept), http.StatusOK, "")
	if row := e.lastAudit(); row.Username != "alice" || row.Status != http.StatusOK ||
		row.Target != "finding/"+key || row.Detail != `{"checkId":"default-namespace"}` {
		t.Fatalf("accept: audit row %+v", row)
	}

	rep := decode[security.Report](t, e.do(http.MethodGet, "/api/plugins/security/report", "bob", nil))
	accepted := false
	for _, f := range rep.Findings {
		if f.Key == key {
			accepted = f.Accepted != nil && f.Accepted.By == "alice"
		}
	}
	if !accepted {
		t.Fatalf("the viewer does not see the shared acceptance: %+v", rep.Findings)
	}

	path := "/api/plugins/security/accept/" + url.PathEscape(key)
	expect(t, e.do(http.MethodDelete, path, "bob", nil), http.StatusForbidden, plugin.CodeForbiddenRole)
	expect(t, e.do(http.MethodDelete, path, "alice", nil), http.StatusOK, "")
	if row := e.lastAudit(); row.Status != http.StatusOK || row.Target != "finding/"+key || row.Action != "DELETE /api/plugins/security/accept/{key}" {
		t.Fatalf("un-accept: audit row %+v", row)
	}
	if m := e.mutations(); len(m) != 0 {
		t.Fatalf("the plugin changed the cluster: %v", m)
	}
}

// With impersonation (§7.20) a scan runs as the user and its report is
// theirs: another user sees no report until they scan, then their own,
// and the first user's report is unchanged.
func TestSecurityReportsPerIdentity(t *testing.T) {
	ie := newImpersonationEnv(t, security.New())
	ie.permit("kubebench:bob")
	ie.rules["kubebench:alice"] = []string{"list pods *", "list deployments *", "list namespaces *"}
	ie.rules["kubebench:bob"] = []string{"list namespaces *"}
	// The scan also looks for OpenShift's SCCs, which this cluster lacks.
	views := ie.viewClients
	ie.viewClients = func(config *rest.Config) (kubernetes.Interface, dynamic.Interface) {
		cs, _ := views(config)
		dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
			{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}: "CustomResourceDefinitionList",
			openshift.SCCGVR: "SecurityContextConstraintsList",
		})
		dyn.PrependReactor("list", openshift.SCCGVR.Resource, func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewNotFound(openshift.SCCGVR.GroupResource(), "")
		})
		return cs, dyn
	}
	ie.enable(t, map[string]any{"enabled": true})

	scan := func(user string) security.Report {
		t.Helper()
		rec := ie.do(http.MethodPost, "/api/plugins/security/scan", user, map[string]bool{"includeSystem": false})
		expect(t, rec, http.StatusOK, "")
		return decode[security.Report](t, rec)
	}
	report := func(user string) *security.Report {
		t.Helper()
		rec := ie.do(http.MethodGet, "/api/plugins/security/report", user, nil)
		expect(t, rec, http.StatusOK, "")
		return decode[*security.Report](t, rec)
	}

	alices := scan("alice")
	if alices.Inventory["pods"] == 0 {
		t.Fatalf("alice's scan saw no pods: %+v", alices.Inventory)
	}
	if got := report("bob"); got != nil {
		t.Fatalf("bob sees a report before scanning, of %v", got.Inventory)
	}
	expect(t, ie.do(http.MethodGet, "/api/plugins/security/export?format=csv", "bob", nil), http.StatusNotFound, plugin.CodeNotFound)

	bobs := scan("bob")
	if bobs.Inventory["pods"] != 0 || len(bobs.Warnings) == 0 {
		t.Fatalf("bob's scan, without access to the workloads, saw %+v with warnings %v", bobs.Inventory, bobs.Warnings)
	}
	if got := report("bob"); got == nil || got.Inventory["pods"] != 0 {
		t.Fatalf("bob's report is not his own")
	}
	if got := report("alice"); got == nil || got.Inventory["pods"] != alices.Inventory["pods"] || len(got.Findings) != len(alices.Findings) {
		t.Fatalf("alice's report changed after bob's scan")
	}
}
