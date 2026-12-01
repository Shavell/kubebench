package gateway

import (
	"context"
	"fmt"
	"net/http"
	"sort"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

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

// Match is one match of a rule: HTTP path ("PathPrefix /api"), method (an
// HTTP method or gRPC "service/method"), headers and query parameters
// ("name=value", "name~regex").
type Match struct {
	Path        string   `json:"path,omitempty"`
	Method      string   `json:"method,omitempty"`
	Headers     []string `json:"headers,omitempty"`
	QueryParams []string `json:"queryParams,omitempty"`
}

// Backend is a rule's backendRef. Service marks a core Service; Exists
// says whether it was found (null when that could not be checked).
type Backend struct {
	Group     string `json:"group"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Port      int64  `json:"port,omitempty"`
	Weight    *int64 `json:"weight,omitempty"`
	Service   bool   `json:"service"`
	Exists    *bool  `json:"exists"`
}

// Rule is one routing rule.
type Rule struct {
	Name     string    `json:"name,omitempty"`
	Matches  []Match   `json:"matches"`
	Filters  []string  `json:"filters"`
	Backends []Backend `json:"backends"`
}

// Route is an HTTPRoute, GRPCRoute, TLSRoute, TCPRoute or UDPRoute.
// Accepted sums the parents up: "True" when every parent accepted it,
// "False" when any refused it, "Unknown" otherwise and "" while no
// controller reported.
type Route struct {
	Resource   string   `json:"resource"`
	Kind       string   `json:"kind"`
	APIVersion string   `json:"apiVersion"`
	Namespace  string   `json:"namespace"`
	Name       string   `json:"name"`
	Hostnames  []string `json:"hostnames"`
	Parents    []Parent `json:"parents"`
	Rules      []Rule   `json:"rules"`
	Accepted   string   `json:"accepted"`
	Age        string   `json:"age"`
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

func matchesOf(rule map[string]any) []Match {
	items := objects(rule, "matches")
	out := make([]Match, 0, len(items))
	for _, m := range items {
		match := Match{}
		if path := object(m, "path"); path != nil {
			t := str(path, "type")
			if t == "" {
				t = "PathPrefix"
			}
			match.Path = t + " " + str(path, "value")
		}
		if method, ok := field(m, "method").(string); ok {
			match.Method = method
		} else if grpc := object(m, "method"); grpc != nil {
			match.Method = str(grpc, "service") + "/" + str(grpc, "method")
		}
		match.Headers = nameValues(objects(m, "headers"))
		match.QueryParams = nameValues(objects(m, "queryParams"))
		out = append(out, match)
	}
	return out
}

// nameValues renders header or query matches: "=" for exact, "~" for a
// regular expression.
func nameValues(items []map[string]any) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, h := range items {
		op := "="
		if str(h, "type") == "RegularExpression" {
			op = "~"
		}
		out = append(out, str(h, "name")+op+str(h, "value"))
	}
	return out
}

func backendsOf(rule map[string]any, namespace string) []Backend {
	items := objects(rule, "backendRefs")
	out := make([]Backend, 0, len(items))
	for _, b := range items {
		be := Backend{Group: str(b, "group"), Kind: str(b, "kind"), Namespace: str(b, "namespace"), Name: str(b, "name")}
		if be.Kind == "" {
			be.Kind = "Service"
		}
		if be.Namespace == "" {
			be.Namespace = namespace
		}
		be.Port, _ = integer(b, "port")
		if w, ok := integer(b, "weight"); ok {
			be.Weight = &w
		}
		be.Service = be.Group == "" && be.Kind == "Service"
		out = append(out, be)
	}
	return out
}

func filtersOf(rule map[string]any) []string {
	items := objects(rule, "filters")
	out := make([]string, 0, len(items))
	for _, f := range items {
		out = append(out, str(f, "type"))
	}
	return out
}

func toRoute(k Kind, obj map[string]any) Route {
	ns := str(obj, "metadata", "namespace")
	r := Route{
		Resource: k.Resource, Kind: k.Kind, APIVersion: k.APIVersion,
		Namespace: ns, Name: str(obj, "metadata", "name"),
		Hostnames: stringList(obj, "spec", "hostnames"),
		Parents:   parents(obj, ns),
		Age:       age(obj),
	}
	for _, rule := range objects(obj, "spec", "rules") {
		r.Rules = append(r.Rules, Rule{
			Name: str(rule, "name"), Matches: matchesOf(rule), Filters: filtersOf(rule), Backends: backendsOf(rule, ns),
		})
	}
	if r.Rules == nil {
		r.Rules = []Rule{}
	}
	r.Accepted = accepted(r.Parents)
	return r
}

// routeKinds are the served route kinds, in display order.
func routeKinds(kinds map[string]Kind) []Kind {
	var out []Kind
	for _, k := range ordered(kinds) {
		if k.Route {
			out = append(out, k)
		}
	}
	return out
}

// collectRoutes lists the routes of kinds in namespace ns ("" = all).
func collectRoutes(ctx context.Context, rt *kube.Runtime, kinds []Kind, ns string) ([]Route, error) {
	out := []Route{}
	for _, k := range kinds {
		list, err := rt.Dyn.Resource(k.gvr()).Namespace(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, err
		}
		for i := range list.Items {
			out = append(out, toRoute(k, list.Items[i].Object))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		return a.Kind < b.Kind
	})
	return out, nil
}

// attachableRoutes lists the routes of every namespace, since a route can
// attach to a Gateway of another namespace; a credential that may not list
// them cluster-wide gets the routes of fallback ("" = none).
func attachableRoutes(ctx context.Context, rt *kube.Runtime, kinds map[string]Kind, fallback string) ([]Route, error) {
	routes, err := collectRoutes(ctx, rt, routeKinds(kinds), "")
	if apierrors.IsForbidden(err) && fallback != "" {
		return collectRoutes(ctx, rt, routeKinds(kinds), fallback)
	}
	return routes, err
}

// maxServiceNamespaces bounds the per-namespace Service lists of
// resolveServices; more namespaces are read with one cluster-wide list.
const maxServiceNamespaces = 10

// resolveServices sets Exists on every Service backend: true or false when
// the Services of its namespace could be listed, else left null.
func resolveServices(ctx context.Context, rt *kube.Runtime, routes []Route) {
	needed := map[string]bool{}
	for _, r := range routes {
		for _, rule := range r.Rules {
			for _, b := range rule.Backends {
				if b.Service {
					needed[b.Namespace] = true
				}
			}
		}
	}
	if len(needed) == 0 {
		return
	}
	listed := map[string]bool{} // namespaces whose Services were listed ("" = all)
	exists := map[string]bool{} // "<ns>/<name>"
	list := func(ns string) {
		svcs, err := rt.CS.CoreV1().Services(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			return
		}
		listed[ns] = true
		for _, s := range svcs.Items {
			exists[s.Namespace+"/"+s.Name] = true
		}
	}
	if len(needed) > maxServiceNamespaces {
		list("")
	} else {
		for ns := range needed {
			list(ns)
		}
	}
	for i := range routes {
		for j := range routes[i].Rules {
			for k := range routes[i].Rules[j].Backends {
				b := &routes[i].Rules[j].Backends[k]
				if !b.Service || !(listed[""] || listed[b.Namespace]) {
					continue
				}
				found := exists[b.Namespace+"/"+b.Name]
				b.Exists = &found
			}
		}
	}
}

// namespaceParam reads the optional ?ns= filter.
func namespaceParam(r *http.Request) (string, error) {
	ns := r.URL.Query().Get("ns")
	if ns != "" && len(validation.IsDNS1123Label(ns)) > 0 {
		return "", reason.New(reasonNamespace, reason.Params{"value": ns})
	}
	return ns, nil
}

func badRequest(w http.ResponseWriter, err error) {
	plugin.WriteError(w, http.StatusBadRequest, plugin.CodeBadRequest, err)
}

// listRoutes serves GET /routes?ns=&resource=: the routes of every served
// route kind, or of one (e.g. resource=httproutes).
func listRoutes(w http.ResponseWriter, r *http.Request, c *plugin.Context) {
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
	selected := routeKinds(kinds)
	if resource := r.URL.Query().Get("resource"); resource != "" {
		k, ok := kinds[resource]
		switch {
		case ok && k.Route:
			selected = []Kind{k}
		case isKnownRoute(resource):
			notServed(w, resource)
			return
		default:
			badRequest(w, reason.New(reasonNotRoute, reason.Params{"resource": resource}))
			return
		}
	}
	routes, err := collectRoutes(r.Context(), c.Runtime, selected, ns)
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	resolveServices(r.Context(), c.Runtime, routes)
	plugin.WriteJSON(w, routes)
}

func isKnownRoute(resource string) bool {
	for _, k := range known {
		if k.route && k.resource == resource {
			return true
		}
	}
	return false
}

// getRoute serves GET /routes/{resource}/{ns}/{name}.
func getRoute(w http.ResponseWriter, r *http.Request, c *plugin.Context) {
	resource := r.PathValue("resource")
	kinds, err := served(c)
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	k, ok := kinds[resource]
	switch {
	case ok && k.Route:
	case isKnownRoute(resource):
		notServed(w, resource)
		return
	default:
		badRequest(w, reason.New(reasonNotRoute, reason.Params{"resource": resource}))
		return
	}
	obj, err := c.Runtime.Dyn.Resource(k.gvr()).Namespace(r.PathValue("ns")).Get(r.Context(), r.PathValue("name"), metav1.GetOptions{})
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	routes := []Route{toRoute(k, obj.Object)}
	resolveServices(r.Context(), c.Runtime, routes)
	plugin.WriteJSON(w, routes[0])
}

// refText is "kind/name", or "kind/namespace/name" for a reference to
// another namespace (certificate and CA references).
func refText(kind, namespace, name string) string {
	if namespace == "" {
		return fmt.Sprintf("%s/%s", kind, name)
	}
	return fmt.Sprintf("%s/%s/%s", kind, namespace, name)
}
