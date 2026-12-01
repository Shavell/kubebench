package gateway

import (
	"context"
	"sort"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"kubebench/internal/kube"
)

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

// maxServiceNamespaces bounds the per-namespace Service lists of
// resolveServices; more namespaces are read with one cluster-wide list.
const maxServiceNamespaces = 10

// resolveServices sets Exists on every Service backend: true or false when
// the Services of its namespace could be listed, else left null.
func resolveServices(ctx context.Context, rt *kube.Runtime, routes []Route) {
	needed := neededNamespaces(routes)
	if len(needed) == 0 {
		return
	}
	listed := map[string]bool{} // namespaces whose Services were listed ("" = all)
	exists := map[string]bool{} // "<ns>/<name>"
	for _, ns := range listScopes(needed) {
		svcs, err := rt.CS.CoreV1().Services(ns).List(ctx, metav1.ListOptions{})
		if err != nil {
			continue
		}
		listed[ns] = true
		for _, s := range svcs.Items {
			exists[s.Namespace+"/"+s.Name] = true
		}
	}
	markExists(routes, listed, exists)
}

// neededNamespaces are the namespaces of the routes' Service backends.
func neededNamespaces(routes []Route) map[string]bool {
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
	return needed
}

// listScopes are the namespaces whose Services resolveServices lists, in
// order: each needed namespace, or "" (all) for more than
// maxServiceNamespaces.
func listScopes(needed map[string]bool) []string {
	if len(needed) > maxServiceNamespaces {
		return []string{""}
	}
	out := make([]string, 0, len(needed))
	for ns := range needed {
		out = append(out, ns)
	}
	sort.Strings(out)
	return out
}

// markExists sets Exists on the Service backends of the listed namespaces
// ("" = all): whether exists holds their "<ns>/<name>".
func markExists(routes []Route, listed, exists map[string]bool) {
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
