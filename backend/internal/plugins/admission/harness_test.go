package admission

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/store"
)

// The test cluster: discovery of the policy resources it serves, a fake
// dynamic client holding its policies and a fake clientset holding its
// webhook configurations.

// res is a policy resource the test cluster can serve.
type res struct {
	group, version, resource, kind string
	namespaced                     bool
}

var (
	vapRes           = res{groupNative, "v1", "validatingadmissionpolicies", "ValidatingAdmissionPolicy", false}
	vapBindingRes    = res{groupNative, "v1", "validatingadmissionpolicybindings", "ValidatingAdmissionPolicyBinding", false}
	mapRes           = res{groupNative, "v1beta1", "mutatingadmissionpolicies", "MutatingAdmissionPolicy", false}
	mapBindingRes    = res{groupNative, "v1beta1", "mutatingadmissionpolicybindings", "MutatingAdmissionPolicyBinding", false}
	clusterPolRes    = res{groupKyverno, "v1", "clusterpolicies", "ClusterPolicy", false}
	policyRes        = res{groupKyverno, "v1", "policies", "Policy", true}
	reportRes        = res{groupReports, "v1alpha2", "policyreports", "PolicyReport", true}
	clusterReportRes = res{groupReports, "v1alpha2", "clusterpolicyreports", "ClusterPolicyReport", false}
	openReportRes    = res{groupOpenReports, "v1alpha1", "reports", "Report", true}
	templateRes      = res{groupTemplates, "v1", "constrainttemplates", "ConstraintTemplate", false}
	constraintRes    = res{groupConstraints, "v1beta1", "k8srequiredlabels", "K8sRequiredLabels", false}
)

func (r res) gvr() schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: r.group, Version: r.version, Resource: r.resource}
}

func (r res) info() resourceInfo {
	return resourceInfo{GVR: r.gvr(), Kind: r.kind, Namespaced: r.namespaced}
}

// object is an object of r with the given top-level fields.
func (r res) object(ns, name string, fields map[string]any) *unstructured.Unstructured {
	meta := map[string]any{"name": name}
	if ns != "" {
		meta["namespace"] = ns
	}
	o := map[string]any{"apiVersion": r.group + "/" + r.version, "kind": r.kind, "metadata": meta}
	for k, v := range fields {
		o[k] = v
	}
	return &unstructured.Unstructured{Object: o}
}

type testCluster struct {
	ctx *plugin.Context
	cs  *fake.Clientset
	dyn *dynamicfake.FakeDynamicClient
}

// newCluster serves the resources of served and holds objects (policy
// objects as *unstructured.Unstructured of a served res, webhook
// configurations as their typed objects).
func newCluster(t *testing.T, served []res, objects ...runtime.Object) *testCluster {
	t.Helper()
	listKinds := map[schema.GroupVersionResource]string{}
	byGVK := map[schema.GroupVersionKind]res{}
	byGV := map[string]*metav1.APIResourceList{}
	var lists []*metav1.APIResourceList
	for _, r := range served {
		listKinds[r.gvr()] = r.kind + "List"
		byGVK[r.gvr().GroupVersion().WithKind(r.kind)] = r
		gv := r.group + "/" + r.version
		if byGV[gv] == nil {
			byGV[gv] = &metav1.APIResourceList{GroupVersion: gv}
			lists = append(lists, byGV[gv])
		}
		byGV[gv].APIResources = append(byGV[gv].APIResources, metav1.APIResource{Name: r.resource, Kind: r.kind, Namespaced: r.namespaced})
	}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds)
	var typed []runtime.Object
	for _, o := range objects {
		u, ok := o.(*unstructured.Unstructured)
		if !ok {
			typed = append(typed, o)
			continue
		}
		r, ok := byGVK[u.GroupVersionKind()]
		if !ok {
			t.Fatalf("the test cluster does not serve %s", u.GroupVersionKind())
		}
		if _, err := dyn.Resource(r.gvr()).Namespace(u.GetNamespace()).Create(t.Context(), u.DeepCopy(), metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	cs := fake.NewClientset(typed...)
	cs.Resources = lists
	rt := kube.NewRuntimeForTest(store.Cluster{ID: 1}, cs, dyn)
	return &testCluster{ctx: &plugin.Context{Runtime: rt, User: &store.User{Username: "alice"}}, cs: cs, dyn: dyn}
}

func (c *testCluster) catalog(t *testing.T) catalog {
	t.Helper()
	cat, err := discover(c.ctx.Runtime.Discovery())
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

// breakDiscovery makes every discovery request fail to connect.
func (c *testCluster) breakDiscovery() {
	c.cs.PrependReactor("get", "group", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errConnection
	})
}

// forbid makes the API server refuse cluster-wide lists of r the way
// RBAC does.
func (c *testCluster) forbid(r res) {
	c.dyn.PrependReactor("list", r.resource, func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, forbidden(r.group, r.resource)
	})
}

// fail makes every list of r fail with err.
func (c *testCluster) fail(r res, err error) {
	c.dyn.PrependReactor("list", r.resource, func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, err
	})
}

// forbidden is the API server's RBAC denial of a cluster-wide list.
func forbidden(group, resource string) error {
	return apierrors.NewForbidden(schema.GroupResource{Group: group, Resource: resource}, "",
		errors.New(`User "alice" cannot list resource "`+resource+`" in API group "`+group+`" at the cluster scope`))
}

// forbiddenText is the error text of forbidden, as KubeBench explains it.
func forbiddenText(group, resource string) string {
	return "no permission to list " + resource + "." + group + " at the cluster scope (Kubernetes RBAC of alice)"
}

func forbiddenParams(group, resource string) map[string]any {
	return map[string]any{"user": "alice", "verb": "list", "resource": resource + "." + group}
}

// errConnection is a failure that is not a Kubernetes status.
var errConnection = errors.New("connection refused")

// discoveryDown is the response to a request while discovery fails.
var discoveryDown = plugin.ErrorBody{Error: "connection refused", Code: "kubernetes"}

// serve sends GET target to handler h with the route's path values
// ("group", "kyverno.io", ...) as the plugin router would.
func serve(c *testCluster, h plugin.HandlerFunc, target string, pathValues ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	for i := 0; i+1 < len(pathValues); i += 2 {
		r.SetPathValue(pathValues[i], pathValues[i+1])
	}
	rec := httptest.NewRecorder()
	h(rec, r, c.ctx)
	return rec
}

// body decodes a response body.
func body[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %q: %v", rec.Body, err)
	}
	return out
}

// failWith is a reactor that fails every request it sees with err.
func failWith(err error) k8stesting.ReactionFunc {
	return func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, err }
}
