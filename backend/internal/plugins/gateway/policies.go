package gateway

import (
	"net/http"
	"sort"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"kubebench/internal/plugin"
)

// GrantFrom and GrantTo are the two sides of a ReferenceGrant.
type GrantFrom struct {
	Group     string `json:"group"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
}

type GrantTo struct {
	Group string `json:"group"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
}

// ReferenceGrant lets objects of other namespaces reference this one's.
type ReferenceGrant struct {
	Namespace string      `json:"namespace"`
	Name      string      `json:"name"`
	From      []GrantFrom `json:"from"`
	To        []GrantTo   `json:"to"`
	Age       string      `json:"age"`
}

// BackendTLSPolicy configures TLS from a Gateway to its backends.
// Ancestors are the Gateways its controllers reported on.
type BackendTLSPolicy struct {
	Namespace         string      `json:"namespace"`
	Name              string      `json:"name"`
	Targets           []ParentRef `json:"targets"`
	Hostname          string      `json:"hostname"`
	CACertificateRefs []string    `json:"caCertificateRefs"`
	WellKnownCAs      string      `json:"wellKnownCACertificates"`
	Ancestors         []Parent    `json:"ancestors"`
	Accepted          string      `json:"accepted"`
	Age               string      `json:"age"`
}

// listNamespaced lists one optional namespaced kind for the list routes
// below; ok is false once the response was written.
func listNamespaced(w http.ResponseWriter, r *http.Request, c *plugin.Context, resource string) ([]map[string]any, bool) {
	ns, err := namespaceParam(r)
	if err != nil {
		badRequest(w, err)
		return nil, false
	}
	kinds, err := served(c)
	if err != nil {
		plugin.WriteK8sError(w, err)
		return nil, false
	}
	k, ok := kinds[resource]
	if !ok {
		notServed(w, resource)
		return nil, false
	}
	list, err := c.Runtime.Dyn.Resource(k.gvr()).Namespace(ns).List(r.Context(), metav1.ListOptions{})
	if err != nil {
		plugin.WriteK8sError(w, err)
		return nil, false
	}
	out := make([]map[string]any, 0, len(list.Items))
	for _, item := range list.Items {
		out = append(out, item.Object)
	}
	sortObjects(out)
	return out, true
}

// sortObjects sorts objects by namespace, then name.
func sortObjects(out []map[string]any) {
	sort.Slice(out, func(i, j int) bool {
		nsA, nsB := str(out[i], "metadata", "namespace"), str(out[j], "metadata", "namespace")
		if nsA != nsB {
			return nsA < nsB
		}
		return str(out[i], "metadata", "name") < str(out[j], "metadata", "name")
	})
}

// listReferenceGrants serves GET /referencegrants?ns=.
func listReferenceGrants(w http.ResponseWriter, r *http.Request, c *plugin.Context) {
	items, ok := listNamespaced(w, r, c, "referencegrants")
	if !ok {
		return
	}
	out := make([]ReferenceGrant, 0, len(items))
	for _, obj := range items {
		out = append(out, toReferenceGrant(obj))
	}
	plugin.WriteJSON(w, out)
}

// listBackendTLSPolicies serves GET /backendtlspolicies?ns=.
func listBackendTLSPolicies(w http.ResponseWriter, r *http.Request, c *plugin.Context) {
	items, ok := listNamespaced(w, r, c, "backendtlspolicies")
	if !ok {
		return
	}
	out := make([]BackendTLSPolicy, 0, len(items))
	for _, obj := range items {
		out = append(out, toBackendTLSPolicy(obj))
	}
	plugin.WriteJSON(w, out)
}

// toReferenceGrant reads a ReferenceGrant.
func toReferenceGrant(obj map[string]any) ReferenceGrant {
	g := ReferenceGrant{Namespace: str(obj, "metadata", "namespace"), Name: str(obj, "metadata", "name"),
		From: []GrantFrom{}, To: []GrantTo{}, Age: age(obj)}
	for _, f := range objects(obj, "spec", "from") {
		g.From = append(g.From, GrantFrom{Group: str(f, "group"), Kind: str(f, "kind"), Namespace: str(f, "namespace")})
	}
	for _, t := range objects(obj, "spec", "to") {
		g.To = append(g.To, GrantTo{Group: str(t, "group"), Kind: str(t, "kind"), Name: str(t, "name")})
	}
	return g
}

// toBackendTLSPolicy reads a BackendTLSPolicy: its targets in its own
// namespace and the ancestors its controllers reported on.
func toBackendTLSPolicy(obj map[string]any) BackendTLSPolicy {
	ns := str(obj, "metadata", "namespace")
	p := BackendTLSPolicy{Namespace: ns, Name: str(obj, "metadata", "name"), Targets: []ParentRef{},
		Hostname: str(obj, "spec", "validation", "hostname"), CACertificateRefs: []string{},
		WellKnownCAs: str(obj, "spec", "validation", "wellKnownCACertificates"), Ancestors: []Parent{}, Age: age(obj)}
	targets := objects(obj, "spec", "targetRefs")
	if len(targets) == 0 { // v1alpha2 had a single targetRef
		if t := object(obj, "spec", "targetRef"); t != nil {
			targets = []map[string]any{t}
		}
	}
	for _, t := range targets {
		kind := str(t, "kind")
		if kind == "" {
			kind = "Service"
		}
		p.Targets = append(p.Targets, ParentRef{Group: str(t, "group"), Kind: kind, Namespace: ns, Name: str(t, "name"), SectionName: str(t, "sectionName")})
	}
	for _, ref := range objects(obj, "spec", "validation", "caCertificateRefs") {
		p.CACertificateRefs = append(p.CACertificateRefs, refText(str(ref, "kind"), "", str(ref, "name")))
	}
	// status.ancestors[] carry their own ancestorRef; spec does not list them.
	for _, st := range objects(obj, "status", "ancestors") {
		p.Ancestors = append(p.Ancestors, reportedParent(normalizeParent(object(st, "ancestorRef"), ns), st))
	}
	p.Accepted = accepted(p.Ancestors)
	return p
}
