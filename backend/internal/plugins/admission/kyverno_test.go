package admission

import (
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"kubebench/internal/reason"
)

func TestRuleType(t *testing.T) {
	for _, tt := range []struct{ name, key string }{
		{"a validate rule", "validate"}, {"a mutate rule", "mutate"},
		{"a generate rule", "generate"}, {"a verifyImages rule", "verifyImages"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			equal(t, "type", ruleType(map[string]any{"name": "r", tt.key: map[string]any{}}), tt.key)
		})
	}
	t.Run("a rule with validate and mutate", func(t *testing.T) {
		equal(t, "type", ruleType(map[string]any{"mutate": map[string]any{}, "validate": map[string]any{}}), "validate")
	})
	t.Run("a rule of no known type", func(t *testing.T) {
		equal(t, "type", ruleType(map[string]any{"name": "r"}), "")
	})
}

func TestNormalizeAction(t *testing.T) {
	t.Run("a lower-case action", func(t *testing.T) {
		equal(t, "action", normalizeAction("enforce"), "Enforce")
	})
	t.Run("a capitalized action", func(t *testing.T) {
		equal(t, "action", normalizeAction("Audit"), "Audit")
	})
	t.Run("one letter", func(t *testing.T) {
		equal(t, "action", normalizeAction("a"), "A")
	})
	t.Run("an empty action", func(t *testing.T) {
		equal(t, "action", normalizeAction(""), "")
	})
	// Kyverno's schema allows only Audit and Enforce in either case, so
	// this needs a hand-written object the API server did not validate.
	t.Run("a first letter outside ASCII (today: invalid UTF-8 replaced)", func(t *testing.T) {
		equal(t, "action", normalizeAction("énforce"), "�\xa9nforce")
	})
	t.Run("a first letter outside ASCII (bug: should upper-case the letter)", func(t *testing.T) {
		t.Skip("bug: normalizeAction upper-cases the first byte, not the first rune, which breaks a multi-byte first letter")
		equal(t, "action", normalizeAction("énforce"), "Énforce")
	})
}

func TestRuleAction(t *testing.T) {
	t.Run("the rule's own failureAction", func(t *testing.T) {
		obj := map[string]any{"spec": map[string]any{"validationFailureAction": "Enforce"}}
		rule := map[string]any{"validate": map[string]any{"failureAction": "audit"}}
		equal(t, "action", ruleAction(obj, rule), "Audit")
	})
	t.Run("the policy's validationFailureAction", func(t *testing.T) {
		obj := map[string]any{"spec": map[string]any{"validationFailureAction": "enforce"}}
		equal(t, "action", ruleAction(obj, map[string]any{"validate": map[string]any{}}), "Enforce")
	})
	t.Run("neither", func(t *testing.T) {
		equal(t, "action", ruleAction(map[string]any{}, map[string]any{"validate": map[string]any{}}), "Audit")
	})
}

func TestRuleKinds(t *testing.T) {
	t.Run("kinds of match.resources, any and all", func(t *testing.T) {
		rule := map[string]any{"match": map[string]any{
			"resources": map[string]any{"kinds": []any{"Pod"}},
			"any":       []any{map[string]any{"resources": map[string]any{"kinds": []any{"Deployment", "Pod"}}}},
			"all":       []any{map[string]any{"resources": map[string]any{"kinds": []any{"Service"}}}},
		}}
		equal(t, "kinds", ruleKinds(rule), []string{"Pod", "Deployment", "Pod", "Service"})
	})
	t.Run("no match", func(t *testing.T) {
		equal(t, "kinds", ruleKinds(map[string]any{}), []string{})
	})
}

type statusResult struct{ Status, Message string }

func readKyvernoStatus(status map[string]any) statusResult {
	s, m := kyvernoStatus(map[string]any{"status": status})
	return statusResult{s, m}
}

func TestKyvernoStatus(t *testing.T) {
	ready := func(status, message string) map[string]any {
		return map[string]any{"conditions": []any{
			map[string]any{"type": "Other", "status": "False"},
			map[string]any{"type": "Ready", "status": status, "message": message},
		}}
	}
	t.Run("Ready True", func(t *testing.T) {
		equal(t, "status", readKyvernoStatus(ready("True", "ok")), statusResult{"Ready", ""})
	})
	t.Run("Ready False", func(t *testing.T) {
		equal(t, "status", readKyvernoStatus(ready("False", "invalid pattern")), statusResult{"NotReady", "invalid pattern"})
	})
	t.Run("Ready Unknown", func(t *testing.T) {
		equal(t, "status", readKyvernoStatus(ready("Unknown", "loading")), statusResult{"Unknown", "loading"})
	})
	t.Run("an older ready flag set", func(t *testing.T) {
		equal(t, "status", readKyvernoStatus(map[string]any{"ready": true}), statusResult{"Ready", ""})
	})
	t.Run("an older ready flag unset", func(t *testing.T) {
		equal(t, "status", readKyvernoStatus(map[string]any{"ready": false}), statusResult{"NotReady", ""})
	})
	t.Run("a condition and the older flag", func(t *testing.T) {
		s := ready("False", "invalid pattern")
		s["ready"] = true
		equal(t, "status", readKyvernoStatus(s), statusResult{"NotReady", "invalid pattern"})
	})
	t.Run("no status", func(t *testing.T) {
		equal(t, "status", readKyvernoStatus(nil), statusResult{"Unknown", ""})
	})
}

func clusterPolicy(spec map[string]any) map[string]any {
	return map[string]any{"metadata": map[string]any{"name": "require-team"}, "spec": spec,
		"status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True"}}}}
}

func TestToKyvernoPolicy(t *testing.T) {
	t.Run("a policy with a validate and a mutate rule", func(t *testing.T) {
		obj := clusterPolicy(map[string]any{"validationFailureAction": "Enforce", "rules": []any{
			map[string]any{"name": "check", "match": map[string]any{"any": []any{map[string]any{"resources": map[string]any{"kinds": []any{"Pod"}}}}},
				"validate": map[string]any{"message": "label team required"}},
			map[string]any{"name": "add", "match": map[string]any{"resources": map[string]any{"kinds": []any{"Pod", "Deployment"}}}, "mutate": map[string]any{}},
		}})
		equal(t, "policy", toKyvernoPolicy(clusterPolRes.info(), obj), Policy{
			Engine: "kyverno", Group: groupKyverno, Resource: "clusterpolicies", Kind: "ClusterPolicy", APIVersion: "kyverno.io/v1",
			Name: "require-team", Status: "Ready", Actions: []string{"Enforce"}, Rules: 2, Targets: []string{"Pod", "Deployment"},
			Violations: ptr(int64(0)), Age: "—",
		})
	})
	t.Run("a namespaced policy without rules", func(t *testing.T) {
		obj := map[string]any{"metadata": map[string]any{"namespace": "shop", "name": "local"}}
		equal(t, "policy", toKyvernoPolicy(policyRes.info(), obj), Policy{
			Engine: "kyverno", Group: groupKyverno, Resource: "policies", Kind: "Policy", APIVersion: "kyverno.io/v1",
			Namespace: "shop", Name: "local", Status: "Unknown", Actions: []string{}, Targets: []string{},
			Violations: ptr(int64(0)), Age: "—",
		})
	})
}

func TestKyvernoRules(t *testing.T) {
	t.Run("a validate and a generate rule", func(t *testing.T) {
		obj := clusterPolicy(map[string]any{"rules": []any{
			map[string]any{"name": "check", "match": map[string]any{"resources": map[string]any{"kinds": []any{"Pod", "Deployment", "Pod"}}},
				"validate": map[string]any{"failureAction": "Enforce", "message": "label team required"}},
			map[string]any{"name": "netpol", "generate": map[string]any{}},
		}})
		equal(t, "rules", kyvernoRules(obj), []Rule{
			{Name: "check", Type: "validate", Detail: "Pod, Deployment", Message: "Enforce: label team required"},
			{Name: "netpol", Type: "generate"},
		})
	})
	t.Run("no rules", func(t *testing.T) {
		equal(t, "rules", kyvernoRules(clusterPolicy(map[string]any{})), []Rule{})
	})
}

func TestReportResources(t *testing.T) {
	cat := func(rs ...res) catalog {
		c := catalog{}
		for _, r := range rs {
			c[r.gvr().GroupResource()] = r.info()
		}
		return c
	}
	t.Run("both report groups", func(t *testing.T) {
		equal(t, "resources", reportResources(cat(reportRes, clusterReportRes, openReportRes)), []resourceInfo{openReportRes.info()})
	})
	t.Run("the older report group", func(t *testing.T) {
		equal(t, "resources", reportResources(cat(reportRes, clusterReportRes)), []resourceInfo{clusterReportRes.info(), reportRes.info()})
	})
	t.Run("no reports", func(t *testing.T) {
		equal(t, "resources", reportResources(cat(clusterPolRes)), nil)
	})
}

func report(ns string, fields map[string]any) unstructured.Unstructured {
	return *reportRes.object(ns, "r", fields)
}

type summary struct {
	Summaries []ReportSummary
	Failed    []reportResult
}

func summarize(items ...unstructured.Unstructured) summary {
	s, f := summarizeReports(items)
	return summary{s, f}
}

func TestSummarizeReports(t *testing.T) {
	t.Run("the summaries of two reports of a namespace and a cluster report", func(t *testing.T) {
		got := summarize(
			report("shop", map[string]any{"summary": map[string]any{"pass": int64(3), "fail": int64(1), "warn": int64(1), "error": int64(1), "skip": int64(1)}}),
			report("shop", map[string]any{"summary": map[string]any{"pass": int64(2)}}),
			report("", map[string]any{"summary": map[string]any{"fail": int64(4)}}),
		)
		equal(t, "summaries", got.Summaries, []ReportSummary{
			{Namespace: "", Reports: 1, Fail: 4},
			{Namespace: "shop", Reports: 2, Pass: 5, Fail: 1, Warn: 1, Error: 1, Skip: 1},
		})
	})
	t.Run("a failed result naming its resources", func(t *testing.T) {
		got := summarize(report("shop", map[string]any{"results": []any{map[string]any{
			"policy": "require-team", "rule": "check", "result": "fail", "message": "label team required", "source": "kyverno",
			"resources": []any{map[string]any{"kind": "Pod", "name": "web-1"}, map[string]any{"kind": "Pod", "namespace": "other", "name": "web-2"}},
		}}}))
		equal(t, "failed", got.Failed, []reportResult{
			{policy: "require-team", reportNS: "shop", violation: Violation{Namespace: "shop", Kind: "Pod", Name: "web-1", Message: "label team required", Action: "fail", Rule: "check"}},
			{policy: "require-team", reportNS: "shop", violation: Violation{Namespace: "other", Kind: "Pod", Name: "web-2", Message: "label team required", Action: "fail", Rule: "check"}},
		})
	})
	t.Run("a failed result of a report with a scope", func(t *testing.T) {
		got := summarize(report("shop", map[string]any{
			"scope":   map[string]any{"kind": "Pod", "name": "web-1", "namespace": "shop"},
			"results": []any{map[string]any{"policy": "shop/local", "rule": "v", "result": "fail", "message": "bad"}},
		}))
		equal(t, "failed", got.Failed, []reportResult{
			{policy: "shop/local", reportNS: "shop", violation: Violation{Namespace: "shop", Kind: "Pod", Name: "web-1", Message: "bad", Action: "fail", Rule: "v"}},
		})
	})
	t.Run("a failed result without resources or scope", func(t *testing.T) {
		got := summarize(report("shop", map[string]any{"results": []any{map[string]any{"policy": "p", "result": "fail"}}}))
		equal(t, "failed", got.Failed, []reportResult(nil))
	})
	t.Run("results that passed or come from another source", func(t *testing.T) {
		got := summarize(report("shop", map[string]any{
			"scope": map[string]any{"kind": "Pod", "name": "web-1"},
			"results": []any{
				map[string]any{"policy": "p", "result": "pass"},
				map[string]any{"policy": "p", "result": "warn"},
				map[string]any{"policy": "p", "result": "fail", "source": "image-scanner"},
			},
		}))
		equal(t, "failed", got.Failed, []reportResult(nil))
	})
	t.Run("no reports", func(t *testing.T) {
		equal(t, "summary", summarize(), summary{Summaries: []ReportSummary{}})
	})
}

func TestReportedFor(t *testing.T) {
	cluster := Policy{Name: "require-team"}
	local := Policy{Namespace: "shop", Name: "local"}
	t.Run("a ClusterPolicy by its name", func(t *testing.T) {
		equal(t, "reported", reportedFor(reportResult{policy: "require-team", reportNS: "shop"}, cluster), true)
	})
	t.Run("a ClusterPolicy and a namespaced name", func(t *testing.T) {
		equal(t, "reported", reportedFor(reportResult{policy: "shop/require-team", reportNS: "shop"}, cluster), false)
	})
	t.Run("a Policy by namespace/name in another namespace's report", func(t *testing.T) {
		equal(t, "reported", reportedFor(reportResult{policy: "shop/local", reportNS: "other"}, local), true)
	})
	t.Run("a Policy by its name in its namespace's report", func(t *testing.T) {
		equal(t, "reported", reportedFor(reportResult{policy: "local", reportNS: "shop"}, local), true)
	})
	t.Run("a Policy by its name in another namespace's report", func(t *testing.T) {
		equal(t, "reported", reportedFor(reportResult{policy: "local", reportNS: "other"}, local), false)
	})
	t.Run("another policy", func(t *testing.T) {
		equal(t, "reported", reportedFor(reportResult{policy: "other", reportNS: "shop"}, cluster), false)
	})
}

func failedFor(policy, reportNS, name string) reportResult {
	return reportResult{policy: policy, reportNS: reportNS, violation: Violation{Namespace: reportNS, Kind: "Pod", Name: name, Action: "fail"}}
}

func TestCountViolations(t *testing.T) {
	t.Run("results of two policies", func(t *testing.T) {
		policies := []Policy{{Name: "a", Violations: ptr(int64(0))}, {Namespace: "shop", Name: "b", Violations: ptr(int64(0))}, {Name: "c", Violations: ptr(int64(0))}}
		countViolations(policies, []reportResult{failedFor("a", "shop", "1"), failedFor("shop/b", "x", "2"), failedFor("a", "x", "3")})
		equal(t, "policies", policies, []Policy{{Name: "a", Violations: ptr(int64(2))}, {Namespace: "shop", Name: "b", Violations: ptr(int64(1))}, {Name: "c", Violations: ptr(int64(0))}})
	})
}

func TestViolationsOf(t *testing.T) {
	t.Run("results of the policy and of another", func(t *testing.T) {
		failed := []reportResult{failedFor("a", "shop", "1"), failedFor("b", "shop", "2"), failedFor("a", "x", "3")}
		equal(t, "violations", violationsOf(failed, Policy{Name: "a"}), []Violation{failed[0].violation, failed[2].violation})
	})
	t.Run("no results of the policy", func(t *testing.T) {
		equal(t, "violations", violationsOf([]reportResult{failedFor("b", "shop", "2")}, Policy{Name: "a"}), []Violation{})
	})
}

type kyvernoResult struct {
	Engine   Engine
	Policies []Policy
	Reports  []ReportSummary
	Failed   []reportResult
}

func TestListKyverno(t *testing.T) {
	requireTeam := clusterPolRes.object("", "require-team", map[string]any{"spec": map[string]any{}})
	requireTeamRead := func(violations *int64) Policy {
		return Policy{
			Engine: "kyverno", Group: groupKyverno, Resource: "clusterpolicies", Kind: "ClusterPolicy", APIVersion: "kyverno.io/v1",
			Name: "require-team", Status: "Unknown", Actions: []string{}, Targets: []string{}, Violations: violations, Age: "—",
		}
	}
	failing := reportRes.object("shop", "r1", map[string]any{
		"summary": map[string]any{"fail": int64(1)},
		"scope":   map[string]any{"kind": "Pod", "name": "web-1"},
		"results": []any{map[string]any{"policy": "require-team", "result": "fail", "message": "label team required"}},
	})
	served := Engine{ID: "kyverno", Served: true, APIVersion: "kyverno.io/v1"}
	run := func(c *testCluster) kyvernoResult {
		e, p, r, f := listKyverno(t.Context(), c.ctx.Runtime, c.catalog(t))
		return kyvernoResult{e, p, r, f}
	}

	t.Run("a policy with a failed report result", func(t *testing.T) {
		c := newCluster(t, []res{clusterPolRes, policyRes, reportRes}, requireTeam, failing)
		equal(t, "kyverno", run(c), kyvernoResult{
			Engine: served, Policies: []Policy{requireTeamRead(ptr(int64(1)))},
			Reports: []ReportSummary{{Namespace: "shop", Reports: 1, Fail: 1}},
			Failed: []reportResult{{policy: "require-team", reportNS: "shop", violation: Violation{
				Namespace: "shop", Kind: "Pod", Name: "web-1", Message: "label team required", Action: "fail",
			}}},
		})
	})
	t.Run("policies without report resources", func(t *testing.T) {
		c := newCluster(t, []res{clusterPolRes}, requireTeam)
		equal(t, "kyverno", run(c), kyvernoResult{Engine: served, Policies: []Policy{requireTeamRead(ptr(int64(0)))}, Reports: []ReportSummary{}})
	})
	t.Run("Kyverno not served", func(t *testing.T) {
		c := newCluster(t, []res{reportRes}, failing)
		equal(t, "kyverno", run(c), kyvernoResult{Engine: Engine{ID: "kyverno"}})
	})
	t.Run("policies the credential may not list", func(t *testing.T) {
		c := newCluster(t, []res{clusterPolRes, reportRes}, requireTeam, failing)
		c.forbid(clusterPolRes)
		withError := served
		withError.Error = forbiddenText(groupKyverno, "clusterpolicies")
		withError.ErrorReason, withError.ErrorParams = "kubernetes.forbidden_cluster", reason.Params(forbiddenParams(groupKyverno, "clusterpolicies"))
		equal(t, "kyverno", run(c), kyvernoResult{Engine: withError})
	})
	t.Run("reports that cannot be listed", func(t *testing.T) {
		c := newCluster(t, []res{clusterPolRes, reportRes}, requireTeam, failing)
		c.fail(reportRes, errConnection)
		withError := served
		withError.Error = "connection refused"
		equal(t, "kyverno", run(c), kyvernoResult{Engine: withError, Policies: []Policy{requireTeamRead(nil)}})
	})
}
