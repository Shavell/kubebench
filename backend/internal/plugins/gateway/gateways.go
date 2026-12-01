package gateway

import (
	"net/http"
	"sort"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"kubebench/internal/plugin"
)

// GatewayClass is one GatewayClass with the number of Gateways using it.
type GatewayClass struct {
	Name        string      `json:"name"`
	Controller  string      `json:"controller"`
	Description string      `json:"description"`
	Accepted    string      `json:"accepted"`
	Conditions  []Condition `json:"conditions"`
	Gateways    int         `json:"gateways"`
	Age         string      `json:"age"`
}

// Listener is one listener of a Gateway with its reported status.
type Listener struct {
	Name            string      `json:"name"`
	Protocol        string      `json:"protocol"`
	Port            int64       `json:"port"`
	Hostname        string      `json:"hostname"`
	TLSMode         string      `json:"tlsMode"`
	CertificateRefs []string    `json:"certificateRefs"`
	AllowedRoutes   string      `json:"allowedRoutes"`
	AllowedKinds    []string    `json:"allowedKinds"`
	AttachedRoutes  int64       `json:"attachedRoutes"`
	Programmed      string      `json:"programmed"`
	Conditions      []Condition `json:"conditions"`
}

// Gateway is one Gateway. AttachedRoutes is what its controller reports
// (the sum over its listeners); Routes counts the routes whose parentRefs
// name it, accepted or not.
type Gateway struct {
	Namespace      string      `json:"namespace"`
	Name           string      `json:"name"`
	Class          string      `json:"class"`
	Addresses      []string    `json:"addresses"`
	Listeners      []Listener  `json:"listeners"`
	Accepted       string      `json:"accepted"`
	Programmed     string      `json:"programmed"`
	Conditions     []Condition `json:"conditions"`
	AttachedRoutes int64       `json:"attachedRoutes"`
	Routes         int         `json:"routes"`
	Age            string      `json:"age"`
}

// GatewayDetail is a Gateway with the routes that name it as a parent.
type GatewayDetail struct {
	Gateway
	AttachedRouteList []Route `json:"routeList"`
}

func toGatewayClass(obj map[string]any) GatewayClass {
	conds := conditions(obj, "status", "conditions")
	return GatewayClass{
		Name: str(obj, "metadata", "name"), Controller: str(obj, "spec", "controllerName"),
		Description: str(obj, "spec", "description"), Accepted: conditionStatus(conds, "Accepted"),
		Conditions: conds, Age: age(obj),
	}
}

func toGateway(obj map[string]any) Gateway {
	conds := conditions(obj, "status", "conditions")
	g := Gateway{
		Namespace: str(obj, "metadata", "namespace"), Name: str(obj, "metadata", "name"),
		Class: str(obj, "spec", "gatewayClassName"), Addresses: []string{}, Listeners: []Listener{},
		Accepted: conditionStatus(conds, "Accepted"), Programmed: conditionStatus(conds, "Programmed"),
		Conditions: conds, Age: age(obj),
	}
	addresses := objects(obj, "status", "addresses")
	if len(addresses) == 0 {
		addresses = objects(obj, "spec", "addresses")
	}
	for _, a := range addresses {
		g.Addresses = append(g.Addresses, str(a, "value"))
	}
	reported := map[string]map[string]any{}
	for _, l := range objects(obj, "status", "listeners") {
		reported[str(l, "name")] = l
	}
	for _, l := range objects(obj, "spec", "listeners") {
		port, _ := integer(l, "port")
		lis := Listener{
			Name: str(l, "name"), Protocol: str(l, "protocol"), Port: port, Hostname: str(l, "hostname"),
			TLSMode: str(l, "tls", "mode"), CertificateRefs: []string{},
			AllowedRoutes: str(l, "allowedRoutes", "namespaces", "from"), AllowedKinds: []string{},
			Conditions: []Condition{},
		}
		if lis.AllowedRoutes == "" {
			lis.AllowedRoutes = "Same"
		}
		for _, ref := range objects(l, "tls", "certificateRefs") {
			kind := str(ref, "kind")
			if kind == "" {
				kind = "Secret"
			}
			lis.CertificateRefs = append(lis.CertificateRefs, refText(kind, str(ref, "namespace"), str(ref, "name")))
		}
		for _, k := range objects(l, "allowedRoutes", "kinds") {
			lis.AllowedKinds = append(lis.AllowedKinds, str(k, "kind"))
		}
		if st, ok := reported[lis.Name]; ok {
			lis.AttachedRoutes, _ = integer(st, "attachedRoutes")
			lis.Conditions = conditions(st, "conditions")
			lis.Programmed = conditionStatus(lis.Conditions, "Programmed")
		}
		g.AttachedRoutes += lis.AttachedRoutes
		g.Listeners = append(g.Listeners, lis)
	}
	return g
}

// namesGateway reports whether a route names the Gateway ns/name as a parent.
func namesGateway(r Route, ns, name string) bool {
	for _, p := range r.Parents {
		if p.Group == Group && p.Kind == "Gateway" && p.Namespace == ns && p.Name == name {
			return true
		}
	}
	return false
}

// listGatewayClasses serves GET /gatewayclasses.
func listGatewayClasses(w http.ResponseWriter, r *http.Request, c *plugin.Context) {
	kinds, err := served(c)
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	k, ok := kinds["gatewayclasses"]
	if !ok {
		notServed(w, "gatewayclasses")
		return
	}
	list, err := c.Runtime.Dyn.Resource(k.gvr()).List(r.Context(), metav1.ListOptions{})
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	counts := map[string]int{}
	if gk, ok := kinds["gateways"]; ok {
		// Counted where the credential may list Gateways; else 0.
		if gws, err := c.Runtime.Dyn.Resource(gk.gvr()).List(r.Context(), metav1.ListOptions{}); err == nil {
			for _, g := range gws.Items {
				counts[str(g.Object, "spec", "gatewayClassName")]++
			}
		}
	}
	out := make([]GatewayClass, 0, len(list.Items))
	for _, item := range list.Items {
		gc := toGatewayClass(item.Object)
		gc.Gateways = counts[gc.Name]
		out = append(out, gc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	plugin.WriteJSON(w, out)
}

// listGateways serves GET /gateways?ns=.
func listGateways(w http.ResponseWriter, r *http.Request, c *plugin.Context) {
	ns, err := namespaceParam(r)
	if err != nil {
		badRequest(w, err)
		return
	}
	kinds, err := served(c)
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	list, err := c.Runtime.Dyn.Resource(kinds["gateways"].gvr()).Namespace(ns).List(r.Context(), metav1.ListOptions{})
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	routes, err := attachableRoutes(r.Context(), c.Runtime, kinds, ns)
	if err != nil {
		routes = nil // the counts stay 0; the Gateways are still worth showing
	}
	out := make([]Gateway, 0, len(list.Items))
	for _, item := range list.Items {
		g := toGateway(item.Object)
		for _, rt := range routes {
			if namesGateway(rt, g.Namespace, g.Name) {
				g.Routes++
			}
		}
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Namespace != out[j].Namespace {
			return out[i].Namespace < out[j].Namespace
		}
		return out[i].Name < out[j].Name
	})
	plugin.WriteJSON(w, out)
}

// getGateway serves GET /gateways/{ns}/{name}: the Gateway and the routes
// that name it as a parent, with their backends resolved.
func getGateway(w http.ResponseWriter, r *http.Request, c *plugin.Context) {
	ns, name := r.PathValue("ns"), r.PathValue("name")
	kinds, err := served(c)
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	obj, err := c.Runtime.Dyn.Resource(kinds["gateways"].gvr()).Namespace(ns).Get(r.Context(), name, metav1.GetOptions{})
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	routes, err := attachableRoutes(r.Context(), c.Runtime, kinds, ns)
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	d := GatewayDetail{Gateway: toGateway(obj.Object), AttachedRouteList: []Route{}}
	for _, rt := range routes {
		if namesGateway(rt, ns, name) {
			d.AttachedRouteList = append(d.AttachedRouteList, rt)
		}
	}
	d.Routes = len(d.AttachedRouteList)
	resolveServices(r.Context(), c.Runtime, d.AttachedRouteList)
	plugin.WriteJSON(w, d)
}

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
	sort.Slice(out, func(i, j int) bool {
		a := str(out[i], "metadata", "namespace") + "/" + str(out[i], "metadata", "name")
		return a < str(out[j], "metadata", "namespace")+"/"+str(out[j], "metadata", "name")
	})
	return out, true
}

// listReferenceGrants serves GET /referencegrants?ns=.
func listReferenceGrants(w http.ResponseWriter, r *http.Request, c *plugin.Context) {
	items, ok := listNamespaced(w, r, c, "referencegrants")
	if !ok {
		return
	}
	out := make([]ReferenceGrant, 0, len(items))
	for _, obj := range items {
		g := ReferenceGrant{Namespace: str(obj, "metadata", "namespace"), Name: str(obj, "metadata", "name"),
			From: []GrantFrom{}, To: []GrantTo{}, Age: age(obj)}
		for _, f := range objects(obj, "spec", "from") {
			g.From = append(g.From, GrantFrom{Group: str(f, "group"), Kind: str(f, "kind"), Namespace: str(f, "namespace")})
		}
		for _, t := range objects(obj, "spec", "to") {
			g.To = append(g.To, GrantTo{Group: str(t, "group"), Kind: str(t, "kind"), Name: str(t, "name")})
		}
		out = append(out, g)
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
		out = append(out, p)
	}
	plugin.WriteJSON(w, out)
}
