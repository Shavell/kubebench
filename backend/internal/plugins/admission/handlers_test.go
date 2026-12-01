package admission

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/store"
)

type recordingRouter map[string]plugin.Access

func (r recordingRouter) Handle(method, path string, access plugin.Access, _ plugin.HandlerFunc) {
	r[method+" "+path] = access
}

// The plugin is read-only: policies are changed through the resource editor.
func TestRouteAccessLevels(t *testing.T) {
	routes := recordingRouter{}
	(&Plugin{}).Routes(routes)
	want := []string{"GET /overview", "GET /policies/{group}/{resource}/{name}"}
	if len(routes) != len(want) {
		t.Fatalf("routes = %v", routes)
	}
	for _, route := range want {
		if routes[route] != plugin.AccessRead {
			t.Errorf("%s: access %d, want read", route, routes[route])
		}
	}
	if st := (&Plugin{}).Detect(t.Context(), nil); !st.Available {
		t.Errorf("detect = %+v", st)
	}
}

type res struct {
	group, version, resource, kind string
	namespaced                     bool
}

var (
	vapRes        = res{groupNative, "v1", "validatingadmissionpolicies", "ValidatingAdmissionPolicy", false}
	vapBindingRes = res{groupNative, "v1", "validatingadmissionpolicybindings", "ValidatingAdmissionPolicyBinding", false}
	clusterPolRes = res{groupKyverno, "v1", "clusterpolicies", "ClusterPolicy", false}
	policyRes     = res{groupKyverno, "v1", "policies", "Policy", true}
	reportRes     = res{groupReports, "v1alpha2", "policyreports", "PolicyReport", true}
	templateRes   = res{groupTemplates, "v1", "constrainttemplates", "ConstraintTemplate", false}
	constraintRes = res{groupConstraints, "v1beta1", "k8srequiredlabels", "K8sRequiredLabels", false}
)

func (r res) gvr() schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: r.group, Version: r.version, Resource: r.resource}
}

func fixtureObject(r res, ns, name string, fields map[string]any) *unstructured.Unstructured {
	meta := map[string]any{"name": name}
	if ns != "" {
		meta["namespace"] = ns
	}
	o := map[string]any{"apiVersion": r.group + "/" + r.version, "kind": r.kind, "metadata": meta}
	for k, v := range fields {
		o[k] = v
	}
	return &unstructured.Unstructured{Object: o}
}

type fixture struct {
	r   res
	obj *unstructured.Unstructured
}

func newContext(t *testing.T, served []res, fixtures []fixture, webhooks ...runtime.Object) (*plugin.Context, *dynamicfake.FakeDynamicClient) {
	t.Helper()
	listKinds := map[schema.GroupVersionResource]string{}
	byGV := map[string]*metav1.APIResourceList{}
	var lists []*metav1.APIResourceList
	for _, r := range served {
		listKinds[r.gvr()] = r.kind + "List"
		gv := r.group + "/" + r.version
		if byGV[gv] == nil {
			byGV[gv] = &metav1.APIResourceList{GroupVersion: gv}
			lists = append(lists, byGV[gv])
		}
		byGV[gv].APIResources = append(byGV[gv].APIResources, metav1.APIResource{Name: r.resource, Kind: r.kind, Namespaced: r.namespaced})
	}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds)
	for _, f := range fixtures {
		if _, err := dyn.Resource(f.r.gvr()).Namespace(f.obj.GetNamespace()).Create(t.Context(), f.obj, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	cs := fake.NewClientset(webhooks...)
	cs.Resources = lists
	return &plugin.Context{Runtime: kube.NewRuntimeForTest(store.Cluster{ID: 1}, cs, dyn)}, dyn
}

func call[T any](t *testing.T, c *plugin.Context, h plugin.HandlerFunc, target string, wantStatus int, pathValues ...string) T {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, target, nil)
	for i := 0; i+1 < len(pathValues); i += 2 {
		r.SetPathValue(pathValues[i], pathValues[i+1])
	}
	rec := httptest.NewRecorder()
	h(rec, r, c)
	if rec.Code != wantStatus {
		t.Fatalf("%s: status %d, want %d: %s", target, rec.Code, wantStatus, rec.Body)
	}
	var out T
	if wantStatus == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

var allServed = []res{vapRes, vapBindingRes, clusterPolRes, policyRes, reportRes, templateRes, constraintRes}

var allFixtures = []fixture{
	{vapRes, fixtureObject(vapRes, "", "no-latest", map[string]any{"spec": map[string]any{
		"matchConstraints": map[string]any{"resourceRules": []any{map[string]any{"apiGroups": []any{"apps"}, "resources": []any{"deployments"}}}},
		"validations":      []any{map[string]any{"expression": "object.spec.replicas <= 5", "message": "too many"}},
	}})},
	{vapRes, fixtureObject(vapRes, "", "unbound", map[string]any{"spec": map[string]any{
		"validations": []any{map[string]any{"expression": "true"}},
	}, "status": map[string]any{"typeChecking": map[string]any{"expressionWarnings": []any{map[string]any{"fieldRef": "spec.validations[0]", "warning": "no match"}}}}})},
	{vapBindingRes, fixtureObject(vapBindingRes, "", "no-latest-deny", map[string]any{"spec": map[string]any{
		"policyName": "no-latest", "validationActions": []any{"Deny", "Audit"},
		"matchResources": map[string]any{"namespaceSelector": map[string]any{"matchLabels": map[string]any{"env": "prod"}}},
	}})},
	{clusterPolRes, fixtureObject(clusterPolRes, "", "require-team", map[string]any{
		"spec": map[string]any{"validationFailureAction": "enforce", "rules": []any{
			map[string]any{"name": "check", "match": map[string]any{"any": []any{map[string]any{"resources": map[string]any{"kinds": []any{"Pod"}}}}},
				"validate": map[string]any{"message": "label team required"}},
			map[string]any{"name": "add", "mutate": map[string]any{}},
		}},
		"status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}},
	})},
	{policyRes, fixtureObject(policyRes, "shop", "local", map[string]any{
		"spec":   map[string]any{"rules": []any{map[string]any{"name": "v", "validate": map[string]any{"failureAction": "Audit"}}}},
		"status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "False", "message": "invalid"}}},
	})},
	{reportRes, fixtureObject(reportRes, "shop", "r1", map[string]any{
		"summary": map[string]any{"pass": int64(3), "fail": int64(2)},
		"scope":   map[string]any{"kind": "Pod", "name": "web-1", "namespace": "shop"},
		"results": []any{
			map[string]any{"policy": "require-team", "rule": "check", "result": "fail", "message": "label team required", "source": "kyverno"},
			map[string]any{"policy": "shop/local", "rule": "v", "result": "fail", "message": "bad"},
			map[string]any{"policy": "require-team", "rule": "check", "result": "pass"},
			map[string]any{"policy": "require-team", "result": "fail", "source": "other-scanner"},
		},
	})},
	{templateRes, fixtureObject(templateRes, "", "k8srequiredlabels", map[string]any{
		"spec":   map[string]any{"crd": map[string]any{"spec": map[string]any{"names": map[string]any{"kind": "K8sRequiredLabels"}}}, "targets": []any{map[string]any{"target": "admission.k8s.gatekeeper.sh", "rego": "package x"}}},
		"status": map[string]any{"created": true},
	})},
	{constraintRes, fixtureObject(constraintRes, "", "ns-must-have-owner", map[string]any{
		"spec": map[string]any{"enforcementAction": "dryrun", "match": map[string]any{"kinds": []any{map[string]any{"kinds": []any{"Namespace"}}}}},
		"status": map[string]any{"totalViolations": int64(4), "byPod": []any{map[string]any{"enforced": true}},
			"violations": []any{map[string]any{"kind": "Namespace", "name": "default", "message": "missing owner", "enforcementAction": "dryrun"}}},
	})},
}

func findPolicy(t *testing.T, ps []Policy, kind, name string) Policy {
	t.Helper()
	for _, p := range ps {
		if p.Kind == kind && p.Name == name {
			return p
		}
	}
	t.Fatalf("no %s %s in %+v", kind, name, ps)
	return Policy{}
}

func TestOverview(t *testing.T) {
	fail := admissionv1.Ignore
	url := "https://hooks.example.com:8443/validate?x=1"
	webhooks := []runtime.Object{
		&admissionv1.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "gatekeeper"}, Webhooks: []admissionv1.ValidatingWebhook{
			{Name: "a", FailurePolicy: &fail, ClientConfig: admissionv1.WebhookClientConfig{Service: &admissionv1.ServiceReference{Namespace: "gatekeeper-system", Name: "gatekeeper-webhook-service"}}},
			{Name: "b", ClientConfig: admissionv1.WebhookClientConfig{URL: &url}},
		}},
		&admissionv1.MutatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "kyverno"}},
	}
	c, _ := newContext(t, allServed, allFixtures, webhooks...)
	o := call[Overview](t, c, getOverview, "/overview", http.StatusOK)

	served := map[string]bool{}
	for _, e := range o.Engines {
		served[e.ID] = e.Served
		if e.Error != "" {
			t.Errorf("engine %s: %s", e.ID, e.Error)
		}
	}
	if !served[engineVAP] || served[engineMAP] || !served[engineKyverno] || !served[engineGatekeeper] {
		t.Errorf("engines = %+v", o.Engines)
	}
	if len(o.Policies) != 6 {
		t.Fatalf("policies = %+v", o.Policies)
	}
	bound := findPolicy(t, o.Policies, "ValidatingAdmissionPolicy", "no-latest")
	if bound.Status != stateReady || *bound.Bindings != 1 || len(bound.Actions) != 2 || bound.Targets[0] != "apps/deployments" || bound.Rules != 1 {
		t.Errorf("bound VAP = %+v", bound)
	}
	unbound := findPolicy(t, o.Policies, "ValidatingAdmissionPolicy", "unbound")
	if unbound.Status != stateUnbound || unbound.Message != "spec.validations[0]: no match" {
		t.Errorf("unbound VAP = %+v", unbound)
	}
	if len(o.Bindings) != 1 || !o.Bindings[0].Scoped || o.Bindings[0].Policy != "no-latest" {
		t.Errorf("bindings = %+v", o.Bindings)
	}
	cp := findPolicy(t, o.Policies, "ClusterPolicy", "require-team")
	// The other scanner's failure and the passed result do not count.
	if cp.Status != stateReady || *cp.Violations != 1 || len(cp.Actions) != 1 || cp.Actions[0] != "Enforce" || cp.Rules != 2 || cp.Targets[0] != "Pod" {
		t.Errorf("cluster policy = %+v", cp)
	}
	local := findPolicy(t, o.Policies, "Policy", "local")
	if local.Status != stateNotReady || local.Message != "invalid" || *local.Violations != 1 || local.Actions[0] != "Audit" {
		t.Errorf("policy = %+v", local)
	}
	tpl := findPolicy(t, o.Policies, "ConstraintTemplate", "k8srequiredlabels")
	if tpl.Status != stateReady || *tpl.Constraints != 1 {
		t.Errorf("template = %+v", tpl)
	}
	con := findPolicy(t, o.Policies, "K8sRequiredLabels", "ns-must-have-owner")
	if con.Status != stateReady || *con.Violations != 4 || con.Actions[0] != "dryrun" || con.Targets[0] != "Namespace" {
		t.Errorf("constraint = %+v", con)
	}
	if len(o.Reports) != 1 || o.Reports[0].Namespace != "shop" || o.Reports[0].Fail != 2 || o.Reports[0].Pass != 3 {
		t.Errorf("reports = %+v", o.Reports)
	}
	if len(o.Webhooks) != 2 || o.Webhooks[0].Kind != "MutatingWebhookConfiguration" {
		t.Fatalf("webhooks = %+v", o.Webhooks)
	}
	vw := o.Webhooks[1]
	if vw.Webhooks != 2 || len(vw.FailurePolicies) != 2 || vw.FailurePolicies[0] != "Ignore" || vw.FailurePolicies[1] != "Fail" ||
		vw.Targets[0] != "gatekeeper-system/gatekeeper-webhook-service" || vw.Targets[1] != "hooks.example.com:8443" {
		t.Errorf("validating webhook = %+v", vw)
	}
}

func TestOverviewWithoutEnginesAndWithAFailingOne(t *testing.T) {
	c, dyn := newContext(t, []res{vapRes, vapBindingRes, clusterPolRes}, nil)
	dyn.PrependReactor("list", "clusterpolicies", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errListFailed
	})
	o := call[Overview](t, c, getOverview, "/overview", http.StatusOK)
	for _, e := range o.Engines {
		switch e.ID {
		case engineKyverno:
			if !e.Served || e.Error == "" {
				t.Errorf("kyverno = %+v", e)
			}
		case engineGatekeeper, engineMAP:
			if e.Served {
				t.Errorf("%s = %+v", e.ID, e)
			}
		}
	}
	if len(o.Policies) != 0 || o.Reports == nil || o.Webhooks == nil {
		t.Errorf("overview = %+v", o)
	}
}

// errListFailed is a list failure that is not a Kubernetes status.
var errListFailed = errors.New("boom")

func TestPolicyDetails(t *testing.T) {
	c, _ := newContext(t, allServed, allFixtures)

	vapDetail := call[PolicyDetail](t, c, getPolicy, "/policies/x", http.StatusOK, "group", groupNative, "resource", "validatingadmissionpolicies", "name", "no-latest")
	if len(vapDetail.BindingList) != 1 || len(vapDetail.PolicyRules) != 1 || vapDetail.PolicyRules[0].Detail != "object.spec.replicas <= 5" {
		t.Errorf("VAP detail = %+v", vapDetail)
	}
	local := call[PolicyDetail](t, c, getPolicy, "/policies/x?ns=shop", http.StatusOK, "group", groupKyverno, "resource", "policies", "name", "local")
	if len(local.ViolationList) != 1 || local.ViolationList[0].Name != "web-1" || local.ViolationList[0].Kind != "Pod" || local.ViolationList[0].Rule != "v" {
		t.Errorf("kyverno detail = %+v", local)
	}
	tpl := call[PolicyDetail](t, c, getPolicy, "/policies/x", http.StatusOK, "group", groupTemplates, "resource", "constrainttemplates", "name", "k8srequiredlabels")
	if len(tpl.Constraints) != 1 || tpl.PolicyRules[0].Type != "rego" {
		t.Errorf("template detail = %+v", tpl)
	}
	con := call[PolicyDetail](t, c, getPolicy, "/policies/x", http.StatusOK, "group", groupConstraints, "resource", "k8srequiredlabels", "name", "ns-must-have-owner")
	if len(con.ViolationList) != 1 || con.ViolationList[0].Message != "missing owner" || *con.Violations != 4 {
		t.Errorf("constraint detail = %+v", con)
	}
	call[any](t, c, getPolicy, "/policies/x", http.StatusBadRequest, "group", "apps", "resource", "deployments", "name", "x")
	call[any](t, c, getPolicy, "/policies/x", http.StatusServiceUnavailable, "group", groupNative, "resource", "mutatingadmissionpolicies", "name", "x")
	call[any](t, c, getPolicy, "/policies/x", http.StatusNotFound, "group", groupKyverno, "resource", "clusterpolicies", "name", "missing")
	call[any](t, c, getPolicy, "/policies/x?ns=Bad_NS", http.StatusBadRequest, "group", groupKyverno, "resource", "policies", "name", "local")
}
