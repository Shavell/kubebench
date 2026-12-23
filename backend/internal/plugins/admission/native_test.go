package admission

import (
	"testing"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"kubebench/internal/reason"
)

func TestRuleTargets(t *testing.T) {
	rules := func(rs ...map[string]any) map[string]any {
		items := []any{}
		for _, r := range rs {
			items = append(items, r)
		}
		return map[string]any{"resourceRules": items}
	}
	t.Run("a rule of a named group", func(t *testing.T) {
		obj := rules(map[string]any{"apiGroups": []any{"apps"}, "resources": []any{"deployments", "statefulsets"}})
		equal(t, "targets", ruleTargets(obj, "resourceRules"), []string{"apps/deployments", "apps/statefulsets"})
	})
	t.Run("a rule of the core group", func(t *testing.T) {
		obj := rules(map[string]any{"apiGroups": []any{""}, "resources": []any{"pods"}})
		equal(t, "targets", ruleTargets(obj, "resourceRules"), []string{"pods"})
	})
	t.Run("a rule without apiGroups", func(t *testing.T) {
		obj := rules(map[string]any{"resources": []any{"pods"}})
		equal(t, "targets", ruleTargets(obj, "resourceRules"), []string{"pods"})
	})
	t.Run("two rules naming the same resource", func(t *testing.T) {
		obj := rules(
			map[string]any{"apiGroups": []any{"", "apps"}, "resources": []any{"pods"}},
			map[string]any{"apiGroups": []any{""}, "resources": []any{"pods"}},
		)
		equal(t, "targets", ruleTargets(obj, "resourceRules"), []string{"pods", "apps/pods"})
	})
	t.Run("no rules", func(t *testing.T) {
		equal(t, "targets", ruleTargets(map[string]any{}, "resourceRules"), []string{})
	})
}

func bindingObject(spec map[string]any) map[string]any {
	return map[string]any{"metadata": map[string]any{"name": "limit-prod"}, "spec": spec}
}

func TestToBinding(t *testing.T) {
	t.Run("a binding with every field set", func(t *testing.T) {
		obj := bindingObject(map[string]any{
			"policyName": "limit", "validationActions": []any{"Deny", "Audit", "Deny"},
			"paramRef":       map[string]any{"namespace": "config", "name": "limits"},
			"matchResources": map[string]any{"namespaceSelector": map[string]any{"matchLabels": map[string]any{"env": "prod"}}},
		})
		equal(t, "binding", toBinding(vap, vapBindingRes.info(), obj), Binding{
			Engine: "vap", Resource: "validatingadmissionpolicybindings", Kind: "ValidatingAdmissionPolicyBinding",
			APIVersion: "admissionregistration.k8s.io/v1", Name: "limit-prod", Policy: "limit", Actions: []string{"Deny", "Audit"},
			ParamRef: "config/limits", Scoped: true, Age: "—",
		})
	})
	t.Run("a mutating binding without actions or params", func(t *testing.T) {
		obj := bindingObject(map[string]any{"policyName": "defaults"})
		equal(t, "binding", toBinding(mutating, mapBindingRes.info(), obj), Binding{
			Engine: "map", Resource: "mutatingadmissionpolicybindings", Kind: "MutatingAdmissionPolicyBinding",
			APIVersion: "admissionregistration.k8s.io/v1beta1", Name: "limit-prod", Policy: "defaults", Actions: []string{}, Age: "—",
		})
	})
	t.Run("a paramRef by name only", func(t *testing.T) {
		obj := bindingObject(map[string]any{"paramRef": map[string]any{"name": "limits"}})
		equal(t, "paramRef", toBinding(vap, vapBindingRes.info(), obj).ParamRef, "limits")
	})
	t.Run("a paramRef by selector", func(t *testing.T) {
		obj := bindingObject(map[string]any{"paramRef": map[string]any{"selector": map[string]any{}}})
		equal(t, "paramRef", toBinding(vap, vapBindingRes.info(), obj).ParamRef, "selector")
	})
	t.Run("matchResources with an objectSelector", func(t *testing.T) {
		obj := bindingObject(map[string]any{"matchResources": map[string]any{"objectSelector": map[string]any{"matchLabels": map[string]any{"a": "b"}}}})
		equal(t, "scoped", toBinding(vap, vapBindingRes.info(), obj).Scoped, true)
	})
	t.Run("matchResources with resourceRules", func(t *testing.T) {
		obj := bindingObject(map[string]any{"matchResources": map[string]any{"resourceRules": []any{map[string]any{"resources": []any{"pods"}}}}})
		equal(t, "scoped", toBinding(vap, vapBindingRes.info(), obj).Scoped, true)
	})
	t.Run("matchResources with excludeResourceRules", func(t *testing.T) {
		obj := bindingObject(map[string]any{"matchResources": map[string]any{"excludeResourceRules": []any{map[string]any{"resources": []any{"pods"}}}}})
		equal(t, "scoped", toBinding(vap, vapBindingRes.info(), obj).Scoped, true)
	})
	t.Run("matchResources with the API server's empty selectors", func(t *testing.T) {
		obj := bindingObject(map[string]any{"matchResources": map[string]any{
			"matchPolicy": "Equivalent", "namespaceSelector": map[string]any{}, "objectSelector": map[string]any{},
		}})
		equal(t, "scoped", toBinding(vap, vapBindingRes.info(), obj).Scoped, false)
	})
	t.Run("no matchResources", func(t *testing.T) {
		equal(t, "scoped", toBinding(vap, vapBindingRes.info(), bindingObject(map[string]any{})).Scoped, false)
	})
}

func vapObject(spec, status map[string]any) map[string]any {
	return map[string]any{"metadata": map[string]any{"name": "limit"}, "spec": spec, "status": status}
}

func TestToNativePolicy(t *testing.T) {
	limitSpec := map[string]any{
		"matchConstraints": map[string]any{"resourceRules": []any{map[string]any{"apiGroups": []any{"apps"}, "resources": []any{"deployments"}}}},
		"validations":      []any{map[string]any{"expression": "true"}, map[string]any{"expression": "false"}},
	}
	t.Run("a policy with two bindings", func(t *testing.T) {
		bindings := []Binding{
			{Name: "a", Policy: "limit", Actions: []string{"Deny"}},
			{Name: "b", Policy: "limit", Actions: []string{"Warn", "Deny"}},
			{Name: "c", Policy: "other", Actions: []string{"Audit"}},
		}
		equal(t, "policy", toNativePolicy(vap, vapRes.info(), vapObject(limitSpec, nil), bindings, true), Policy{
			Engine: "vap", Group: groupNative, Resource: "validatingadmissionpolicies", Kind: "ValidatingAdmissionPolicy",
			APIVersion: "admissionregistration.k8s.io/v1", Name: "limit", Status: "Ready", Actions: []string{"Deny", "Warn"},
			Rules: 2, Targets: []string{"apps/deployments"}, Bindings: ptr(2), Age: "—",
		})
	})
	t.Run("a policy without bindings and with type-checking warnings", func(t *testing.T) {
		status := map[string]any{"typeChecking": map[string]any{"expressionWarnings": []any{
			map[string]any{"fieldRef": "spec.validations[0].expression", "warning": "no such key"},
			map[string]any{"fieldRef": "spec.validations[1].expression", "warning": "always false"},
		}}}
		equal(t, "policy", toNativePolicy(vap, vapRes.info(), vapObject(limitSpec, status), nil, true), Policy{
			Engine: "vap", Group: groupNative, Resource: "validatingadmissionpolicies", Kind: "ValidatingAdmissionPolicy",
			APIVersion: "admissionregistration.k8s.io/v1", Name: "limit", Status: "Unbound",
			Message: "spec.validations[0].expression: no such key; spec.validations[1].expression: always false",
			Actions: []string{}, Rules: 2, Targets: []string{"apps/deployments"}, Bindings: ptr(0), Age: "—",
		})
	})
	t.Run("a mutating policy counts its mutations", func(t *testing.T) {
		obj := vapObject(map[string]any{"mutations": []any{map[string]any{}}, "validations": []any{map[string]any{}, map[string]any{}}}, nil)
		equal(t, "rules", toNativePolicy(mutating, mapRes.info(), obj, nil, true).Rules, 1)
	})
}

func TestNativeRules(t *testing.T) {
	t.Run("validations with a message and a message expression", func(t *testing.T) {
		obj := vapObject(map[string]any{"validations": []any{
			map[string]any{"expression": "object.spec.replicas <= 5", "message": "too many"},
			map[string]any{"expression": "has(object.metadata.labels)", "messageExpression": "'labels: ' + object.metadata.name"},
		}}, nil)
		equal(t, "rules", nativeRules(vap, obj), []Rule{
			{Name: "validations[0]", Type: "validation", Detail: "object.spec.replicas <= 5", Message: "too many"},
			{Name: "validations[1]", Type: "validation", Detail: "has(object.metadata.labels)", Message: "'labels: ' + object.metadata.name"},
		})
	})
	t.Run("an apply configuration and a JSON patch", func(t *testing.T) {
		obj := vapObject(map[string]any{"mutations": []any{
			map[string]any{"patchType": "ApplyConfiguration", "applyConfiguration": map[string]any{"expression": "Object{}"}},
			map[string]any{"patchType": "JSONPatch", "jsonPatch": map[string]any{"expression": "[JSONPatch{}]"}},
		}}, nil)
		equal(t, "rules", nativeRules(mutating, obj), []Rule{
			{Name: "mutations[0]", Type: "ApplyConfiguration", Detail: "Object{}"},
			{Name: "mutations[1]", Type: "JSONPatch", Detail: "[JSONPatch{}]"},
		})
	})
	t.Run("a policy without validations", func(t *testing.T) {
		equal(t, "rules", nativeRules(vap, vapObject(map[string]any{}, nil)), []Rule{})
	})
}

func TestWebhookTarget(t *testing.T) {
	t.Run("a Service", func(t *testing.T) {
		cc := admissionv1.WebhookClientConfig{Service: &admissionv1.ServiceReference{Namespace: "kyverno", Name: "kyverno-svc"}}
		equal(t, "target", webhookTarget(cc), "kyverno/kyverno-svc")
	})
	t.Run("a URL with a port, path and query", func(t *testing.T) {
		url := "https://hooks.example.com:8443/validate?x=1"
		equal(t, "target", webhookTarget(admissionv1.WebhookClientConfig{URL: &url}), "hooks.example.com:8443")
	})
	t.Run("a URL with only a host", func(t *testing.T) {
		url := "https://hooks.example.com"
		equal(t, "target", webhookTarget(admissionv1.WebhookClientConfig{URL: &url}), "hooks.example.com")
	})
	t.Run("a URL without a scheme", func(t *testing.T) {
		url := "hooks.example.com?x=1"
		equal(t, "target", webhookTarget(admissionv1.WebhookClientConfig{URL: &url}), "hooks.example.com")
	})
	t.Run("neither", func(t *testing.T) {
		equal(t, "target", webhookTarget(admissionv1.WebhookClientConfig{}), "")
	})
}

func TestFailurePolicy(t *testing.T) {
	t.Run("Ignore", func(t *testing.T) {
		p := admissionv1.Ignore
		equal(t, "policy", failurePolicy(&p), "Ignore")
	})
	t.Run("unset", func(t *testing.T) {
		equal(t, "policy", failurePolicy(nil), "Fail")
	})
}

type nativeResult struct {
	Engine   Engine
	Policies []Policy
	Bindings []Binding
}

func TestListNative(t *testing.T) {
	limit := vapRes.object("", "limit", map[string]any{"spec": map[string]any{}})
	limitProd := vapBindingRes.object("", "limit-prod", map[string]any{"spec": map[string]any{"policyName": "limit", "validationActions": []any{"Deny"}}})
	limitProdRead := Binding{
		Engine: "vap", Resource: "validatingadmissionpolicybindings", Kind: "ValidatingAdmissionPolicyBinding",
		APIVersion: "admissionregistration.k8s.io/v1", Name: "limit-prod", Policy: "limit", Actions: []string{"Deny"}, Age: "—",
	}
	limitRead := func(status string, bindings int, actions ...string) Policy {
		return Policy{
			Engine: "vap", Group: groupNative, Resource: "validatingadmissionpolicies", Kind: "ValidatingAdmissionPolicy",
			APIVersion: "admissionregistration.k8s.io/v1", Name: "limit", Status: status, Actions: append([]string{}, actions...),
			Targets: []string{}, Bindings: ptr(bindings), Age: "—",
		}
	}
	served := Engine{ID: "vap", Served: true, APIVersion: "admissionregistration.k8s.io/v1"}
	run := func(c *testCluster) nativeResult {
		e, p, b := listNative(t.Context(), c.ctx.Runtime, c.catalog(t), vap)
		return nativeResult{e, p, b}
	}

	t.Run("a policy and its binding", func(t *testing.T) {
		c := newCluster(t, []res{vapRes, vapBindingRes}, limit, limitProd)
		equal(t, "native", run(c), nativeResult{served, []Policy{limitRead("Ready", 1, "Deny")}, []Binding{limitProdRead}})
	})
	t.Run("policies served without bindings", func(t *testing.T) {
		c := newCluster(t, []res{vapRes}, limit)
		equal(t, "native", run(c), nativeResult{served, []Policy{limitRead("Unbound", 0)}, nil})
	})
	t.Run("policies not served", func(t *testing.T) {
		c := newCluster(t, []res{clusterPolRes})
		equal(t, "native", run(c), nativeResult{Engine: Engine{ID: "vap"}})
	})
	t.Run("bindings the credential may not list", func(t *testing.T) {
		c := newCluster(t, []res{vapRes, vapBindingRes}, limit, limitProd)
		c.forbid(vapBindingRes)
		withError := served
		withError.Error = forbiddenText(groupNative, vapBindingRes.resource)
		withError.ErrorReason, withError.ErrorParams = "kubernetes.forbidden_cluster", reason.Params(forbiddenParams(groupNative, vapBindingRes.resource))
		equal(t, "native", run(c), nativeResult{Engine: withError})
	})
	t.Run("policies that cannot be listed", func(t *testing.T) {
		c := newCluster(t, []res{vapRes, vapBindingRes}, limit, limitProd)
		c.fail(vapRes, errConnection)
		withError := served
		withError.Error = "connection refused"
		equal(t, "native", run(c), nativeResult{Engine: withError})
	})
}

func TestListWebhooks(t *testing.T) {
	ignore := admissionv1.Ignore
	url := "https://hooks.example.com/validate"
	svc := admissionv1.WebhookClientConfig{Service: &admissionv1.ServiceReference{Namespace: "policy", Name: "webhook"}}
	type result struct {
		Webhooks []Webhook
		Err      error
	}
	run := func(c *testCluster) result {
		ws, err := listWebhooks(t.Context(), c.ctx.Runtime)
		return result{ws, err}
	}

	t.Run("a mutating and a validating configuration", func(t *testing.T) {
		c := newCluster(t, nil,
			&admissionv1.MutatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "defaults"}, Webhooks: []admissionv1.MutatingWebhook{
				{Name: "a", ClientConfig: svc}, {Name: "b", ClientConfig: svc},
			}},
			&admissionv1.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "checks"}, Webhooks: []admissionv1.ValidatingWebhook{
				{Name: "a", FailurePolicy: &ignore, ClientConfig: svc}, {Name: "b", ClientConfig: admissionv1.WebhookClientConfig{URL: &url}},
			}},
		)
		equal(t, "webhooks", run(c), result{Webhooks: []Webhook{
			{Resource: "mutatingwebhookconfigurations", Kind: "MutatingWebhookConfiguration", Name: "defaults", Webhooks: 2,
				FailurePolicies: []string{"Fail"}, Targets: []string{"policy/webhook"}, Age: "—"},
			{Resource: "validatingwebhookconfigurations", Kind: "ValidatingWebhookConfiguration", Name: "checks", Webhooks: 2,
				FailurePolicies: []string{"Ignore", "Fail"}, Targets: []string{"policy/webhook", "hooks.example.com"}, Age: "—"},
		}})
	})
	t.Run("a configuration without webhooks", func(t *testing.T) {
		c := newCluster(t, nil, &admissionv1.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "empty"}})
		equal(t, "webhooks", run(c), result{Webhooks: []Webhook{
			{Resource: "validatingwebhookconfigurations", Kind: "ValidatingWebhookConfiguration", Name: "empty",
				FailurePolicies: []string{}, Targets: []string{}, Age: "—"},
		}})
	})
	t.Run("no configurations", func(t *testing.T) {
		equal(t, "webhooks", run(newCluster(t, nil)), result{Webhooks: []Webhook{}})
	})
	// The other kind's configurations are still listed.
	t.Run("mutating configurations that cannot be listed", func(t *testing.T) {
		c := newCluster(t, nil, &admissionv1.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "empty"}})
		c.cs.PrependReactor("list", "mutatingwebhookconfigurations", failWith(errConnection))
		equal(t, "webhooks", run(c), result{Webhooks: []Webhook{
			{Resource: "validatingwebhookconfigurations", Kind: "ValidatingWebhookConfiguration", Name: "empty",
				FailurePolicies: []string{}, Targets: []string{}, Age: "—"},
		}, Err: errConnection})
	})
	t.Run("validating configurations that cannot be listed", func(t *testing.T) {
		c := newCluster(t, nil, &admissionv1.MutatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "empty"}})
		c.cs.PrependReactor("list", "validatingwebhookconfigurations", failWith(errConnection))
		equal(t, "webhooks", run(c), result{Webhooks: []Webhook{
			{Resource: "mutatingwebhookconfigurations", Kind: "MutatingWebhookConfiguration", Name: "empty",
				FailurePolicies: []string{}, Targets: []string{}, Age: "—"},
		}, Err: errConnection})
	})
}
