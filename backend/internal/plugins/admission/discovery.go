package admission

import (
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
)

// The API groups the plugin reads.
const (
	groupNative      = "admissionregistration.k8s.io"
	groupKyverno     = "kyverno.io"
	groupReports     = "wgpolicyk8s.io"
	groupOpenReports = "openreports.io"
	groupTemplates   = "templates.gatekeeper.sh"
	groupConstraints = "constraints.gatekeeper.sh"
)

// Engine ids: the policy engines of the overview.
const (
	engineVAP        = "vap"
	engineMAP        = "map"
	engineKyverno    = "kyverno"
	engineGatekeeper = "gatekeeper"
)

var discoveredGroups = map[string]bool{
	groupNative: true, groupKyverno: true, groupReports: true, groupOpenReports: true,
	groupTemplates: true, groupConstraints: true,
}

// resourceInfo is a served resource at the most preferred version that
// serves it.
type resourceInfo struct {
	GVR        schema.GroupVersionResource
	Kind       string
	Namespaced bool
}

func (r resourceInfo) apiVersion() string { return r.GVR.GroupVersion().String() }

// catalog holds the served resources of the plugin's groups.
type catalog map[schema.GroupResource]resourceInfo

func (c catalog) get(group, resource string) (resourceInfo, bool) {
	r, ok := c[schema.GroupResource{Group: group, Resource: resource}]
	return r, ok
}

// constraints are the served Gatekeeper constraint kinds (one resource
// per ConstraintTemplate).
func (c catalog) constraints() []resourceInfo {
	var out []resourceInfo
	for gr, r := range c {
		if gr.Group == groupConstraints {
			out = append(out, r)
		}
	}
	return out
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

// discover reads the served resources of the plugin's groups.
func discover(d discovery.DiscoveryInterface) (catalog, error) {
	groups, err := d.ServerGroups()
	if err != nil {
		return nil, err
	}
	out := catalog{}
	for _, g := range groups.Groups {
		if !discoveredGroups[g.Name] {
			continue
		}
		for _, gvText := range versionsOf(g) {
			list, err := d.ServerResourcesForGroupVersion(gvText)
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			gv, err := schema.ParseGroupVersion(gvText)
			if err != nil {
				continue
			}
			for _, r := range list.APIResources {
				gr := schema.GroupResource{Group: g.Name, Resource: r.Name}
				if _, seen := out[gr]; seen || strings.Contains(r.Name, "/") {
					continue
				}
				out[gr] = resourceInfo{GVR: gv.WithResource(r.Name), Kind: r.Kind, Namespaced: r.Namespaced}
			}
		}
	}
	return out, nil
}
