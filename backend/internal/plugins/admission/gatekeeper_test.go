package admission

import (
	"testing"

	"kubebench/internal/reason"
)

func readTemplateStatus(status map[string]any) statusResult {
	s, m := templateStatus(map[string]any{"status": status})
	return statusResult{s, m}
}

func TestTemplateStatus(t *testing.T) {
	t.Run("created", func(t *testing.T) {
		equal(t, "status", readTemplateStatus(map[string]any{"created": true}), statusResult{"Ready", ""})
	})
	t.Run("not created yet", func(t *testing.T) {
		equal(t, "status", readTemplateStatus(map[string]any{"created": false}), statusResult{"NotReady", ""})
	})
	t.Run("created, with a pod that cannot compile it", func(t *testing.T) {
		status := map[string]any{"created": true, "byPod": []any{
			map[string]any{"id": "a"},
			map[string]any{"id": "b", "errors": []any{map[string]any{"message": "rego parse error"}, map[string]any{"message": "second"}}},
		}}
		equal(t, "status", readTemplateStatus(status), statusResult{"NotReady", "rego parse error"})
	})
	t.Run("no status", func(t *testing.T) {
		equal(t, "status", readTemplateStatus(nil), statusResult{"Unknown", ""})
	})
}

func templateObject(fields map[string]any) map[string]any {
	obj := map[string]any{"metadata": map[string]any{"name": "k8srequiredlabels"}}
	for k, v := range fields {
		obj[k] = v
	}
	return obj
}

var requiredLabelsCRD = map[string]any{"crd": map[string]any{"spec": map[string]any{"names": map[string]any{"kind": "K8sRequiredLabels"}}}}

func TestConstraintKind(t *testing.T) {
	t.Run("a template with a CRD kind", func(t *testing.T) {
		equal(t, "kind", constraintKind(templateObject(map[string]any{"spec": requiredLabelsCRD})), "K8sRequiredLabels")
	})
	t.Run("a template without a CRD", func(t *testing.T) {
		equal(t, "kind", constraintKind(templateObject(nil)), "")
	})
}

func TestToTemplate(t *testing.T) {
	t.Run("a template with a kind and two targets", func(t *testing.T) {
		spec := map[string]any{"crd": requiredLabelsCRD["crd"], "targets": []any{map[string]any{"target": "a"}, map[string]any{"target": "b"}}}
		obj := templateObject(map[string]any{"spec": spec, "status": map[string]any{"created": true}})
		equal(t, "template", toTemplate(templateRes.info(), obj), Policy{
			Engine: "gatekeeper", Group: groupTemplates, Resource: "constrainttemplates", Kind: "ConstraintTemplate",
			APIVersion: "templates.gatekeeper.sh/v1", Name: "k8srequiredlabels", Status: "Ready", Actions: []string{}, Rules: 2,
			Targets: []string{"K8sRequiredLabels"}, Age: "—",
		})
	})
	t.Run("a template without a kind", func(t *testing.T) {
		equal(t, "template", toTemplate(templateRes.info(), templateObject(nil)), Policy{
			Engine: "gatekeeper", Group: groupTemplates, Resource: "constrainttemplates", Kind: "ConstraintTemplate",
			APIVersion: "templates.gatekeeper.sh/v1", Name: "k8srequiredlabels", Status: "Unknown", Actions: []string{},
			Targets: []string{}, Age: "—",
		})
	})
}

func readConstraintStatus(pods ...any) statusResult {
	status := map[string]any{}
	if pods != nil {
		status["byPod"] = pods
	}
	s, m := constraintStatus(map[string]any{"status": status})
	return statusResult{s, m}
}

func TestConstraintStatus(t *testing.T) {
	t.Run("every pod enforces it", func(t *testing.T) {
		equal(t, "status", readConstraintStatus(map[string]any{"enforced": true}, map[string]any{"enforced": true}), statusResult{"Ready", ""})
	})
	t.Run("a pod that does not enforce it yet", func(t *testing.T) {
		equal(t, "status", readConstraintStatus(map[string]any{"enforced": true}, map[string]any{"enforced": false}), statusResult{"NotReady", ""})
	})
	t.Run("a pod without the enforced flag", func(t *testing.T) {
		equal(t, "status", readConstraintStatus(map[string]any{"id": "a"}), statusResult{"NotReady", ""})
	})
	t.Run("a pod that reports an error", func(t *testing.T) {
		pod := map[string]any{"enforced": true, "errors": []any{map[string]any{"message": "invalid parameters"}}}
		equal(t, "status", readConstraintStatus(pod), statusResult{"NotReady", "invalid parameters"})
	})
	t.Run("no pod reported", func(t *testing.T) {
		equal(t, "status", readConstraintStatus(), statusResult{"Unknown", ""})
	})
}

func constraintObject(spec, status map[string]any) map[string]any {
	return map[string]any{"metadata": map[string]any{"name": "ns-must-have-owner"}, "spec": spec, "status": status}
}

func TestToConstraint(t *testing.T) {
	t.Run("a dry-run constraint with violations", func(t *testing.T) {
		obj := constraintObject(
			map[string]any{"enforcementAction": "dryrun", "match": map[string]any{"kinds": []any{
				map[string]any{"apiGroups": []any{""}, "kinds": []any{"Namespace", "Pod"}}, map[string]any{"kinds": []any{"Pod"}},
			}}},
			map[string]any{"totalViolations": int64(4), "byPod": []any{map[string]any{"enforced": true}}},
		)
		equal(t, "constraint", toConstraint(constraintRes.info(), obj), Policy{
			Engine: "gatekeeper", Group: groupConstraints, Resource: "k8srequiredlabels", Kind: "K8sRequiredLabels",
			APIVersion: "constraints.gatekeeper.sh/v1beta1", Name: "ns-must-have-owner", Status: "Ready", Actions: []string{"dryrun"},
			Targets: []string{"Namespace", "Pod"}, Violations: ptr(int64(4)), Age: "—",
		})
	})
	t.Run("a constraint without spec or status", func(t *testing.T) {
		equal(t, "constraint", toConstraint(constraintRes.info(), constraintObject(nil, nil)), Policy{
			Engine: "gatekeeper", Group: groupConstraints, Resource: "k8srequiredlabels", Kind: "K8sRequiredLabels",
			APIVersion: "constraints.gatekeeper.sh/v1beta1", Name: "ns-must-have-owner", Status: "Unknown", Actions: []string{"deny"},
			Targets: []string{}, Violations: ptr(int64(0)), Age: "—",
		})
	})
}

func TestConstraintViolations(t *testing.T) {
	t.Run("two violations", func(t *testing.T) {
		obj := constraintObject(nil, map[string]any{"violations": []any{
			map[string]any{"kind": "Namespace", "name": "default", "message": "missing owner", "enforcementAction": "dryrun"},
			map[string]any{"kind": "Pod", "namespace": "shop", "name": "web", "message": "missing owner", "enforcementAction": "deny"},
		}})
		equal(t, "violations", constraintViolations(obj), []Violation{
			{Kind: "Namespace", Name: "default", Message: "missing owner", Action: "dryrun"},
			{Namespace: "shop", Kind: "Pod", Name: "web", Message: "missing owner", Action: "deny"},
		})
	})
	t.Run("no violations", func(t *testing.T) {
		equal(t, "violations", constraintViolations(constraintObject(nil, nil)), []Violation{})
	})
}

func TestCountConstraints(t *testing.T) {
	t.Run("constraints of two templates, one kind in another case", func(t *testing.T) {
		templates := []Policy{{Name: "labels", Targets: []string{"K8sRequiredLabels"}}, {Name: "repos", Targets: []string{"K8sAllowedRepos"}}, {Name: "none", Targets: []string{}}}
		constraints := []Policy{{Kind: "K8sRequiredLabels"}, {Kind: "k8srequiredlabels"}, {Kind: "K8sOther"}}
		countConstraints(templates, constraints, nil)
		equal(t, "templates", templates, []Policy{
			{Name: "labels", Targets: []string{"K8sRequiredLabels"}, Constraints: ptr(2)},
			{Name: "repos", Targets: []string{"K8sAllowedRepos"}, Constraints: ptr(0)},
			{Name: "none", Targets: []string{}, Constraints: ptr(0)},
		})
	})
	t.Run("a kind whose constraints could not be listed", func(t *testing.T) {
		templates := []Policy{{Name: "labels", Targets: []string{"K8sRequiredLabels"}}, {Name: "repos", Targets: []string{"K8sAllowedRepos"}}}
		countConstraints(templates, []Policy{{Kind: "K8sAllowedRepos"}}, map[string]bool{"k8srequiredlabels": true})
		equal(t, "templates", templates, []Policy{
			{Name: "labels", Targets: []string{"K8sRequiredLabels"}},
			{Name: "repos", Targets: []string{"K8sAllowedRepos"}, Constraints: ptr(1)},
		})
	})
}

type gatekeeperResult struct {
	Engine   Engine
	Policies []Policy
}

func TestListGatekeeper(t *testing.T) {
	template := templateRes.object("", "k8srequiredlabels", map[string]any{"spec": requiredLabelsCRD, "status": map[string]any{"created": true}})
	constraint := constraintRes.object("", "owner", map[string]any{})
	templateRead := func(constraints int) Policy {
		return Policy{
			Engine: "gatekeeper", Group: groupTemplates, Resource: "constrainttemplates", Kind: "ConstraintTemplate",
			APIVersion: "templates.gatekeeper.sh/v1", Name: "k8srequiredlabels", Status: "Ready", Actions: []string{},
			Targets: []string{"K8sRequiredLabels"}, Constraints: ptr(constraints), Age: "—",
		}
	}
	constraintRead := Policy{
		Engine: "gatekeeper", Group: groupConstraints, Resource: "k8srequiredlabels", Kind: "K8sRequiredLabels",
		APIVersion: "constraints.gatekeeper.sh/v1beta1", Name: "owner", Status: "Unknown", Actions: []string{"deny"},
		Targets: []string{}, Violations: ptr(int64(0)), Age: "—",
	}
	served := Engine{ID: "gatekeeper", Served: true, APIVersion: "templates.gatekeeper.sh/v1"}
	run := func(c *testCluster) gatekeeperResult {
		e, p := listGatekeeper(t.Context(), c.ctx.Runtime, c.catalog(t))
		return gatekeeperResult{e, p}
	}

	t.Run("a template and its constraint", func(t *testing.T) {
		c := newCluster(t, []res{templateRes, constraintRes}, template, constraint)
		equal(t, "gatekeeper", run(c), gatekeeperResult{served, []Policy{templateRead(1), constraintRead}})
	})
	t.Run("Gatekeeper not served", func(t *testing.T) {
		c := newCluster(t, []res{constraintRes}, constraint)
		equal(t, "gatekeeper", run(c), gatekeeperResult{Engine: Engine{ID: "gatekeeper"}})
	})
	t.Run("templates the credential may not list", func(t *testing.T) {
		c := newCluster(t, []res{templateRes, constraintRes}, template, constraint)
		c.forbid(templateRes)
		withError := served
		withError.Error = forbiddenText(groupTemplates, "constrainttemplates")
		withError.ErrorReason, withError.ErrorParams = "kubernetes.forbidden_cluster", reason.Params(forbiddenParams(groupTemplates, "constrainttemplates"))
		equal(t, "gatekeeper", run(c), gatekeeperResult{Engine: withError})
	})
	t.Run("constraints that cannot be listed", func(t *testing.T) {
		c := newCluster(t, []res{templateRes, constraintRes}, template, constraint)
		c.fail(constraintRes, errConnection)
		withError := served
		withError.Error = "connection refused"
		// The template's count is unknown, not 0.
		unknown := templateRead(0)
		unknown.Constraints = nil
		equal(t, "gatekeeper", run(c), gatekeeperResult{withError, []Policy{unknown}})
	})
}
