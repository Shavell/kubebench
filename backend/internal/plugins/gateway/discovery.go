package gateway

import (
	"net/http"
	"slices"
	"sort"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"

	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

// Group is the Gateway API group.
const Group = "gateway.networking.k8s.io"

type knownKind struct {
	resource, kind string
	route          bool
}

// known are the Gateway API resources the plugin reads, in display order;
// route marks the route kinds (parentRefs, rules with backendRefs).
var known = []knownKind{
	{"gatewayclasses", "GatewayClass", false},
	{"gateways", "Gateway", false},
	{"httproutes", "HTTPRoute", true},
	{"grpcroutes", "GRPCRoute", true},
	{"tlsroutes", "TLSRoute", true},
	{"tcproutes", "TCPRoute", true},
	{"udproutes", "UDPRoute", true},
	{"referencegrants", "ReferenceGrant", false},
	{"backendtlspolicies", "BackendTLSPolicy", false},
}

// Kind is a Gateway API resource the cluster serves (GET /kinds).
type Kind struct {
	Resource   string `json:"resource"`
	Kind       string `json:"kind"`
	APIVersion string `json:"apiVersion"`
	Namespaced bool   `json:"namespaced"`
	Route      bool   `json:"route"`
}

func (k Kind) gvr() schema.GroupVersionResource {
	gv, _ := schema.ParseGroupVersion(k.APIVersion)
	return gv.WithResource(k.Resource)
}

// servedKinds returns the known resources the cluster serves, by
// resource, each at the most preferred version that serves it. A cluster
// without the group serves none.
func servedKinds(d discovery.DiscoveryInterface) (map[string]Kind, error) {
	groups, err := d.ServerGroups()
	if err != nil {
		return nil, err
	}
	out := map[string]Kind{}
	for _, g := range groups.Groups {
		if g.Name != Group {
			continue
		}
		for _, gv := range versionsOf(g) {
			list, err := d.ServerResourcesForGroupVersion(gv)
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			for _, r := range list.APIResources {
				if _, seen := out[r.Name]; seen {
					continue
				}
				for _, k := range known {
					if k.resource == r.Name {
						out[r.Name] = Kind{Resource: r.Name, Kind: k.kind, APIVersion: gv, Namespaced: r.Namespaced, Route: k.route}
					}
				}
			}
		}
	}
	return out, nil
}

// versionsOf is the order in which a group's versions are read: the
// preferred version first, then the others as discovery lists them.
func versionsOf(g metav1.APIGroup) []string {
	versions := []string{g.PreferredVersion.GroupVersion}
	for _, v := range g.Versions {
		if v.GroupVersion != g.PreferredVersion.GroupVersion {
			versions = append(versions, v.GroupVersion)
		}
	}
	return versions
}

// ordered returns kinds in the display order of known.
func ordered(kinds map[string]Kind) []Kind {
	out := make([]Kind, 0, len(kinds))
	for _, k := range kinds {
		out = append(out, k)
	}
	order := func(resource string) int {
		return slices.IndexFunc(known, func(k knownKind) bool { return k.resource == resource })
	}
	sort.Slice(out, func(i, j int) bool { return order(out[i].Resource) < order(out[j].Resource) })
	return out
}

// served reads the served kinds from the runtime's cached discovery,
// which is refreshed whenever a CRD changes.
func served(c *plugin.Context) (map[string]Kind, error) {
	return servedKinds(c.Runtime.Discovery())
}

// notServed is the 503 capability_unavailable of a resource the cluster
// does not serve.
func notServed(w http.ResponseWriter, resource string) {
	plugin.WriteError(w, http.StatusServiceUnavailable, plugin.CodeCapabilityUnavailable,
		reason.New(reasonNotServed, reason.Params{"resource": resource, "group": Group}))
}

// listKinds serves GET /kinds.
func listKinds(w http.ResponseWriter, _ *http.Request, c *plugin.Context) {
	kinds, err := served(c)
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	plugin.WriteJSON(w, ordered(kinds))
}
