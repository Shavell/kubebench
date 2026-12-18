package admission

import (
	"context"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"kubebench/internal/kube"
)

// ruleType is a Kyverno rule's kind: validate, mutate, generate or
// verifyImages.
func ruleType(rule map[string]any) string {
	for _, t := range []string{"validate", "mutate", "generate", "verifyImages"} {
		if field(rule, t) != nil {
			return t
		}
	}
	return ""
}

// normalizeAction capitalizes Kyverno's failure actions ("enforce" was
// accepted by older versions).
func normalizeAction(a string) string {
	if a == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(a)
	return string(unicode.ToUpper(r)) + a[size:]
}

// ruleAction is what a failed validate rule does: its own failureAction,
// else the policy's validationFailureAction, else Audit (the default).
func ruleAction(obj, rule map[string]any) string {
	if a := str(rule, "validate", "failureAction"); a != "" {
		return normalizeAction(a)
	}
	if a := str(obj, "spec", "validationFailureAction"); a != "" {
		return normalizeAction(a)
	}
	return "Audit"
}

func ruleKinds(rule map[string]any) []string {
	kinds := stringList(rule, "match", "resources", "kinds")
	for _, key := range []string{"any", "all"} {
		for _, f := range objects(rule, "match", key) {
			kinds = append(kinds, stringList(f, "resources", "kinds")...)
		}
	}
	return kinds
}

// kyvernoStatus reads the Ready condition, or the ready flag of older
// versions.
func kyvernoStatus(obj map[string]any) (status, message string) {
	conds := conditions(obj, "status", "conditions")
	for _, c := range conds {
		if c.Type != "Ready" {
			continue
		}
		switch c.Status {
		case "True":
			return stateReady, ""
		case "False":
			return stateNotReady, c.Message
		}
		return stateUnknown, c.Message
	}
	if ready, ok := boolean(obj, "status", "ready"); ok {
		if ready {
			return stateReady, ""
		}
		return stateNotReady, ""
	}
	return stateUnknown, ""
}

func toKyvernoPolicy(info resourceInfo, obj map[string]any) Policy {
	p := Policy{
		Engine: engineKyverno, Group: groupKyverno, Resource: info.GVR.Resource, Kind: info.Kind, APIVersion: info.apiVersion(),
		Namespace: str(obj, "metadata", "namespace"), Name: str(obj, "metadata", "name"), Age: age(obj),
	}
	var actions, targets []string
	rules := objects(obj, "spec", "rules")
	for _, rule := range rules {
		if ruleType(rule) == "validate" {
			actions = append(actions, ruleAction(obj, rule))
		}
		targets = append(targets, ruleKinds(rule)...)
	}
	p.Rules, p.Actions, p.Targets = len(rules), unique(actions), unique(targets)
	p.Status, p.Message = kyvernoStatus(obj)
	zero := int64(0)
	p.Violations = &zero
	return p
}

func kyvernoRules(obj map[string]any) []Rule {
	out := []Rule{}
	for _, rule := range objects(obj, "spec", "rules") {
		r := Rule{Name: str(rule, "name"), Type: ruleType(rule), Detail: strings.Join(unique(ruleKinds(rule)), ", ")}
		if r.Type == "validate" {
			r.Message = ruleAction(obj, rule) + ": " + str(rule, "validate", "message")
		}
		out = append(out, r)
	}
	return out
}

// reportResult is a failed result of a policy report, kept for the
// violations of a policy detail.
type reportResult struct {
	policy    string // as the report names it: "name" or "namespace/name"
	reportNS  string
	violation Violation
}

// reportResources are the policy report resources, newest group first.
func reportResources(cat catalog) []resourceInfo {
	var out []resourceInfo
	for _, g := range []string{groupOpenReports, groupReports} {
		for _, res := range []string{"clusterpolicyreports", "policyreports", "clusterreports", "reports"} {
			if info, ok := cat.get(g, res); ok {
				out = append(out, info)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return out
}

// readReports sums the policy reports up per namespace and collects the
// failed results of Kyverno's policies.
func readReports(ctx context.Context, rt *kube.Runtime, cat catalog) ([]ReportSummary, []reportResult, error) {
	var items []unstructured.Unstructured
	for _, info := range reportResources(cat) {
		list, err := rt.Dyn.Resource(info.GVR).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, nil, err
		}
		items = append(items, list.Items...)
	}
	summaries, failed := summarizeReports(items)
	return summaries, failed, nil
}

// summarizeReports sums policy reports up per namespace and collects the
// failed results of Kyverno's policies: each resource a result names, or
// the report's scope.
func summarizeReports(items []unstructured.Unstructured) ([]ReportSummary, []reportResult) {
	byNS := map[string]*ReportSummary{}
	var failed []reportResult
	for _, item := range items {
		ns := item.GetNamespace()
		s := byNS[ns]
		if s == nil {
			s = &ReportSummary{Namespace: ns}
			byNS[ns] = s
		}
		s.Reports++
		sum := object(item.Object, "summary")
		for key, dst := range map[string]*int64{"pass": &s.Pass, "fail": &s.Fail, "warn": &s.Warn, "error": &s.Error, "skip": &s.Skip} {
			if n, ok := integer(sum, key); ok {
				*dst += n
			}
		}
		scope := object(item.Object, "scope")
		for _, res := range objects(item.Object, "results") {
			if src := str(res, "source"); (src != "" && src != "kyverno") || str(res, "result") != "fail" {
				continue
			}
			targets := objects(res, "resources")
			if len(targets) == 0 && scope != nil {
				targets = []map[string]any{scope}
			}
			for _, t := range targets {
				tns := str(t, "namespace")
				if tns == "" {
					tns = ns
				}
				failed = append(failed, reportResult{policy: str(res, "policy"), reportNS: ns, violation: Violation{
					Namespace: tns, Kind: str(t, "kind"), Name: str(t, "name"), Message: str(res, "message"),
					Action: "fail", Rule: str(res, "rule"),
				}})
			}
		}
	}
	out := make([]ReportSummary, 0, len(byNS))
	for _, s := range byNS {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Namespace < out[j].Namespace })
	return out, failed
}

// reportedFor reports whether a failed result belongs to policy p: a
// ClusterPolicy is named by its name, a Policy by "namespace/name" (or its
// name in a report of its own namespace).
func reportedFor(r reportResult, p Policy) bool {
	if p.Namespace == "" {
		return r.policy == p.Name
	}
	return r.policy == p.Namespace+"/"+p.Name || (r.policy == p.Name && r.reportNS == p.Namespace)
}

// listKyverno lists the ClusterPolicies and Policies with their failed
// report results counted, and the report summaries.
func listKyverno(ctx context.Context, rt *kube.Runtime, cat catalog) (eng Engine, policies []Policy, reports []ReportSummary, failed []reportResult) {
	eng = Engine{ID: engineKyverno}
	var infos []resourceInfo
	for _, res := range []string{"clusterpolicies", "policies"} {
		if info, ok := cat.get(groupKyverno, res); ok {
			infos = append(infos, info)
		}
	}
	if len(infos) == 0 {
		return eng, nil, nil, nil
	}
	eng.Served, eng.APIVersion = true, infos[0].apiVersion()
	for _, info := range infos {
		list, err := rt.Dyn.Resource(info.GVR).List(ctx, metav1.ListOptions{})
		if err != nil {
			setError(&eng, err)
			return eng, nil, nil, nil
		}
		for _, item := range list.Items {
			policies = append(policies, toKyvernoPolicy(info, item.Object))
		}
	}
	reports, failed, err := readReports(ctx, rt, cat)
	if err != nil {
		setError(&eng, err) // the policies are still listed, without violations
		for i := range policies {
			policies[i].Violations = nil
		}
		return eng, policies, nil, nil
	}
	countViolations(policies, failed)
	return eng, policies, reports, failed
}

// countViolations adds each failed result to the Violations of the
// policies it belongs to.
func countViolations(policies []Policy, failed []reportResult) {
	for _, r := range failed {
		for i := range policies {
			if reportedFor(r, policies[i]) {
				*policies[i].Violations++
			}
		}
	}
}

// violationsOf are the violations of the failed results that belong to p.
func violationsOf(failed []reportResult, p Policy) []Violation {
	out := []Violation{}
	for _, res := range failed {
		if reportedFor(res, p) {
			out = append(out, res.violation)
		}
	}
	return out
}
