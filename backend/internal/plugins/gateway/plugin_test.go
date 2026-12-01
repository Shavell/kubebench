package gateway

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/store"
)

func TestDetect(t *testing.T) {
	tests := []struct {
		name      string
		resources []*metav1.APIResourceList
		available bool
	}{
		{name: "no Gateway API"},
		{
			name:      "standard channel",
			resources: []*metav1.APIResourceList{{GroupVersion: Group + "/v1", APIResources: []metav1.APIResource{{Name: "gatewayclasses"}, {Name: "gateways", Namespaced: true}}}},
			available: true,
		},
		{
			name:      "only ReferenceGrants",
			resources: []*metav1.APIResourceList{{GroupVersion: Group + "/v1beta1", APIResources: []metav1.APIResource{{Name: "referencegrants", Namespaced: true}}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cs := fake.NewClientset()
			cs.Resources = tt.resources
			st := (&Plugin{}).Detect(t.Context(), kube.NewRuntimeForTest(store.Cluster{ID: 1}, cs, nil))
			if st.Available != tt.available || (!st.Available && st.Reason == "") {
				t.Fatalf("status = %+v", st)
			}
		})
	}
}

type recordingRouter map[string]plugin.Access

func (r recordingRouter) Handle(method, path string, access plugin.Access, _ plugin.HandlerFunc) {
	r[method+" "+path] = access
}

// The plugin is read-only: objects are changed through the resource editor.
func TestRouteAccessLevels(t *testing.T) {
	routes := recordingRouter{}
	(&Plugin{}).Routes(routes)
	want := []string{
		"GET /kinds", "GET /gatewayclasses", "GET /gateways", "GET /gateways/{ns}/{name}",
		"GET /routes", "GET /routes/{resource}/{ns}/{name}", "GET /referencegrants", "GET /backendtlspolicies",
	}
	if len(routes) != len(want) {
		t.Fatalf("routes = %v", routes)
	}
	for _, route := range want {
		if routes[route] != plugin.AccessRead {
			t.Errorf("%s: access %d, want read", route, routes[route])
		}
	}
}

func TestServedKindsPrefersTheFirstServingVersion(t *testing.T) {
	cs := fake.NewClientset()
	cs.Resources = []*metav1.APIResourceList{
		{GroupVersion: Group + "/v1", APIResources: []metav1.APIResource{{Name: "httproutes", Namespaced: true}, {Name: "httproutes/status", Namespaced: true}}},
		{GroupVersion: Group + "/v1beta1", APIResources: []metav1.APIResource{{Name: "httproutes", Namespaced: true}, {Name: "referencegrants", Namespaced: true}}},
		{GroupVersion: Group + "/v1alpha2", APIResources: []metav1.APIResource{{Name: "tcproutes", Namespaced: true}, {Name: "widgets"}}},
	}
	kinds, err := servedKinds(cs.Discovery())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"httproutes": Group + "/v1", "referencegrants": Group + "/v1beta1", "tcproutes": Group + "/v1alpha2"}
	if len(kinds) != len(want) {
		t.Fatalf("kinds = %+v", kinds)
	}
	for resource, gv := range want {
		if kinds[resource].APIVersion != gv {
			t.Errorf("%s at %q, want %q", resource, kinds[resource].APIVersion, gv)
		}
	}
	if !kinds["tcproutes"].Route || kinds["referencegrants"].Route {
		t.Errorf("route flags: %+v", kinds)
	}
	if got := ordered(kinds); got[0].Resource != "httproutes" || got[2].Resource != "referencegrants" {
		t.Errorf("order = %+v", got)
	}
}
