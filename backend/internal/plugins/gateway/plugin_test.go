package gateway

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
	"kubebench/internal/store"
)

func TestDetect(t *testing.T) {
	setup := func(resources ...*metav1.APIResourceList) (*Plugin, *kube.Runtime, *fake.Clientset) {
		cs := fake.NewClientset()
		cs.Resources = resources
		return &Plugin{}, kube.NewRuntimeForTest(store.Cluster{ID: 1}, cs, nil), cs
	}

	t.Run("the standard channel", func(t *testing.T) {
		p, rt, _ := setup(&metav1.APIResourceList{GroupVersion: Group + "/v1", APIResources: []metav1.APIResource{{Name: "gatewayclasses"}, {Name: "gateways", Namespaced: true}}})
		equal(t, "status", p.Detect(t.Context(), rt), plugin.Status{Available: true})
	})
	t.Run("only ReferenceGrants", func(t *testing.T) {
		p, rt, _ := setup(&metav1.APIResourceList{GroupVersion: Group + "/v1beta1", APIResources: []metav1.APIResource{{Name: "referencegrants", Namespaced: true}}})
		equal(t, "status", p.Detect(t.Context(), rt), plugin.Status{
			Reason:       "the Gateway API is not installed: the cluster does not serve gateway.networking.k8s.io Gateways",
			ReasonCode:   "gateway.not_installed",
			ReasonParams: reason.Params{"group": Group},
		})
	})
	t.Run("discovery down", func(t *testing.T) {
		p, rt, cs := setup()
		cs.PrependReactor("get", "group", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, errDiscovery
		})
		equal(t, "status", p.Detect(t.Context(), rt), plugin.Status{
			Reason:       "cannot discover the Gateway API: connection refused",
			ReasonCode:   "gateway.discovery_failed",
			ReasonParams: reason.Params{"detail": "connection refused"},
		})
	})
}

type recordingRouter map[string]plugin.Access

func (r recordingRouter) Handle(method, path string, access plugin.Access, _ plugin.HandlerFunc) {
	r[method+" "+path] = access
}

// The plugin is read-only: objects are changed through the resource editor.
func TestRoutes(t *testing.T) {
	routes := recordingRouter{}
	(&Plugin{}).Routes(routes)
	equal(t, "routes", routes, recordingRouter{
		"GET /kinds":                         plugin.AccessRead,
		"GET /gatewayclasses":                plugin.AccessRead,
		"GET /gateways":                      plugin.AccessRead,
		"GET /gateways/{ns}/{name}":          plugin.AccessRead,
		"GET /routes":                        plugin.AccessRead,
		"GET /routes/{resource}/{ns}/{name}": plugin.AccessRead,
		"GET /referencegrants":               plugin.AccessRead,
		"GET /backendtlspolicies":            plugin.AccessRead,
	})
}
