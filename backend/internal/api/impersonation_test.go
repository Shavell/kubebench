package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	authv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	fakediscovery "k8s.io/client-go/discovery/fake"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/store"
	"kubebench/internal/watch"
)

// impersonationEnv is a testEnv whose cluster impersonates: the stored
// credential (e.cs) may impersonate the users in permitted (and any
// group); each user's view gets its own fake clientset, whose access
// reviews and lists follow rules[user] ("verb resource namespace", "*"
// namespace = all).
type impersonationEnv struct {
	*testEnv
	mu        sync.Mutex
	permitted []string
	rules     map[string][]string
	views     map[string]*fake.Clientset
}

func newImpersonationEnv(t *testing.T) *impersonationEnv {
	t.Helper()
	ie := &impersonationEnv{testEnv: newTestEnv(t, nil), rules: map[string][]string{}, views: map[string]*fake.Clientset{}}
	ie.permitted = []string{"kubebench:admin", "kubebench:alice"}
	ie.cs.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview)
		attrs := review.Spec.ResourceAttributes
		ie.mu.Lock()
		defer ie.mu.Unlock()
		switch {
		case attrs.Verb != "impersonate":
			review.Status.Allowed = true
		case attrs.Resource == "users":
			review.Status.Allowed = slices.Contains(ie.permitted, attrs.Name)
		default:
			review.Status.Allowed = true
		}
		return true, review, nil
	})
	ie.viewClients = func(config *rest.Config) (kubernetes.Interface, dynamic.Interface) {
		user := config.Impersonate.UserName
		cs := fake.NewClientset(
			&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "web-1", Namespace: "default"}},
			&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default"}},
		)
		cs.Discovery().(*fakediscovery.FakeDiscovery).Resources = ie.cs.Discovery().(*fakediscovery.FakeDiscovery).Resources
		allow := func(verb, resource, namespace string) bool {
			ie.mu.Lock()
			defer ie.mu.Unlock()
			for _, r := range ie.rules[user] {
				var v, res, ns string
				fmt.Sscan(r, &v, &res, &ns)
				if (v == verb || v == "*") && res == resource && (ns == "*" || ns == namespace) {
					return true
				}
			}
			return false
		}
		cs.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
			review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview)
			a := review.Spec.ResourceAttributes
			review.Status.Allowed = allow(a.Verb, a.Resource, a.Namespace)
			return true, review, nil
		})
		cs.PrependReactor("*", "*", func(action k8stesting.Action) (bool, runtime.Object, error) {
			res := action.GetResource().Resource
			if res == "selfsubjectaccessreviews" || allow(action.GetVerb(), res, action.GetNamespace()) {
				return false, nil, nil
			}
			ns := action.GetNamespace()
			scope := "at the cluster scope"
			if ns != "" {
				scope = fmt.Sprintf("in the namespace %q", ns)
			}
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: res}, "",
				fmt.Errorf("User %q cannot %s resource %q in API group \"\" %s", user, action.GetVerb(), res, scope))
		})
		ie.mu.Lock()
		ie.views[user] = cs
		ie.mu.Unlock()
		dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
			{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}: "CustomResourceDefinitionList",
		})
		return cs, dyn
	}
	return ie
}

func (ie *impersonationEnv) enable(t *testing.T, settings map[string]any) {
	t.Helper()
	expect(t, ie.do(http.MethodPatch, fmt.Sprintf("/api/clusters/%d", ie.cluster), "admin",
		map[string]any{"impersonation": settings}), http.StatusOK, "")
}

func (ie *impersonationEnv) view(user string) *fake.Clientset {
	ie.mu.Lock()
	defer ie.mu.Unlock()
	return ie.views[user]
}

func TestImpersonationToggle(t *testing.T) {
	ie := newImpersonationEnv(t)
	clusters := decode[[]clusterView](t, ie.do(http.MethodGet, "/api/clusters", "admin", nil))
	if s := clusters[0].Impersonation; s == nil || s.Enabled || s.UserPrefix != store.DefaultImpersonationUserPrefix {
		t.Fatalf("settings before = %+v", s)
	}
	// Only admins change and see them.
	expect(t, ie.do(http.MethodPatch, fmt.Sprintf("/api/clusters/%d", ie.cluster), "alice",
		map[string]any{"impersonation": map[string]any{"enabled": true}}), http.StatusForbidden, plugin.CodeAdminRequired)
	if c := decode[[]clusterView](t, ie.do(http.MethodGet, "/api/clusters", "alice", nil)); c[0].Impersonation != nil {
		t.Fatal("a non-admin sees the impersonation settings")
	}
	for _, bad := range []map[string]any{
		{"enabled": true, "groupPrefix": "system:"},
		{"userPrefix": "a b"},
	} {
		rec := ie.do(http.MethodPatch, fmt.Sprintf("/api/clusters/%d", ie.cluster), "admin", map[string]any{"impersonation": bad})
		expect(t, rec, http.StatusBadRequest, plugin.CodeBadRequest)
		if body := decode[plugin.ErrorBody](t, rec); body.Reason != "impersonation.invalid_prefix" {
			t.Fatalf("reason = %q", body.Reason)
		}
	}
	ie.enable(t, map[string]any{"enabled": true, "groupPrefix": "oidc:", "roleGroup": true})
	c, _ := ie.store.GetCluster(ie.cluster)
	want := store.Impersonation{Enabled: true, UserPrefix: "kubebench:", GroupPrefix: "oidc:", RoleGroup: true}
	if c.Impersonation != want {
		t.Fatalf("stored = %+v", c.Impersonation)
	}
	last := ie.audit()[0]
	if last.Action != "PATCH /api/clusters/{id}" || last.Detail != `{"impersonation":{"enabled":true,"userPrefix":"kubebench:","externalUserPrefix":"","groupPrefix":"oidc:","roleGroup":true,"sourceExtra":false}}` {
		t.Fatalf("audit = %+v", last)
	}
	// Turning it off keeps the prefixes.
	ie.enable(t, map[string]any{"enabled": false})
	if c, _ := ie.store.GetCluster(ie.cluster); c.Impersonation.Enabled || c.Impersonation.GroupPrefix != "oidc:" {
		t.Fatalf("after off = %+v", c.Impersonation)
	}
}

func TestImpersonatedRequests(t *testing.T) {
	ie := newImpersonationEnv(t)
	ie.rules["kubebench:alice"] = []string{"list pods default", "get deployments default", "patch deployments default"}
	ie.enable(t, map[string]any{"enabled": true, "roleGroup": true})

	info := decode[infoView](t, ie.do(http.MethodGet, "/api/info", "alice", nil))
	if info.Impersonation == nil || info.Impersonation.User != "kubebench:alice" ||
		!slices.Equal(info.Impersonation.Groups, []string{"kubebench:role:operator"}) || info.ClusterError != "" {
		t.Fatalf("info = %+v / %+v", info.Impersonation, info.ClusterError)
	}

	before := len(ie.cs.Actions())
	expect(t, ie.do(http.MethodGet, "/api/pods?ns=default", "alice", nil), http.StatusOK, "")
	alice := ie.view("kubebench:alice")
	if alice == nil {
		t.Fatal("no view for alice")
	}
	listed := func(cs *fake.Clientset, resource string) bool {
		for _, a := range cs.Actions() {
			if a.GetVerb() == "list" && a.GetResource().Resource == resource {
				return true
			}
		}
		return false
	}
	if !listed(alice, "pods") {
		t.Fatal("alice's list did not go through her view")
	}
	for _, a := range ie.cs.Actions()[before:] {
		if a.GetResource().Resource == "pods" {
			t.Fatalf("the stored credential listed pods for alice: %v", a)
		}
	}
	// The cluster's RBAC is an additional gate: the refusal is explained.
	rec := ie.do(http.MethodGet, "/api/pods?ns=kube-system", "alice", nil)
	expect(t, rec, http.StatusForbidden, plugin.CodeKubernetes)
	if body := decode[plugin.ErrorBody](t, rec); body.Reason != "kubernetes.forbidden_namespace" || body.Params["user"] != "kubebench:alice" {
		t.Fatalf("refusal = %+v", body)
	}

	// Audited requests record whom they were sent as.
	expect(t, ie.do(http.MethodPost, "/api/deployments/scale?ns=default&name=web&replicas=3", "alice", nil), http.StatusOK, "")
	last := ie.audit()[0]
	if last.ImpersonatedUser != "kubebench:alice" || last.ImpersonatedGroups != "kubebench:role:operator" {
		t.Fatalf("audit = %+v", last)
	}
	page := decode[auditPage](t, ie.do(http.MethodGet, "/api/audit?limit=1", "admin", nil))
	if page.Items[0].ImpersonatedUser != "kubebench:alice" {
		t.Fatalf("audit API = %+v", page.Items[0])
	}
	// KubeBench's roles stay the outer gate.
	expect(t, ie.do(http.MethodPost, "/api/deployments/scale?ns=default&name=web&replicas=1", "bob", nil),
		http.StatusForbidden, plugin.CodeForbiddenRole)
}

func TestImpersonationNotPermitted(t *testing.T) {
	ie := newImpersonationEnv(t)
	ie.enable(t, map[string]any{"enabled": true})
	// bob's identity may not be impersonated by the stored credential.
	before := len(ie.cs.Actions())
	rec := ie.do(http.MethodGet, "/api/pods?ns=default", "bob", nil)
	expect(t, rec, http.StatusServiceUnavailable, plugin.CodeCapabilityUnavailable)
	body := decode[plugin.ErrorBody](t, rec)
	if body.Reason != "impersonation.not_permitted" || body.Params["name"] != "kubebench:bob" || body.Params["resource"] != "users" {
		t.Fatalf("refusal = %+v", body)
	}
	for _, a := range ie.cs.Actions()[before:] {
		if a.GetResource().Resource != "selfsubjectaccessreviews" {
			t.Fatalf("a refused impersonation fell back to the stored credential: %v", a)
		}
	}
	info := decode[infoView](t, ie.do(http.MethodGet, "/api/info", "bob", nil))
	if info.ClusterErrorReason != "impersonation.not_permitted" || info.Impersonation == nil || info.Impersonation.User != "kubebench:bob" {
		t.Fatalf("info = %+v", info)
	}
	// KubeBench's role gate comes first: bob, a viewer, is refused by it.
	expect(t, ie.do(http.MethodPost, "/api/deployments/scale?ns=default&name=web&replicas=1", "bob", nil),
		http.StatusForbidden, plugin.CodeForbiddenRole)
	// Refused attempts are audited with the identity KubeBench tried.
	ie.mu.Lock()
	ie.permitted = nil
	ie.mu.Unlock()
	ie.addUser("carol", store.RoleUser, store.ClusterRoleOperator)
	expect(t, ie.do(http.MethodPost, "/api/deployments/scale?ns=default&name=web&replicas=1", "carol", nil),
		http.StatusServiceUnavailable, plugin.CodeCapabilityUnavailable)
	if last := ie.audit()[0]; last.Username != "carol" || last.Status != http.StatusServiceUnavailable || last.ImpersonatedUser != "kubebench:carol" {
		t.Fatalf("audit = %+v", last)
	}
}

func TestAccessReview(t *testing.T) {
	ie := newImpersonationEnv(t)
	checks := map[string]any{"checks": []map[string]string{
		{"verb": "delete", "resource": "pods", "namespace": "default"},
		{"verb": "create", "resource": "pods", "subresource": "exec", "namespace": "default"},
	}}
	// Without impersonation nothing is enforced.
	res := decode[accessReviewResult](t, ie.do(http.MethodPost, "/api/access/review", "alice", checks))
	if res.Enforced || len(res.Results) != 2 || !res.Results[0].Allowed || !res.Results[1].Allowed {
		t.Fatalf("off = %+v", res)
	}
	ie.rules["kubebench:alice"] = []string{"delete pods default"}
	ie.enable(t, map[string]any{"enabled": true})
	res = decode[accessReviewResult](t, ie.do(http.MethodPost, "/api/access/review", "alice", checks))
	if !res.Enforced || res.User != "kubebench:alice" || !res.Results[0].Allowed || res.Results[1].Allowed {
		t.Fatalf("on = %+v", res)
	}
	expect(t, ie.do(http.MethodPost, "/api/access/review", "alice", map[string]any{"checks": []any{}}),
		http.StatusBadRequest, plugin.CodeBadRequest)
}

func TestImpersonatedMetricsNeedMetricsAccess(t *testing.T) {
	ie := newImpersonationEnv(t)
	ie.enable(t, map[string]any{"enabled": true})
	rec := ie.do(http.MethodGet, "/api/metrics/cluster?metric=cpu", "alice", nil)
	expect(t, rec, http.StatusForbidden, plugin.CodeKubernetes)
	if body := decode[plugin.ErrorBody](t, rec); body.Reason != "kubernetes.forbidden_cluster" || body.Params["resource"] != "nodes.metrics.k8s.io" {
		t.Fatalf("refusal = %+v", body)
	}
	rec = ie.do(http.MethodGet, "/api/metrics/pod?metric=cpu&ns=default&pod=web-1", "alice", nil)
	if body := decode[plugin.ErrorBody](t, rec); body.Reason != "kubernetes.forbidden_namespace" {
		t.Fatalf("pod refusal = %+v", body)
	}
}

func TestChangeFilter(t *testing.T) {
	ie := newImpersonationEnv(t)
	ie.cs.Discovery().(*fakediscovery.FakeDiscovery).Resources = []*metav1.APIResourceList{
		{GroupVersion: "v1", APIResources: []metav1.APIResource{
			{Name: "pods", Kind: "Pod", Namespaced: true},
			{Name: "nodes", Kind: "Node"},
			{Name: "configmaps", Kind: "ConfigMap", Namespaced: true},
		}},
	}
	ie.rules["kubebench:alice"] = []string{"list pods team-a", "list configmaps *"}
	ie.enable(t, map[string]any{"enabled": true})
	cluster, _ := ie.store.GetCluster(ie.cluster)
	rt, err := ie.srv.manager.Runtime(cluster)
	if err != nil {
		t.Fatal(err)
	}
	user, _ := ie.store.GetUser(ie.users["alice"])
	view, _, err := ie.srv.userRuntime(user, store.ClusterRoleOperator, rt)
	if err != nil {
		t.Fatal(err)
	}
	f := newChangeFilter(view)
	got := f.keep(context.Background(), []watch.Change{
		{Topic: "pods", Namespace: "team-a"},
		{Topic: "pods", Namespace: "team-b"},
		{Topic: "nodes", Namespace: ""},
		{Topic: "configmaps", Namespace: "team-b"},
		{Topic: "pods", Namespace: ""}, // an overflow: only the namespaces seen allowed
	})
	want := []watch.Change{
		{Topic: "pods", Namespace: "team-a"},
		{Topic: "configmaps", Namespace: "team-b"},
		{Topic: "pods", Namespace: "team-a"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("kept %v, want %v", got, want)
	}
	if !kubeSameHub(view, rt) {
		t.Fatal("the view does not share the hub")
	}
}

func kubeSameHub(a, b *kube.Runtime) bool { return a.Watch() == b.Watch() }

func TestStreamsEndWhenImpersonationChanges(t *testing.T) {
	ie := newImpersonationEnv(t)
	cluster, _ := ie.store.GetCluster(ie.cluster)
	user, _ := ie.store.GetUser(ie.users["alice"])
	c := &call{user: user, token: ie.tokens["alice"], cluster: cluster, role: store.ClusterRoleOperator}
	if err := ie.srv.stillAllowed(c, accessRead); err != nil {
		t.Fatalf("unchanged: %v", err)
	}
	ie.enable(t, map[string]any{"enabled": true})
	err := ie.srv.stillAllowed(c, accessRead)
	if code, _, _ := reasonOf(err); code != "impersonation.changed" {
		t.Fatalf("after the change: %v", err)
	}
}

func reasonOf(err error) (string, map[string]any, bool) {
	ae, ok := err.(*apiError)
	if !ok {
		return "", nil, false
	}
	return ae.reason.String(), nil, true
}
