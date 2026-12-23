package admission

import (
	"context"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"kubebench/internal/kube"
)

// templateStatus: Ready once Gatekeeper created the constraint CRD and no
// pod reported an error compiling the template.
func templateStatus(obj map[string]any) (string, string) {
	for _, pod := range objects(obj, "status", "byPod") {
		for _, e := range objects(pod, "errors") {
			return stateNotReady, str(e, "message")
		}
	}
	created, ok := boolean(obj, "status", "created")
	switch {
	case created:
		return stateReady, ""
	case ok:
		return stateNotReady, ""
	}
	return stateUnknown, ""
}

// constraintKind is the kind of the constraints a template defines.
func constraintKind(obj map[string]any) string {
	return str(obj, "spec", "crd", "spec", "names", "kind")
}

func toTemplate(info resourceInfo, obj map[string]any) Policy {
	p := Policy{
		Engine: engineGatekeeper, Group: groupTemplates, Resource: info.GVR.Resource, Kind: info.Kind, APIVersion: info.apiVersion(),
		Name: str(obj, "metadata", "name"), Actions: []string{}, Targets: []string{}, Age: age(obj),
	}
	if k := constraintKind(obj); k != "" {
		p.Targets = []string{k}
	}
	p.Rules = len(objects(obj, "spec", "targets"))
	p.Status, p.Message = templateStatus(obj)
	return p
}

// constraintStatus: Ready when every audit and webhook pod enforces it.
func constraintStatus(obj map[string]any) (string, string) {
	pods := objects(obj, "status", "byPod")
	if len(pods) == 0 {
		return stateUnknown, ""
	}
	for _, pod := range pods {
		for _, e := range objects(pod, "errors") {
			return stateNotReady, str(e, "message")
		}
		if enforced, _ := boolean(pod, "enforced"); !enforced {
			return stateNotReady, ""
		}
	}
	return stateReady, ""
}

func toConstraint(info resourceInfo, obj map[string]any) Policy {
	action := str(obj, "spec", "enforcementAction")
	if action == "" {
		action = "deny"
	}
	p := Policy{
		Engine: engineGatekeeper, Group: groupConstraints, Resource: info.GVR.Resource, Kind: info.Kind, APIVersion: info.apiVersion(),
		Name: str(obj, "metadata", "name"), Actions: []string{action}, Age: age(obj),
	}
	var targets []string
	for _, k := range objects(obj, "spec", "match", "kinds") {
		targets = append(targets, stringList(k, "kinds")...)
	}
	p.Targets = unique(targets)
	n, _ := integer(obj, "status", "totalViolations")
	p.Violations = &n
	p.Status, p.Message = constraintStatus(obj)
	return p
}

func constraintViolations(obj map[string]any) []Violation {
	out := []Violation{}
	for _, v := range objects(obj, "status", "violations") {
		out = append(out, Violation{Namespace: str(v, "namespace"), Kind: str(v, "kind"), Name: str(v, "name"),
			Message: str(v, "message"), Action: str(v, "enforcementAction")})
	}
	return out
}

// listGatekeeper lists the ConstraintTemplates and every constraint, and
// counts each template's constraints.
func listGatekeeper(ctx context.Context, rt *kube.Runtime, cat catalog) (eng Engine, policies []Policy) {
	eng = Engine{ID: engineGatekeeper}
	tinfo, ok := cat.get(groupTemplates, "constrainttemplates")
	if !ok {
		return eng, nil
	}
	eng.Served, eng.APIVersion = true, tinfo.apiVersion()
	list, err := rt.Dyn.Resource(tinfo.GVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		setError(&eng, err)
		return eng, nil
	}
	var templates, constraints []Policy
	for _, item := range list.Items {
		templates = append(templates, toTemplate(tinfo, item.Object))
	}
	unlisted := map[string]bool{} // constraint kinds (lower case) whose list failed
	for _, info := range cat.constraints() {
		items, err := rt.Dyn.Resource(info.GVR).List(ctx, metav1.ListOptions{})
		if err != nil {
			setError(&eng, err)
			unlisted[strings.ToLower(info.Kind)] = true
			continue
		}
		for _, item := range items.Items {
			constraints = append(constraints, toConstraint(info, item.Object))
		}
	}
	countConstraints(templates, constraints, unlisted)
	return eng, append(templates, constraints...)
}

// countConstraints sets each template's Constraints: the constraints of
// the kind it defines; nil (unknown) when that kind is unlisted, keyed in
// lower case.
func countConstraints(templates, constraints []Policy, unlisted map[string]bool) {
	for i := range templates {
		if len(templates[i].Targets) > 0 && unlisted[strings.ToLower(templates[i].Targets[0])] {
			templates[i].Constraints = nil
			continue
		}
		n := 0
		for _, c := range constraints {
			if len(templates[i].Targets) > 0 && strings.EqualFold(c.Kind, templates[i].Targets[0]) {
				n++
			}
		}
		templates[i].Constraints = &n
	}
}
