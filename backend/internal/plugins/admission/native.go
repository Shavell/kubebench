package admission

import (
	"context"
	"fmt"
	"strings"

	admissionv1 "k8s.io/api/admissionregistration/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"kubebench/internal/kube"
)

// nativeEngine names the policy and binding resources of the Kubernetes
// admission policies.
type nativeEngine struct {
	id, policies, bindings string
}

var (
	vap      = nativeEngine{engineVAP, "validatingadmissionpolicies", "validatingadmissionpolicybindings"}
	mutating = nativeEngine{engineMAP, "mutatingadmissionpolicies", "mutatingadmissionpolicybindings"}
)

// ruleTargets renders matchConstraints.resourceRules as "group/resource"
// ("resource" for the core group).
func ruleTargets(obj map[string]any, path ...string) []string {
	var out []string
	for _, rule := range objects(obj, path...) {
		groups := stringList(rule, "apiGroups")
		for _, res := range stringList(rule, "resources") {
			if len(groups) == 0 {
				out = append(out, res)
			}
			for _, g := range groups {
				if g == "" {
					out = append(out, res)
				} else {
					out = append(out, g+"/"+res)
				}
			}
		}
	}
	return unique(out)
}

func toBinding(e nativeEngine, info resourceInfo, obj map[string]any) Binding {
	b := Binding{
		Engine: e.id, Resource: e.bindings, Kind: info.Kind, APIVersion: info.apiVersion(),
		Name: str(obj, "metadata", "name"), Policy: str(obj, "spec", "policyName"),
		Actions: unique(stringList(obj, "spec", "validationActions")), Age: age(obj),
	}
	if ref := object(obj, "spec", "paramRef"); ref != nil {
		switch {
		case str(ref, "name") != "" && str(ref, "namespace") != "":
			b.ParamRef = str(ref, "namespace") + "/" + str(ref, "name")
		case str(ref, "name") != "":
			b.ParamRef = str(ref, "name")
		default:
			b.ParamRef = "selector"
		}
	}
	m := object(obj, "spec", "matchResources")
	b.Scoped = len(object(m, "namespaceSelector")) > 0 || len(object(m, "objectSelector")) > 0 ||
		len(objects(m, "resourceRules")) > 0 || len(objects(m, "excludeResourceRules")) > 0
	return b
}

func toNativePolicy(e nativeEngine, info resourceInfo, obj map[string]any, bindings []Binding, bindingsKnown bool) Policy {
	p := Policy{
		Engine: e.id, Group: groupNative, Resource: e.policies, Kind: info.Kind, APIVersion: info.apiVersion(),
		Name: str(obj, "metadata", "name"), Targets: ruleTargets(obj, "spec", "matchConstraints", "resourceRules"),
		Age: age(obj),
	}
	if e.id == engineVAP {
		p.Rules = len(objects(obj, "spec", "validations"))
	} else {
		p.Rules = len(objects(obj, "spec", "mutations"))
	}
	p.Actions, p.Status = []string{}, stateUnknown
	if bindingsKnown {
		n := 0
		var actions []string
		for _, b := range bindings {
			if b.Policy == p.Name {
				n++
				actions = append(actions, b.Actions...)
			}
		}
		p.Bindings, p.Actions = &n, unique(actions)
		p.Status = stateReady
		if n == 0 {
			p.Status = stateUnbound
		}
	}
	var warnings []string
	for _, w := range objects(obj, "status", "typeChecking", "expressionWarnings") {
		warnings = append(warnings, fmt.Sprintf("%s: %s", str(w, "fieldRef"), str(w, "warning")))
	}
	p.Message = strings.Join(warnings, "; ")
	return p
}

// nativeRules are a policy's CEL validations or mutations.
func nativeRules(e nativeEngine, obj map[string]any) []Rule {
	out := []Rule{}
	if e.id == engineVAP {
		for i, v := range objects(obj, "spec", "validations") {
			msg := str(v, "message")
			if msg == "" {
				msg = str(v, "messageExpression")
			}
			out = append(out, Rule{Name: fmt.Sprintf("validations[%d]", i), Type: "validation", Detail: str(v, "expression"), Message: msg})
		}
		return out
	}
	for i, m := range objects(obj, "spec", "mutations") {
		t := str(m, "patchType")
		expr := str(m, "applyConfiguration", "expression")
		if expr == "" {
			expr = str(m, "jsonPatch", "expression")
		}
		out = append(out, Rule{Name: fmt.Sprintf("mutations[%d]", i), Type: t, Detail: expr})
	}
	return out
}

// listNativeBindings lists one engine's bindings; an error means the
// bindings are unknown, while a missing binding resource means none.
func listNativeBindings(ctx context.Context, rt *kube.Runtime, cat catalog, e nativeEngine) ([]Binding, error) {
	binfo, ok := cat.get(groupNative, e.bindings)
	if !ok {
		return nil, nil
	}
	list, err := rt.Dyn.Resource(binfo.GVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	var bindings []Binding
	for _, item := range list.Items {
		bindings = append(bindings, toBinding(e, binfo, item.Object))
	}
	return bindings, nil
}

// listNative lists one engine's policies and bindings; served is false when
// the cluster does not serve its policy resource.
func listNative(ctx context.Context, rt *kube.Runtime, cat catalog, e nativeEngine) (eng Engine, policies []Policy, bindings []Binding) {
	eng = Engine{ID: e.id}
	pinfo, ok := cat.get(groupNative, e.policies)
	if !ok {
		return eng, nil, nil
	}
	eng.Served, eng.APIVersion = true, pinfo.apiVersion()
	bindings, err := listNativeBindings(ctx, rt, cat, e)
	if err != nil {
		setError(&eng, err)
		return eng, nil, nil
	}
	list, err := rt.Dyn.Resource(pinfo.GVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		setError(&eng, err)
		return eng, nil, nil
	}
	for _, item := range list.Items {
		policies = append(policies, toNativePolicy(e, pinfo, item.Object, bindings, true))
	}
	return eng, policies, bindings
}

// webhookTarget is where a webhook sends its reviews: "service ns/name" or
// the URL's host.
func webhookTarget(cc admissionv1.WebhookClientConfig) string {
	if cc.Service != nil {
		return cc.Service.Namespace + "/" + cc.Service.Name
	}
	if cc.URL != nil {
		u := *cc.URL
		if i := strings.Index(u, "://"); i >= 0 {
			u = u[i+3:]
		}
		if i := strings.IndexAny(u, "/?"); i >= 0 {
			u = u[:i]
		}
		return u
	}
	return ""
}

func failurePolicy(p *admissionv1.FailurePolicyType) string {
	if p == nil {
		return string(admissionv1.Fail) // the v1 default
	}
	return string(*p)
}

// listWebhooks lists the mutating and validating webhook configurations.
// The two lists fail on their own: the webhooks of one that could be read
// are returned with the first error.
func listWebhooks(ctx context.Context, rt *kube.Runtime) ([]Webhook, error) {
	out := []Webhook{}
	mutatingList, mutatingErr := rt.CS.AdmissionregistrationV1().MutatingWebhookConfigurations().List(ctx, metav1.ListOptions{})
	if mutatingErr == nil {
		for _, c := range mutatingList.Items {
			w := Webhook{Resource: "mutatingwebhookconfigurations", Kind: "MutatingWebhookConfiguration", Name: c.Name,
				Webhooks: len(c.Webhooks), Age: kube.FormatAge(c.CreationTimestamp.Time)}
			var policies, targets []string
			for _, h := range c.Webhooks {
				policies, targets = append(policies, failurePolicy(h.FailurePolicy)), append(targets, webhookTarget(h.ClientConfig))
			}
			w.FailurePolicies, w.Targets = unique(policies), unique(targets)
			out = append(out, w)
		}
	}
	validatingList, validatingErr := rt.CS.AdmissionregistrationV1().ValidatingWebhookConfigurations().List(ctx, metav1.ListOptions{})
	if validatingErr == nil {
		for _, c := range validatingList.Items {
			w := Webhook{Resource: "validatingwebhookconfigurations", Kind: "ValidatingWebhookConfiguration", Name: c.Name,
				Webhooks: len(c.Webhooks), Age: kube.FormatAge(c.CreationTimestamp.Time)}
			var policies, targets []string
			for _, h := range c.Webhooks {
				policies, targets = append(policies, failurePolicy(h.FailurePolicy)), append(targets, webhookTarget(h.ClientConfig))
			}
			w.FailurePolicies, w.Targets = unique(policies), unique(targets)
			out = append(out, w)
		}
	}
	if mutatingErr != nil {
		return out, mutatingErr
	}
	return out, validatingErr
}
