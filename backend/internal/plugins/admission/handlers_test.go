package admission

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

func TestSetError(t *testing.T) {
	t.Run("an RBAC denial", func(t *testing.T) {
		e := Engine{ID: "kyverno"}
		setError(&e, forbidden(groupKyverno, "clusterpolicies"))
		equal(t, "engine", e, Engine{
			ID: "kyverno", Error: forbiddenText(groupKyverno, "clusterpolicies"),
			ErrorReason: "kubernetes.forbidden_cluster", ErrorParams: reason.Params(forbiddenParams(groupKyverno, "clusterpolicies")),
		})
	})
	t.Run("an error without a reason replaces an RBAC denial", func(t *testing.T) {
		e := Engine{ID: "kyverno"}
		setError(&e, forbidden(groupKyverno, "clusterpolicies"))
		setError(&e, errors.New("connection refused"))
		equal(t, "engine", e, Engine{ID: "kyverno", Error: "connection refused"})
	})
}

func TestSortPolicies(t *testing.T) {
	ps := []Policy{
		{Engine: "vap", Kind: "ValidatingAdmissionPolicy", Name: "a"},
		{Engine: "kyverno", Kind: "Policy", Namespace: "shop", Name: "b"},
		{Engine: "kyverno", Kind: "Policy", Namespace: "infra", Name: "z"},
		{Engine: "kyverno", Kind: "ClusterPolicy", Name: "y"},
		{Engine: "kyverno", Kind: "Policy", Namespace: "infra", Name: "c"},
	}
	sortPolicies(ps)
	equal(t, "sorted", ps, []Policy{
		{Engine: "kyverno", Kind: "ClusterPolicy", Name: "y"},
		{Engine: "kyverno", Kind: "Policy", Namespace: "infra", Name: "c"},
		{Engine: "kyverno", Kind: "Policy", Namespace: "infra", Name: "z"},
		{Engine: "kyverno", Kind: "Policy", Namespace: "shop", Name: "b"},
		{Engine: "vap", Kind: "ValidatingAdmissionPolicy", Name: "a"},
	})
}

func TestSortBindings(t *testing.T) {
	bs := []Binding{{Name: "b"}, {Name: "a"}}
	sortBindings(bs)
	equal(t, "sorted", bs, []Binding{{Name: "a"}, {Name: "b"}})
}

func TestSortWebhooks(t *testing.T) {
	ws := []Webhook{
		{Kind: "ValidatingWebhookConfiguration", Name: "a"},
		{Kind: "MutatingWebhookConfiguration", Name: "z"},
		{Kind: "MutatingWebhookConfiguration", Name: "b"},
	}
	sortWebhooks(ws)
	equal(t, "sorted", ws, []Webhook{
		{Kind: "MutatingWebhookConfiguration", Name: "b"},
		{Kind: "MutatingWebhookConfiguration", Name: "z"},
		{Kind: "ValidatingWebhookConfiguration", Name: "a"},
	})
}

func TestIsPolicyResource(t *testing.T) {
	for _, tt := range []struct {
		name, group, resource string
		want                  bool
	}{
		{"ValidatingAdmissionPolicies", groupNative, "validatingadmissionpolicies", true},
		{"MutatingAdmissionPolicies", groupNative, "mutatingadmissionpolicies", true},
		{"a binding resource", groupNative, "validatingadmissionpolicybindings", false},
		{"ClusterPolicies", groupKyverno, "clusterpolicies", true},
		{"Policies", groupKyverno, "policies", true},
		{"ConstraintTemplates", groupTemplates, "constrainttemplates", true},
		{"any constraint kind", groupConstraints, "k8sanything", true},
		{"policy reports", groupReports, "policyreports", false},
		{"a resource of another group", "apps", "deployments", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			equal(t, "policy resource", isPolicyResource(tt.group, tt.resource), tt.want)
		})
	}
}

func violations(n int) []Violation {
	out := make([]Violation, n)
	for i := range out {
		out[i] = Violation{Kind: "Pod", Name: fmt.Sprintf("pod-%d", i)}
	}
	return out
}

type limited struct {
	Kept      int
	Truncated bool
}

func limit(vs []Violation) limited {
	kept, truncated := limitViolations(vs)
	return limited{len(kept), truncated}
}

func TestLimitViolations(t *testing.T) {
	t.Run("200 violations", func(t *testing.T) {
		equal(t, "limited", limit(violations(200)), limited{200, false})
	})
	t.Run("201 violations", func(t *testing.T) {
		equal(t, "limited", limit(violations(201)), limited{200, true})
	})
	t.Run("the first 200 of 201 are kept", func(t *testing.T) {
		vs := violations(201)
		kept, _ := limitViolations(vs)
		equal(t, "kept", kept, vs[:200])
	})
	t.Run("no violations", func(t *testing.T) {
		equal(t, "limited", limit([]Violation{}), limited{0, false})
	})
}

// Route tests: one request to a handler, as the plugin router passes it
// on, against the fake cluster of harness_test.go. Each status once; the
// cases of each decision are tested where it is made.

var (
	limitPolicy = vapRes.object("", "limit", map[string]any{"spec": map[string]any{
		"validations": []any{map[string]any{"expression": "object.spec.replicas <= 5", "message": "too many"}},
	}})
	limitProd   = vapBindingRes.object("", "limit-prod", map[string]any{"spec": map[string]any{"policyName": "limit", "validationActions": []any{"Deny"}}})
	otherProd   = vapBindingRes.object("", "other-prod", map[string]any{"spec": map[string]any{"policyName": "other"}})
	mapDefaults = mapRes.object("", "defaults", map[string]any{"spec": map[string]any{"mutations": []any{
		map[string]any{"patchType": "JSONPatch", "jsonPatch": map[string]any{"expression": "[]"}},
	}}})
	defaultsAll = mapBindingRes.object("", "defaults-all", map[string]any{"spec": map[string]any{"policyName": "defaults"}})
	requireTeam = clusterPolRes.object("", "require-team", map[string]any{"spec": map[string]any{"rules": []any{
		map[string]any{"name": "check", "validate": map[string]any{"message": "label team required"}},
	}}})
	localPolicy = policyRes.object("shop", "local", map[string]any{"spec": map[string]any{}})
	shopReport  = reportRes.object("shop", "r1", map[string]any{
		"summary": map[string]any{"fail": int64(2)},
		"scope":   map[string]any{"kind": "Pod", "name": "web-1"},
		"results": []any{
			map[string]any{"policy": "require-team", "rule": "check", "result": "fail", "message": "label team required"},
			map[string]any{"policy": "shop/local", "result": "fail", "message": "bad"},
		},
	})
	labelsTemplate = templateRes.object("", "k8srequiredlabels", map[string]any{
		"spec":   map[string]any{"crd": requiredLabelsCRD["crd"], "targets": []any{map[string]any{"target": "admission.k8s.gatekeeper.sh", "rego": "package x"}}},
		"status": map[string]any{"created": true},
	})
	ownerConstraint = constraintRes.object("", "owner", map[string]any{"status": map[string]any{
		"totalViolations": int64(1),
		"violations":      []any{map[string]any{"kind": "Namespace", "name": "default", "message": "missing owner", "enforcementAction": "deny"}},
	}})
	checksWebhook = &admissionv1.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "checks"}, Webhooks: []admissionv1.ValidatingWebhook{
		{Name: "a", ClientConfig: admissionv1.WebhookClientConfig{Service: &admissionv1.ServiceReference{Namespace: "policy", Name: "webhook"}}},
	}}
)

// The fixtures as the plugin reads them.
var (
	limitPolicyRead = Policy{
		Engine: "vap", Group: groupNative, Resource: "validatingadmissionpolicies", Kind: "ValidatingAdmissionPolicy",
		APIVersion: "admissionregistration.k8s.io/v1", Name: "limit", Status: "Ready", Actions: []string{"Deny"}, Rules: 1,
		Targets: []string{}, Bindings: ptr(1), Age: "—",
	}
	limitProdRead = Binding{
		Engine: "vap", Resource: "validatingadmissionpolicybindings", Kind: "ValidatingAdmissionPolicyBinding",
		APIVersion: "admissionregistration.k8s.io/v1", Name: "limit-prod", Policy: "limit", Actions: []string{"Deny"}, Age: "—",
	}
	requireTeamRead = Policy{
		Engine: "kyverno", Group: groupKyverno, Resource: "clusterpolicies", Kind: "ClusterPolicy", APIVersion: "kyverno.io/v1",
		Name: "require-team", Status: "Unknown", Actions: []string{"Audit"}, Rules: 1, Targets: []string{}, Violations: ptr(int64(1)), Age: "—",
	}
	localPolicyRead = Policy{
		Engine: "kyverno", Group: groupKyverno, Resource: "policies", Kind: "Policy", APIVersion: "kyverno.io/v1",
		Namespace: "shop", Name: "local", Status: "Unknown", Actions: []string{}, Targets: []string{}, Violations: ptr(int64(1)), Age: "—",
	}
	labelsTemplateRead = Policy{
		Engine: "gatekeeper", Group: groupTemplates, Resource: "constrainttemplates", Kind: "ConstraintTemplate",
		APIVersion: "templates.gatekeeper.sh/v1", Name: "k8srequiredlabels", Status: "Ready", Actions: []string{}, Rules: 1,
		Targets: []string{"K8sRequiredLabels"}, Constraints: ptr(1), Age: "—",
	}
	ownerConstraintRead = Policy{
		Engine: "gatekeeper", Group: groupConstraints, Resource: "k8srequiredlabels", Kind: "K8sRequiredLabels",
		APIVersion: "constraints.gatekeeper.sh/v1beta1", Name: "owner", Status: "Unknown", Actions: []string{"deny"},
		Targets: []string{}, Violations: ptr(int64(1)), Age: "—",
	}
	ownerViolations = []Violation{{Kind: "Namespace", Name: "default", Message: "missing owner", Action: "deny"}}
)

var everyEngine = []res{vapRes, vapBindingRes, clusterPolRes, policyRes, reportRes, templateRes, constraintRes}

func TestGETOverview(t *testing.T) {
	t.Run("200: the policies of every served engine, bindings, webhooks and reports", func(t *testing.T) {
		c := newCluster(t, everyEngine, limitPolicy, limitProd, requireTeam, shopReport, labelsTemplate, ownerConstraint, checksWebhook)

		rec := serve(c, getOverview, "/overview")

		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "overview", body[Overview](t, rec), Overview{
			Engines: []Engine{
				{ID: "vap", Served: true, APIVersion: "admissionregistration.k8s.io/v1"},
				{ID: "map"},
				{ID: "kyverno", Served: true, APIVersion: "kyverno.io/v1"},
				{ID: "gatekeeper", Served: true, APIVersion: "templates.gatekeeper.sh/v1"},
			},
			Policies: []Policy{labelsTemplateRead, ownerConstraintRead, requireTeamRead, limitPolicyRead},
			Bindings: []Binding{limitProdRead},
			Webhooks: []Webhook{{
				Resource: "validatingwebhookconfigurations", Kind: "ValidatingWebhookConfiguration", Name: "checks", Webhooks: 1,
				FailurePolicies: []string{"Fail"}, Targets: []string{"policy/webhook"}, Age: "—",
			}},
			Reports: []ReportSummary{{Namespace: "shop", Reports: 1, Fail: 2}},
		})
	})
	t.Run("200: a cluster without policy engines", func(t *testing.T) {
		c := newCluster(t, []res{{"apps", "v1", "deployments", "Deployment", true}})

		rec := serve(c, getOverview, "/overview")

		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "overview", body[Overview](t, rec), Overview{
			Engines:  []Engine{{ID: "vap"}, {ID: "map"}, {ID: "kyverno"}, {ID: "gatekeeper"}},
			Policies: []Policy{}, Bindings: []Binding{}, Webhooks: []Webhook{}, Reports: []ReportSummary{},
		})
	})
	t.Run("200: webhook configurations of one kind the credential may not list", func(t *testing.T) {
		c := newCluster(t, everyEngine, checksWebhook)
		c.cs.PrependReactor("list", "mutatingwebhookconfigurations", failWith(forbidden(groupNative, "mutatingwebhookconfigurations")))

		rec := serve(c, getOverview, "/overview")

		equal(t, "status", rec.Code, http.StatusOK)
		o := body[Overview](t, rec)
		equal(t, "webhooks", o.Webhooks, []Webhook{{
			Resource: "validatingwebhookconfigurations", Kind: "ValidatingWebhookConfiguration", Name: "checks", Webhooks: 1,
			FailurePolicies: []string{"Fail"}, Targets: []string{"policy/webhook"}, Age: "—",
		}})
		equal(t, "webhooks error", []any{o.WebhooksError, o.WebhooksErrorReason, o.WebhooksErrorParams}, []any{
			forbiddenText(groupNative, "mutatingwebhookconfigurations"), "kubernetes.forbidden_cluster",
			reason.Params(forbiddenParams(groupNative, "mutatingwebhookconfigurations")),
		})
		equal(t, "engines", len(o.Engines), 4)
	})
	t.Run("200: no webhook configuration can be listed", func(t *testing.T) {
		c := newCluster(t, everyEngine, limitPolicy)
		for _, resource := range []string{"mutatingwebhookconfigurations", "validatingwebhookconfigurations"} {
			c.cs.PrependReactor("list", resource, failWith(forbidden(groupNative, resource)))
		}

		rec := serve(c, getOverview, "/overview")

		equal(t, "status", rec.Code, http.StatusOK)
		o := body[Overview](t, rec)
		equal(t, "webhooks", o.Webhooks, []Webhook{})
		equal(t, "webhooks error reason", o.WebhooksErrorReason, "kubernetes.forbidden_cluster")
		equal(t, "policies", len(o.Policies), 1)
	})
	t.Run("504: the request ended", func(t *testing.T) {
		c := newCluster(t, everyEngine)
		ctx, cancel := context.WithTimeout(context.Background(), 0)
		defer cancel()
		rec := httptest.NewRecorder()
		getOverview(rec, httptest.NewRequest(http.MethodGet, "/overview", nil).WithContext(ctx), c.ctx)

		equal(t, "status", rec.Code, http.StatusGatewayTimeout)
	})
	t.Run("502: discovery down", func(t *testing.T) {
		c := newCluster(t, everyEngine)
		c.breakDiscovery()

		rec := serve(c, getOverview, "/overview")

		equal(t, "status", rec.Code, http.StatusBadGateway)
		equal(t, "error", body[plugin.ErrorBody](t, rec), discoveryDown)
	})
}

// detail is a policy detail with the empty lists of a policy that has
// none of them.
func detail(p Policy) PolicyDetail {
	return PolicyDetail{Policy: p, PolicyRules: []Rule{}, BindingList: []Binding{}, Constraints: []Policy{}, ViolationList: []Violation{}}
}

func TestGETPolicy(t *testing.T) {
	get := func(c *testCluster, target, group, resource, name string) *httptest.ResponseRecorder {
		return serve(c, getPolicy, target, "group", group, "resource", resource, "name", name)
	}

	t.Run("200: a ValidatingAdmissionPolicy with its rules and bindings", func(t *testing.T) {
		c := newCluster(t, everyEngine, limitPolicy, limitProd, otherProd)

		rec := get(c, "/policies/admissionregistration.k8s.io/validatingadmissionpolicies/limit", groupNative, "validatingadmissionpolicies", "limit")

		want := detail(limitPolicyRead)
		want.PolicyRules = []Rule{{Name: "validations[0]", Type: "validation", Detail: "object.spec.replicas <= 5", Message: "too many"}}
		want.BindingList = []Binding{limitProdRead}
		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "detail", body[PolicyDetail](t, rec), want)
	})
	t.Run("200: a MutatingAdmissionPolicy with its mutations and bindings", func(t *testing.T) {
		c := newCluster(t, []res{vapRes, vapBindingRes, mapRes, mapBindingRes}, mapDefaults, defaultsAll, limitProd)

		rec := get(c, "/policies/admissionregistration.k8s.io/mutatingadmissionpolicies/defaults", groupNative, "mutatingadmissionpolicies", "defaults")

		want := detail(Policy{
			Engine: "map", Group: groupNative, Resource: "mutatingadmissionpolicies", Kind: "MutatingAdmissionPolicy",
			APIVersion: "admissionregistration.k8s.io/v1beta1", Name: "defaults", Status: "Ready", Actions: []string{}, Rules: 1,
			Targets: []string{}, Bindings: ptr(1), Age: "—",
		})
		want.PolicyRules = []Rule{{Name: "mutations[0]", Type: "JSONPatch", Detail: "[]"}}
		want.BindingList = []Binding{{
			Engine: "map", Resource: "mutatingadmissionpolicybindings", Kind: "MutatingAdmissionPolicyBinding",
			APIVersion: "admissionregistration.k8s.io/v1beta1", Name: "defaults-all", Policy: "defaults", Actions: []string{}, Age: "—",
		}}
		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "detail", body[PolicyDetail](t, rec), want)
	})
	t.Run("200: a Kyverno Policy with its violations", func(t *testing.T) {
		c := newCluster(t, everyEngine, localPolicy, requireTeam, shopReport)

		rec := get(c, "/policies/kyverno.io/policies/local?ns=shop", groupKyverno, "policies", "local")

		want := detail(localPolicyRead)
		want.ViolationList = []Violation{{Namespace: "shop", Kind: "Pod", Name: "web-1", Message: "bad", Action: "fail"}}
		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "detail", body[PolicyDetail](t, rec), want)
	})
	t.Run("200: a ClusterPolicy asked for with a namespace", func(t *testing.T) {
		c := newCluster(t, everyEngine, requireTeam)

		rec := get(c, "/policies/kyverno.io/clusterpolicies/require-team?ns=shop", groupKyverno, "clusterpolicies", "require-team")

		want := detail(requireTeamRead)
		want.Violations = ptr(int64(0))
		want.PolicyRules = []Rule{{Name: "check", Type: "validate", Message: "Audit: label team required"}}
		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "detail", body[PolicyDetail](t, rec), want)
	})
	t.Run("200: a Kyverno policy whose reports cannot be listed has unknown violations", func(t *testing.T) {
		c := newCluster(t, everyEngine, localPolicy, shopReport)
		c.forbid(reportRes)

		rec := get(c, "/policies/kyverno.io/policies/local?ns=shop", groupKyverno, "policies", "local")

		p := localPolicyRead
		p.Violations = nil
		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "detail", body[PolicyDetail](t, rec), detail(p))
	})
	t.Run("200: a ConstraintTemplate with its rego and constraints", func(t *testing.T) {
		c := newCluster(t, everyEngine, labelsTemplate, ownerConstraint)

		rec := get(c, "/policies/templates.gatekeeper.sh/constrainttemplates/k8srequiredlabels", groupTemplates, "constrainttemplates", "k8srequiredlabels")

		want := detail(labelsTemplateRead)
		want.PolicyRules = []Rule{{Name: "admission.k8s.gatekeeper.sh", Type: "rego", Detail: "package x"}}
		want.Constraints = []Policy{ownerConstraintRead}
		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "detail", body[PolicyDetail](t, rec), want)
	})
	t.Run("200: a constraint with its violations", func(t *testing.T) {
		c := newCluster(t, everyEngine, ownerConstraint)

		rec := get(c, "/policies/constraints.gatekeeper.sh/k8srequiredlabels/owner", groupConstraints, "k8srequiredlabels", "owner")

		want := detail(ownerConstraintRead)
		want.ViolationList = ownerViolations
		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "detail", body[PolicyDetail](t, rec), want)
	})
	t.Run("200: a constraint with more violations than a detail shows", func(t *testing.T) {
		many := []any{}
		for i := range 201 {
			many = append(many, map[string]any{"kind": "Namespace", "name": fmt.Sprintf("ns-%d", i)})
		}
		c := newCluster(t, everyEngine, constraintRes.object("", "owner", map[string]any{"status": map[string]any{"violations": many}}))

		rec := get(c, "/policies/constraints.gatekeeper.sh/k8srequiredlabels/owner", groupConstraints, "k8srequiredlabels", "owner")

		got := body[PolicyDetail](t, rec)
		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "violations shown", len(got.ViolationList), 200)
		equal(t, "truncated", got.Truncated, true)
	})
	// The bindings of a native policy are read to count them; a credential
	// that may not list them makes the policy's bindings unknown, not zero.
	t.Run("200: a ValidatingAdmissionPolicy whose bindings cannot be listed has unknown bindings", func(t *testing.T) {
		c := newCluster(t, everyEngine, limitPolicy, limitProd)
		c.forbid(vapBindingRes)
		rec := get(c, "/policies/admissionregistration.k8s.io/validatingadmissionpolicies/limit", groupNative, "validatingadmissionpolicies", "limit")

		want := detail(limitPolicyRead)
		want.Status, want.Actions, want.Bindings = "Unknown", []string{}, nil
		want.PolicyRules = []Rule{{Name: "validations[0]", Type: "validation", Detail: "object.spec.replicas <= 5", Message: "too many"}}
		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "detail", body[PolicyDetail](t, rec), want)
	})
	t.Run("200: a ValidatingAdmissionPolicy with an empty binding list is unbound", func(t *testing.T) {
		c := newCluster(t, []res{vapRes, vapBindingRes}, limitPolicy)
		rec := get(c, "/policies/admissionregistration.k8s.io/validatingadmissionpolicies/limit", groupNative, "validatingadmissionpolicies", "limit")

		want := detail(limitPolicyRead)
		want.Status, want.Actions, want.Bindings = "Unbound", []string{}, ptr(0)
		want.PolicyRules = []Rule{{Name: "validations[0]", Type: "validation", Detail: "object.spec.replicas <= 5", Message: "too many"}}
		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "detail", body[PolicyDetail](t, rec), want)
	})
	t.Run("200: a MutatingAdmissionPolicy whose bindings cannot be listed has unknown bindings", func(t *testing.T) {
		c := newCluster(t, []res{mapRes, mapBindingRes}, mapDefaults, defaultsAll)
		c.forbid(mapBindingRes)
		rec := get(c, "/policies/admissionregistration.k8s.io/mutatingadmissionpolicies/defaults", groupNative, "mutatingadmissionpolicies", "defaults")

		want := detail(Policy{
			Engine: "map", Group: groupNative, Resource: "mutatingadmissionpolicies", Kind: "MutatingAdmissionPolicy",
			APIVersion: "admissionregistration.k8s.io/v1beta1", Name: "defaults", Status: "Unknown", Actions: []string{}, Rules: 1,
			Targets: []string{}, Bindings: nil, Age: "—",
		})
		want.PolicyRules = []Rule{{Name: "mutations[0]", Type: "JSONPatch", Detail: "[]"}}
		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "detail", body[PolicyDetail](t, rec), want)
	})
	t.Run("200: a MutatingAdmissionPolicy with an empty binding list is unbound", func(t *testing.T) {
		c := newCluster(t, []res{mapRes, mapBindingRes}, mapDefaults)
		rec := get(c, "/policies/admissionregistration.k8s.io/mutatingadmissionpolicies/defaults", groupNative, "mutatingadmissionpolicies", "defaults")

		want := detail(Policy{
			Engine: "map", Group: groupNative, Resource: "mutatingadmissionpolicies", Kind: "MutatingAdmissionPolicy",
			APIVersion: "admissionregistration.k8s.io/v1beta1", Name: "defaults", Status: "Unbound", Actions: []string{}, Rules: 1,
			Targets: []string{}, Bindings: ptr(0), Age: "—",
		})
		want.PolicyRules = []Rule{{Name: "mutations[0]", Type: "JSONPatch", Detail: "[]"}}
		equal(t, "status", rec.Code, http.StatusOK)
		equal(t, "detail", body[PolicyDetail](t, rec), want)
	})
	t.Run("400: a resource that is not a policy", func(t *testing.T) {
		c := newCluster(t, everyEngine)

		rec := get(c, "/policies/apps/deployments/web", "apps", "deployments", "web")

		equal(t, "status", rec.Code, http.StatusBadRequest)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: "deployments.apps is not an admission policy resource", Code: "bad_request",
			Reason: "admission.not_policy", Params: map[string]any{"group": "apps", "resource": "deployments"},
		})
	})
	t.Run("400: an invalid namespace", func(t *testing.T) {
		c := newCluster(t, everyEngine)

		rec := get(c, "/policies/kyverno.io/policies/local?ns=Bad_NS", groupKyverno, "policies", "local")

		equal(t, "status", rec.Code, http.StatusBadRequest)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: `"Bad_NS" is not a valid namespace name`, Code: "bad_request",
			Reason: "admission.invalid_namespace", Params: map[string]any{"value": "Bad_NS"},
		})
	})
	t.Run("403: the constraints of a template the credential may not list", func(t *testing.T) {
		c := newCluster(t, everyEngine, labelsTemplate, ownerConstraint)
		c.forbid(constraintRes)

		rec := get(c, "/policies/templates.gatekeeper.sh/constrainttemplates/k8srequiredlabels", groupTemplates, "constrainttemplates", "k8srequiredlabels")

		equal(t, "status", rec.Code, http.StatusForbidden)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: forbiddenText(groupConstraints, "k8srequiredlabels"), Code: "kubernetes",
			Reason: "kubernetes.forbidden_cluster", Params: forbiddenParams(groupConstraints, "k8srequiredlabels"),
		})
	})
	t.Run("404: a policy that does not exist", func(t *testing.T) {
		c := newCluster(t, everyEngine)

		rec := get(c, "/policies/kyverno.io/clusterpolicies/missing", groupKyverno, "clusterpolicies", "missing")

		equal(t, "status", rec.Code, http.StatusNotFound)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: `clusterpolicies.kyverno.io "missing" not found`, Code: "kubernetes",
		})
	})
	t.Run("503: a policy resource the cluster does not serve", func(t *testing.T) {
		c := newCluster(t, everyEngine)

		rec := get(c, "/policies/admissionregistration.k8s.io/mutatingadmissionpolicies/defaults", groupNative, "mutatingadmissionpolicies", "defaults")

		equal(t, "status", rec.Code, http.StatusServiceUnavailable)
		equal(t, "error", body[plugin.ErrorBody](t, rec), plugin.ErrorBody{
			Error: "the cluster does not serve mutatingadmissionpolicies.admissionregistration.k8s.io", Code: "capability_unavailable",
			Reason: "admission.not_served", Params: map[string]any{"group": groupNative, "resource": "mutatingadmissionpolicies"},
		})
	})
	t.Run("502: discovery down", func(t *testing.T) {
		c := newCluster(t, everyEngine)
		c.breakDiscovery()

		rec := get(c, "/policies/kyverno.io/clusterpolicies/require-team", groupKyverno, "clusterpolicies", "require-team")

		equal(t, "status", rec.Code, http.StatusBadGateway)
		equal(t, "error", body[plugin.ErrorBody](t, rec), discoveryDown)
	})
}
