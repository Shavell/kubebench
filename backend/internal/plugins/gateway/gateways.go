package gateway

import (
	"net/http"
	"sort"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"kubebench/internal/plugin"
)

// GatewayClass is one GatewayClass with the number of Gateways using it;
// null when the credential may not list the Gateways.
type GatewayClass struct {
	Name        string      `json:"name"`
	Controller  string      `json:"controller"`
	Description string      `json:"description"`
	Accepted    string      `json:"accepted"`
	Conditions  []Condition `json:"conditions"`
	Gateways    *int        `json:"gateways"`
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
// name it, accepted or not: null in a list when the routes could not be
// listed.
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
	Routes         *int        `json:"routes"`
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

// attachedTo are the routes that name the Gateway ns/name as a parent.
func attachedTo(routes []Route, ns, name string) []Route {
	out := []Route{}
	for _, rt := range routes {
		if namesGateway(rt, ns, name) {
			out = append(out, rt)
		}
	}
	return out
}

// classCounts counts Gateways by their gatewayClassName.
func classCounts(gateways []unstructured.Unstructured) map[string]int {
	counts := map[string]int{}
	for _, g := range gateways {
		counts[str(g.Object, "spec", "gatewayClassName")]++
	}
	return counts
}

// sortGateways sorts Gateways by namespace, then name.
func sortGateways(gws []Gateway) {
	sort.Slice(gws, func(i, j int) bool {
		if gws[i].Namespace != gws[j].Namespace {
			return gws[i].Namespace < gws[j].Namespace
		}
		return gws[i].Name < gws[j].Name
	})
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
	// Counted where the credential may list Gateways; else unknown (nil).
	var counts map[string]int
	if gk, ok := kinds["gateways"]; ok {
		if gws, err := c.Runtime.Dyn.Resource(gk.gvr()).List(r.Context(), metav1.ListOptions{}); err == nil {
			counts = classCounts(gws.Items)
		}
	} else {
		counts = map[string]int{} // no Gateways without the resource
	}
	out := make([]GatewayClass, 0, len(list.Items))
	for _, item := range list.Items {
		gc := toGatewayClass(item.Object)
		if counts != nil {
			n := counts[gc.Name]
			gc.Gateways = &n
		}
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
	k, ok := kinds["gateways"]
	if !ok {
		notServed(w, "gateways")
		return
	}
	list, err := c.Runtime.Dyn.Resource(k.gvr()).Namespace(ns).List(r.Context(), metav1.ListOptions{})
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	// Routes that cannot be listed leave the counts unknown (nil); the
	// Gateways are still worth showing.
	routes, routesErr := attachableRoutes(r.Context(), c.Runtime, kinds, ns)
	out := make([]Gateway, 0, len(list.Items))
	for _, item := range list.Items {
		g := toGateway(item.Object)
		if routesErr == nil {
			n := len(attachedTo(routes, g.Namespace, g.Name))
			g.Routes = &n
		}
		out = append(out, g)
	}
	sortGateways(out)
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
	k, ok := kinds["gateways"]
	if !ok {
		notServed(w, "gateways")
		return
	}
	obj, err := c.Runtime.Dyn.Resource(k.gvr()).Namespace(ns).Get(r.Context(), name, metav1.GetOptions{})
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	routes, err := attachableRoutes(r.Context(), c.Runtime, kinds, ns)
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	d := GatewayDetail{Gateway: toGateway(obj.Object), AttachedRouteList: attachedTo(routes, ns, name)}
	n := len(d.AttachedRouteList)
	d.Routes = &n
	resolveServices(r.Context(), c.Runtime, d.AttachedRouteList)
	plugin.WriteJSON(w, d)
}
