package gateway

// ParentRef is a route's (or policy's) reference to its parent, with the
// Gateway API defaults filled in: group gateway.networking.k8s.io, kind
// Gateway, the route's namespace.
type ParentRef struct {
	Group       string `json:"group"`
	Kind        string `json:"kind"`
	Namespace   string `json:"namespace"`
	Name        string `json:"name"`
	SectionName string `json:"sectionName"`
	Port        int64  `json:"port,omitempty"`
}

// Parent is a parent reference with what the parent's controller reported
// about it: Accepted and ResolvedRefs are condition statuses ("" while no
// controller reported); Reason and Message are of the first condition that
// is not True.
type Parent struct {
	ParentRef
	Controller   string `json:"controller"`
	Accepted     string `json:"accepted"`
	ResolvedRefs string `json:"resolvedRefs"`
	Reason       string `json:"reason"`
	Message      string `json:"message"`
}

// normalizeParent fills in a parentRef's defaults.
func normalizeParent(ref map[string]any, namespace string) ParentRef {
	p := ParentRef{
		Group: str(ref, "group"), Kind: str(ref, "kind"), Namespace: str(ref, "namespace"),
		Name: str(ref, "name"), SectionName: str(ref, "sectionName"),
	}
	if _, ok := ref["group"]; !ok {
		p.Group = Group
	}
	if p.Kind == "" {
		p.Kind = "Gateway"
	}
	if p.Namespace == "" {
		p.Namespace = namespace
	}
	p.Port, _ = integer(ref, "port")
	return p
}

// reportedParent is ref with what a controller reported about it in st
// (an entry of status.parents or status.ancestors).
func reportedParent(ref ParentRef, st map[string]any) Parent {
	conds := conditions(st, "conditions")
	p := Parent{ParentRef: ref, Controller: str(st, "controllerName"),
		Accepted: conditionStatus(conds, "Accepted"), ResolvedRefs: conditionStatus(conds, "ResolvedRefs")}
	for _, c := range conds {
		if c.Status != "True" {
			p.Reason, p.Message = c.Reason, c.Message
			break
		}
	}
	return p
}

// parents joins a route's spec.parentRefs with what the controllers
// reported in status.parents.
func parents(obj map[string]any, namespace string) []Parent {
	reported := objects(obj, "status", "parents")
	refs := objects(obj, "spec", "parentRefs")
	out := make([]Parent, 0, len(refs))
	for _, ref := range refs {
		p := Parent{ParentRef: normalizeParent(ref, namespace)}
		for _, st := range reported {
			if normalizeParent(object(st, "parentRef"), namespace) == p.ParentRef {
				p = reportedParent(p.ParentRef, st)
				break
			}
		}
		out = append(out, p)
	}
	return out
}

// accepted sums the parents' Accepted statuses up (see Route).
func accepted(ps []Parent) string {
	reported, all := false, len(ps) > 0
	for _, p := range ps {
		switch p.Accepted {
		case "False":
			return "False"
		case "":
		default:
			reported = true
		}
		if p.Accepted != "True" {
			all = false
		}
	}
	switch {
	case all:
		return "True"
	case reported:
		return "Unknown"
	}
	return ""
}
