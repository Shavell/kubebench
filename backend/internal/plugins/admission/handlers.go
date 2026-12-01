package admission

import (
	"net/http"
	"sort"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"

	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

// setError records why an engine's list failed.
func setError(e *Engine, err error) {
	err = plugin.ForbiddenReason(err)
	e.Error = err.Error()
	if code, params, ok := reason.Of(err); ok {
		e.ErrorReason, e.ErrorParams = code.String(), params
	}
}

func sortPolicies(ps []Policy) {
	sort.SliceStable(ps, func(i, j int) bool {
		a, b := ps[i], ps[j]
		if a.Engine != b.Engine {
			return a.Engine < b.Engine
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		return a.Name < b.Name
	})
}

// getOverview serves GET /overview: every engine's policies, the
// bindings, the webhook configurations and the policy report summaries.
// An engine whose list fails reports the error; the others are shown.
func getOverview(w http.ResponseWriter, r *http.Request, c *plugin.Context) {
	ctx := r.Context()
	cat, err := discover(c.Runtime.Discovery())
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	webhooks, err := listWebhooks(ctx, c.Runtime)
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	out := Overview{Policies: []Policy{}, Bindings: []Binding{}, Webhooks: webhooks, Reports: []ReportSummary{}}
	for _, e := range []nativeEngine{vap, mutating} {
		eng, policies, bindings := listNative(ctx, c.Runtime, cat, e)
		out.Engines = append(out.Engines, eng)
		out.Policies = append(out.Policies, policies...)
		out.Bindings = append(out.Bindings, bindings...)
	}
	eng, policies, reports, _ := listKyverno(ctx, c.Runtime, cat)
	out.Engines = append(out.Engines, eng)
	out.Policies = append(out.Policies, policies...)
	if reports != nil {
		out.Reports = reports
	}
	eng, policies = listGatekeeper(ctx, c.Runtime, cat)
	out.Engines = append(out.Engines, eng)
	out.Policies = append(out.Policies, policies...)
	sortPolicies(out.Policies)
	sort.Slice(out.Bindings, func(i, j int) bool { return out.Bindings[i].Name < out.Bindings[j].Name })
	sort.Slice(out.Webhooks, func(i, j int) bool {
		if out.Webhooks[i].Kind != out.Webhooks[j].Kind {
			return out.Webhooks[i].Kind < out.Webhooks[j].Kind
		}
		return out.Webhooks[i].Name < out.Webhooks[j].Name
	})
	plugin.WriteJSON(w, out)
}

// policyResources are the resources getPolicy serves, by group; the
// constraints group serves any of its (per-template) resources.
var policyResources = map[string][]string{
	groupNative:    {vap.policies, mutating.policies},
	groupKyverno:   {"clusterpolicies", "policies"},
	groupTemplates: {"constrainttemplates"},
}

func isPolicyResource(group, resource string) bool {
	if group == groupConstraints {
		return true
	}
	for _, r := range policyResources[group] {
		if r == resource {
			return true
		}
	}
	return false
}

// getPolicy serves GET /policies/{group}/{resource}/{name}?ns=: one policy
// with its rules and, by engine, its bindings, constraints or violations.
func getPolicy(w http.ResponseWriter, r *http.Request, c *plugin.Context) {
	ctx := r.Context()
	group, resource, name, ns := r.PathValue("group"), r.PathValue("resource"), r.PathValue("name"), r.URL.Query().Get("ns")
	if ns != "" && len(validation.IsDNS1123Label(ns)) > 0 {
		plugin.WriteError(w, http.StatusBadRequest, plugin.CodeBadRequest, reason.New(reasonNamespace, reason.Params{"value": ns}))
		return
	}
	params := reason.Params{"group": group, "resource": resource}
	if !isPolicyResource(group, resource) {
		plugin.WriteError(w, http.StatusBadRequest, plugin.CodeBadRequest, reason.New(reasonNotPolicy, params))
		return
	}
	cat, err := discover(c.Runtime.Discovery())
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	info, ok := cat.get(group, resource)
	if !ok {
		plugin.WriteError(w, http.StatusServiceUnavailable, plugin.CodeCapabilityUnavailable, reason.New(reasonNotServed, params))
		return
	}
	if !info.Namespaced {
		ns = ""
	}
	obj, err := c.Runtime.Dyn.Resource(info.GVR).Namespace(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	d := PolicyDetail{PolicyRules: []Rule{}, BindingList: []Binding{}, Constraints: []Policy{}, ViolationList: []Violation{}}
	switch group {
	case groupNative:
		e := vap
		if resource == mutating.policies {
			e = mutating
		}
		_, _, bindings := listNative(ctx, c.Runtime, cat, e)
		d.Policy = toNativePolicy(e, info, obj.Object, bindings)
		d.PolicyRules = nativeRules(e, obj.Object)
		for _, b := range bindings {
			if b.Policy == name {
				d.BindingList = append(d.BindingList, b)
			}
		}
	case groupKyverno:
		d.Policy = toKyvernoPolicy(info, obj.Object)
		d.PolicyRules = kyvernoRules(obj.Object)
		_, failed, err := readReports(ctx, c.Runtime, cat)
		if err != nil {
			d.Violations = nil // unknown, not zero
			break
		}
		for _, res := range failed {
			if reportedFor(res, d.Policy) {
				d.ViolationList = append(d.ViolationList, res.violation)
			}
		}
		n := int64(len(d.ViolationList))
		d.Violations = &n
	case groupTemplates:
		d.Policy = toTemplate(info, obj.Object)
		for _, t := range objects(obj.Object, "spec", "targets") {
			d.PolicyRules = append(d.PolicyRules, Rule{Name: str(t, "target"), Type: "rego", Detail: str(t, "rego")})
		}
		for _, ci := range cat.constraints() {
			if ci.Kind != constraintKind(obj.Object) {
				continue
			}
			list, err := c.Runtime.Dyn.Resource(ci.GVR).List(ctx, metav1.ListOptions{})
			if err != nil {
				plugin.WriteK8sError(w, err)
				return
			}
			for _, item := range list.Items {
				d.Constraints = append(d.Constraints, toConstraint(ci, item.Object))
			}
		}
		sortPolicies(d.Constraints)
		n := len(d.Constraints)
		d.Policy.Constraints = &n
	case groupConstraints:
		d.Policy = toConstraint(info, obj.Object)
		d.ViolationList = constraintViolations(obj.Object)
	}
	if len(d.ViolationList) > maxViolations {
		d.ViolationList, d.Truncated = d.ViolationList[:maxViolations], true
	}
	plugin.WriteJSON(w, d)
}
