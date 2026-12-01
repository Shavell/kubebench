package gateway

import (
	"context"
	"net/http"
	"sort"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

// Match is one match of a rule: HTTP path ("PathPrefix /api"), method (an
// HTTP method or gRPC "service/method"), headers and query parameters
// ("name=value", "name~regex").
type Match struct {
	Path        string   `json:"path,omitempty"`
	Method      string   `json:"method,omitempty"`
	Headers     []string `json:"headers,omitempty"`
	QueryParams []string `json:"queryParams,omitempty"`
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
	sortRoutes(out)
	return out, nil
}

// sortRoutes sorts routes by namespace, name and kind.
func sortRoutes(out []Route) {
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
		k, verdict := routeKind(kinds, resource)
		switch verdict {
		case routeServed:
			selected = []Kind{k}
		case routeNotServed:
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

// Verdicts of routeKind on a requested route resource.
const (
	routeServed    = iota // a route kind the cluster serves
	routeNotServed        // a Gateway API route kind the cluster does not serve
	notARoute             // anything else
)

// routeKind is the served route kind of resource, with the verdict on it.
func routeKind(kinds map[string]Kind, resource string) (Kind, int) {
	k, ok := kinds[resource]
	switch {
	case ok && k.Route:
		return k, routeServed
	case isKnownRoute(resource):
		return k, routeNotServed
	}
	return k, notARoute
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
	k, verdict := routeKind(kinds, resource)
	switch verdict {
	case routeServed:
	case routeNotServed:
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
