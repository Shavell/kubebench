package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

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

	metafake "k8s.io/client-go/metadata/fake"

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

func newImpersonationEnv(t *testing.T, plugins ...plugin.Plugin) *impersonationEnv {
	t.Helper()
	ie := &impersonationEnv{testEnv: newTestEnv(t, nil, plugins...), rules: map[string][]string{}, views: map[string]*fake.Clientset{}}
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

// addExternal signs in an OIDC user with groups, an operator on the test
// cluster, and returns their name for do.
func (ie *impersonationEnv) addExternal(t *testing.T, name string, groups ...string) string {
	t.Helper()
	u, err := ie.store.SignInExternal(store.ExternalAccount{Source: store.UserSourceOIDC, Subject: "sub-" + name, Username: name,
		Role: store.RoleUser, Groups: groups, ClusterRoles: map[int64]string{ie.cluster: store.ClusterRoleOperator}})
	if err != nil {
		t.Fatal(err)
	}
	if err := ie.store.SetActiveCluster(u.ID, ie.cluster); err != nil {
		t.Fatal(err)
	}
	token, err := ie.store.CreateSession(u.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ie.users[name], ie.tokens[name] = u.ID, token
	return name
}

// permit lets the stored credential impersonate users too.
func (ie *impersonationEnv) permit(users ...string) {
	ie.mu.Lock()
	defer ie.mu.Unlock()
	ie.permitted = append(ie.permitted, users...)
}

// reviewsOf counts the impersonation reviews the stored credential was asked.
func (ie *impersonationEnv) impersonationReviews() int {
	n := 0
	for _, a := range ie.cs.Actions() {
		if a.GetResource().Resource == "selfsubjectaccessreviews" {
			n++
		}
	}
	return n
}

// errorBody decodes an error response.
func errorBody(t *testing.T, rec *httptest.ResponseRecorder) plugin.ErrorBody {
	t.Helper()
	return decode[plugin.ErrorBody](t, rec)
}

func sameBody(t *testing.T, got, want plugin.ErrorBody) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("error body = %+v, want %+v", got, want)
	}
}

// GET /api/clusters
func TestGetClustersImpersonation(t *testing.T) {
	t.Run("200: an admin sees the settings a cluster starts with", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		rec := ie.do(http.MethodGet, "/api/clusters", "admin", nil)
		expect(t, rec, http.StatusOK, "")
		want := &store.Impersonation{UserPrefix: store.DefaultImpersonationUserPrefix}
		if got := decode[[]clusterView](t, rec)[0].Impersonation; !reflect.DeepEqual(got, want) {
			t.Fatalf("settings = %+v, want %+v", got, want)
		}
	})

	t.Run("200: a non-admin sees no settings", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.enable(t, map[string]any{"enabled": true})
		rec := ie.do(http.MethodGet, "/api/clusters", "alice", nil)
		expect(t, rec, http.StatusOK, "")
		if got := decode[[]clusterView](t, rec)[0].Impersonation; got != nil {
			t.Fatalf("settings = %+v, want none", got)
		}
	})
}

// PATCH /api/clusters/{id}
func TestPatchClusterImpersonation(t *testing.T) {
	path := func(ie *impersonationEnv) string { return fmt.Sprintf("/api/clusters/%d", ie.cluster) }
	settings := func(t *testing.T, ie *impersonationEnv) *store.Impersonation {
		t.Helper()
		return decode[[]clusterView](t, ie.do(http.MethodGet, "/api/clusters", "admin", nil))[0].Impersonation
	}

	t.Run("200: enabling stores the settings", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		rec := ie.do(http.MethodPatch, path(ie), "admin",
			map[string]any{"impersonation": map[string]any{"enabled": true, "groupPrefix": "oidc:", "roleGroup": true}})
		expect(t, rec, http.StatusOK, "")
		want := &store.Impersonation{Enabled: true, UserPrefix: "kubebench:", GroupPrefix: "oidc:", RoleGroup: true}
		if got := settings(t, ie); !reflect.DeepEqual(got, want) {
			t.Fatalf("settings = %+v, want %+v", got, want)
		}
		wantAudit := `{"impersonation":{"enabled":true,"userPrefix":"kubebench:","externalUserPrefix":"","groupPrefix":"oidc:","roleGroup":true,"sourceExtra":false}}`
		if last := ie.audit()[0]; last.Action != "PATCH /api/clusters/{id}" || last.Detail != wantAudit {
			t.Fatalf("audit = %s %s, want the settings", last.Action, last.Detail)
		}
	})

	t.Run("200: turning it off keeps the prefixes", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.enable(t, map[string]any{"enabled": true, "groupPrefix": "oidc:"})
		rec := ie.do(http.MethodPatch, path(ie), "admin", map[string]any{"impersonation": map[string]any{"enabled": false}})
		expect(t, rec, http.StatusOK, "")
		want := &store.Impersonation{UserPrefix: "kubebench:", GroupPrefix: "oidc:"}
		if got := settings(t, ie); !reflect.DeepEqual(got, want) {
			t.Fatalf("settings = %+v, want %+v", got, want)
		}
	})

	t.Run("400: an invalid prefix, nothing stored", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		rec := ie.do(http.MethodPatch, path(ie), "admin",
			map[string]any{"impersonation": map[string]any{"enabled": true, "groupPrefix": "system:"}})
		expect(t, rec, http.StatusBadRequest, plugin.CodeBadRequest)
		sameBody(t, errorBody(t, rec), plugin.ErrorBody{
			Error: `groupPrefix "system:" is not a valid prefix: system: is reserved for the cluster's own users and groups`,
			Code:  plugin.CodeBadRequest, Reason: "impersonation.invalid_prefix",
			Params: map[string]any{"field": "groupPrefix", "value": "system:", "detail": "system: is reserved for the cluster's own users and groups"},
		})
		if got := settings(t, ie); !reflect.DeepEqual(got, &store.Impersonation{UserPrefix: "kubebench:"}) {
			t.Fatalf("settings = %+v, want those before", got)
		}
	})

	t.Run("400: a group prefix of the role groups, nothing stored", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		rec := ie.do(http.MethodPatch, path(ie), "admin",
			map[string]any{"impersonation": map[string]any{"enabled": true, "groupPrefix": "KubeBench:Role:"}})
		expect(t, rec, http.StatusBadRequest, plugin.CodeBadRequest)
		if got := errorBody(t, rec); got.Reason != "impersonation.invalid_prefix" || got.Params["field"] != "groupPrefix" {
			t.Fatalf("error = %+v, want impersonation.invalid_prefix for groupPrefix", got)
		}
		if got := settings(t, ie); !reflect.DeepEqual(got, &store.Impersonation{UserPrefix: "kubebench:"}) {
			t.Fatalf("settings = %+v, want those before", got)
		}
	})

	t.Run("200: kubebench:role: as a user prefix", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		rec := ie.do(http.MethodPatch, path(ie), "admin",
			map[string]any{"impersonation": map[string]any{"externalUserPrefix": "kubebench:role:"}})
		expect(t, rec, http.StatusOK, "")
	})

	t.Run("400: settings that are not an object", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		rec := ie.do(http.MethodPatch, path(ie), "admin", map[string]any{"impersonation": true})
		expect(t, rec, http.StatusBadRequest, plugin.CodeBadRequest)
		if got := errorBody(t, rec).Reason; got != "impersonation.invalid_settings" {
			t.Fatalf("reason = %q, want impersonation.invalid_settings", got)
		}
	})

	t.Run("403: a non-admin", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		rec := ie.do(http.MethodPatch, path(ie), "alice", map[string]any{"impersonation": map[string]any{"enabled": true}})
		expect(t, rec, http.StatusForbidden, plugin.CodeAdminRequired)
	})
}

// POST /api/clusters
func TestPostClusterImpersonation(t *testing.T) {
	t.Run("200: a cluster added with settings", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		rec := ie.do(http.MethodPost, "/api/clusters", "admin",
			map[string]any{"name": "imp", "content": testKubeconfig, "impersonation": map[string]any{"enabled": true, "sourceExtra": true}})
		expect(t, rec, http.StatusOK, "")
		var got *store.Impersonation
		for _, c := range decode[[]clusterView](t, ie.do(http.MethodGet, "/api/clusters", "admin", nil)) {
			if c.Name == "imp" {
				got = c.Impersonation
			}
		}
		if want := (&store.Impersonation{Enabled: true, UserPrefix: "kubebench:", SourceExtra: true}); !reflect.DeepEqual(got, want) {
			t.Fatalf("settings = %+v, want %+v", got, want)
		}
		if last := ie.audit()[0]; last.Detail != `{"impersonation":"on","origin":"pasted","source":"kubeconfig"}` {
			t.Fatalf("audit detail = %s", last.Detail)
		}
	})

	t.Run("400: an invalid prefix", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		rec := ie.do(http.MethodPost, "/api/clusters", "admin",
			map[string]any{"name": "imp", "content": testKubeconfig, "impersonation": map[string]any{"userPrefix": "a b"}})
		expect(t, rec, http.StatusBadRequest, plugin.CodeBadRequest)
		if got := errorBody(t, rec).Reason; got != "impersonation.invalid_prefix" {
			t.Fatalf("reason = %q, want impersonation.invalid_prefix", got)
		}
	})
}

// listed reports whether cs was asked to list resource.
func listed(cs *fake.Clientset, resource string) bool {
	for _, a := range cs.Actions() {
		if a.GetVerb() == "list" && a.GetResource().Resource == resource {
			return true
		}
	}
	return false
}

// Requests on an impersonating cluster, through the router.
func TestImpersonatedRequests(t *testing.T) {
	t.Run("200: a read is sent as the user, not with the stored credential", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.rules["kubebench:alice"] = []string{"list pods default"}
		ie.enable(t, map[string]any{"enabled": true})
		before := len(ie.cs.Actions())
		expect(t, ie.do(http.MethodGet, "/api/pods?ns=default", "alice", nil), http.StatusOK, "")
		if !listed(ie.view("kubebench:alice"), "pods") {
			t.Fatal("alice's view did not list the pods")
		}
		for _, a := range ie.cs.Actions()[before:] {
			if a.GetResource().Resource == "pods" {
				t.Fatalf("the stored credential listed pods for alice: %v", a)
			}
		}
	})

	t.Run("403: the cluster's RBAC refuses, explained for the user", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.enable(t, map[string]any{"enabled": true})
		rec := ie.do(http.MethodGet, "/api/pods?ns=kube-system", "alice", nil)
		expect(t, rec, http.StatusForbidden, plugin.CodeKubernetes)
		body := errorBody(t, rec)
		if body.Reason != "kubernetes.forbidden_namespace" || body.Params["user"] != "kubebench:alice" {
			t.Fatalf("refusal = %+v, want alice's namespace refusal", body)
		}
	})

	t.Run("403: KubeBench's role refuses first, without asking the cluster", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.enable(t, map[string]any{"enabled": true})
		before := ie.impersonationReviews()
		rec := ie.do(http.MethodPost, "/api/deployments/scale?ns=default&name=web&replicas=1", "bob", nil)
		expect(t, rec, http.StatusForbidden, plugin.CodeForbiddenRole)
		if n := ie.impersonationReviews() - before; n != 0 {
			t.Fatalf("%d impersonation reviews, want none", n)
		}
	})

	t.Run("403: a user name reserved for the cluster", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.enable(t, map[string]any{"enabled": true})
		user := ie.addExternal(t, "system:admin")
		rec := ie.do(http.MethodGet, "/api/pods?ns=default", user, nil)
		expect(t, rec, http.StatusForbidden, plugin.CodeForbidden)
		if got := errorBody(t, rec).Reason; got != "impersonation.reserved_user" {
			t.Fatalf("reason = %q, want impersonation.reserved_user", got)
		}
	})

	t.Run("503: the stored credential may not impersonate the user, never used instead", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.enable(t, map[string]any{"enabled": true})
		before := len(ie.cs.Actions())
		rec := ie.do(http.MethodGet, "/api/pods?ns=default", "bob", nil)
		expect(t, rec, http.StatusServiceUnavailable, plugin.CodeCapabilityUnavailable)
		sameBody(t, errorBody(t, rec), plugin.ErrorBody{
			Error: `impersonation is enabled for cluster test, but its stored credential may not impersonate users "kubebench:bob"; grant it the impersonate verb on users`,
			Code:  plugin.CodeCapabilityUnavailable, Reason: "impersonation.not_permitted",
			Params: map[string]any{"cluster": "test", "name": "kubebench:bob", "resource": "users"},
		})
		for _, a := range ie.cs.Actions()[before:] {
			if a.GetResource().Resource != "selfsubjectaccessreviews" {
				t.Fatalf("a refused impersonation fell back to the stored credential: %v", a)
			}
		}
	})

	t.Run("200: a mutation is audited with the impersonated user and groups", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.rules["kubebench:alice"] = []string{"get deployments default", "patch deployments default"}
		ie.enable(t, map[string]any{"enabled": true, "roleGroup": true})
		expect(t, ie.do(http.MethodPost, "/api/deployments/scale?ns=default&name=web&replicas=3", "alice", nil), http.StatusOK, "")
		page := decode[auditPage](t, ie.do(http.MethodGet, "/api/audit?limit=1", "admin", nil))
		if got := page.Items[0]; got.Action != "POST /api/deployments/scale" || got.ImpersonatedUser != "kubebench:alice" ||
			got.ImpersonatedGroups != "kubebench:role:operator" {
			t.Fatalf("audit = %+v, want alice's scale sent as kubebench:alice", got)
		}
	})

	t.Run("200: a plugin's own audit row records the impersonated user", func(t *testing.T) {
		ie := newImpersonationEnv(t, newFakePlugin("fake"))
		ie.enable(t, map[string]any{"enabled": true})
		expect(t, ie.do(http.MethodPost, "/api/plugins/fake/settings", "admin", nil), http.StatusOK, "")
		page := decode[auditPage](t, ie.do(http.MethodGet, "/api/audit?limit=2&action=fake.settings", "admin", nil))
		if len(page.Items) != 1 || page.Items[0].ImpersonatedUser != "kubebench:admin" {
			t.Fatalf("audit = %+v, want the plugin's row sent as kubebench:admin", page.Items)
		}
	})

	t.Run("503: a refused mutation is audited with the identity tried", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.enable(t, map[string]any{"enabled": true})
		ie.addUser("carol", store.RoleUser, store.ClusterRoleOperator)
		rec := ie.do(http.MethodPost, "/api/deployments/scale?ns=default&name=web&replicas=1", "carol", nil)
		expect(t, rec, http.StatusServiceUnavailable, plugin.CodeCapabilityUnavailable)
		page := decode[auditPage](t, ie.do(http.MethodGet, "/api/audit?limit=1", "admin", nil))
		if got := page.Items[0]; got.User != "carol" || got.Status != http.StatusServiceUnavailable || got.ImpersonatedUser != "kubebench:carol" {
			t.Fatalf("audit = %+v, want carol's refused attempt as kubebench:carol", got)
		}
	})
}

// GET /api/info
func TestInfoImpersonation(t *testing.T) {
	t.Run("200: impersonation off: no identity", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		rec := ie.do(http.MethodGet, "/api/info", "alice", nil)
		expect(t, rec, http.StatusOK, "")
		if info := decode[infoView](t, rec); info.Impersonation != nil || info.ClusterError != "" {
			t.Fatalf("info = %+v / %q, want no identity", info.Impersonation, info.ClusterError)
		}
	})

	t.Run("200: the identity requests are sent as", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.enable(t, map[string]any{"enabled": true, "roleGroup": true})
		rec := ie.do(http.MethodGet, "/api/info", "alice", nil)
		expect(t, rec, http.StatusOK, "")
		info := decode[infoView](t, rec)
		want := &impersonationView{User: "kubebench:alice", Groups: []string{"kubebench:role:operator"}}
		if !reflect.DeepEqual(info.Impersonation, want) || info.ClusterError != "" {
			t.Fatalf("info = %+v / %q, want %+v", info.Impersonation, info.ClusterError, want)
		}
	})

	t.Run("200: the capabilities are the user's own", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.rules["kubebench:alice"] = []string{"create pods *"} // exec anywhere, nothing else
		ie.enable(t, map[string]any{"enabled": true})
		info := decode[infoView](t, ie.do(http.MethodGet, "/api/info", "alice", nil))
		// The view's fake dynamic client lets everyone list CRDs.
		want := kube.Capabilities{CRDs: true, Exec: true, Namespaces: []string{}}
		if !reflect.DeepEqual(info.Capabilities, want) {
			t.Fatalf("capabilities = %#v, want %#v", info.Capabilities, want)
		}
	})

	t.Run("200: an external user's groups of the last sign-in", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.enable(t, map[string]any{"enabled": true, "groupPrefix": "oidc:"})
		ie.permit("carol")
		user := ie.addExternal(t, "carol", "ops", "dev")
		info := decode[infoView](t, ie.do(http.MethodGet, "/api/info", user, nil))
		want := &impersonationView{User: "carol", Groups: []string{"oidc:dev", "oidc:ops"}}
		if !reflect.DeepEqual(info.Impersonation, want) {
			t.Fatalf("impersonation = %+v, want %+v", info.Impersonation, want)
		}
	})

	t.Run("200: a refused identity: the cluster's error and the identity tried", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.enable(t, map[string]any{"enabled": true})
		rec := ie.do(http.MethodGet, "/api/info", "bob", nil)
		expect(t, rec, http.StatusOK, "")
		info := decode[infoView](t, rec)
		want := &impersonationView{User: "kubebench:bob", Groups: []string{}}
		if info.ClusterErrorReason != "impersonation.not_permitted" || !reflect.DeepEqual(info.Impersonation, want) {
			t.Fatalf("info = %q / %+v, want the refusal for %+v", info.ClusterErrorReason, info.Impersonation, want)
		}
	})
}

// POST /api/access/review
func TestAccessReviewRoute(t *testing.T) {
	checks := map[string]any{"checks": []map[string]string{
		{"verb": "delete", "resource": "pods", "namespace": "default"},
		{"verb": "create", "resource": "pods", "subresource": "exec", "namespace": "default"},
	}}

	t.Run("200: impersonation off: nothing enforced, everything allowed", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		rec := ie.do(http.MethodPost, "/api/access/review", "alice", checks)
		expect(t, rec, http.StatusOK, "")
		want := accessReviewResult{Results: []accessAnswer{{Allowed: true}, {Allowed: true}}}
		if got := decode[accessReviewResult](t, rec); !reflect.DeepEqual(got, want) {
			t.Fatalf("review = %+v, want %+v", got, want)
		}
	})

	t.Run("200: impersonation on: the user's own answers", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.rules["kubebench:alice"] = []string{"delete pods default"}
		ie.enable(t, map[string]any{"enabled": true})
		rec := ie.do(http.MethodPost, "/api/access/review", "alice", checks)
		expect(t, rec, http.StatusOK, "")
		want := accessReviewResult{Enforced: true, User: "kubebench:alice", Results: []accessAnswer{{Allowed: true}, {Allowed: false}}}
		if got := decode[accessReviewResult](t, rec); !reflect.DeepEqual(got, want) {
			t.Fatalf("review = %+v, want %+v", got, want)
		}
	})

	t.Run("400: no checks", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		rec := ie.do(http.MethodPost, "/api/access/review", "alice", map[string]any{"checks": []any{}})
		expect(t, rec, http.StatusBadRequest, plugin.CodeBadRequest)
		if got := errorBody(t, rec).Reason; got != "access.too_many_checks" {
			t.Fatalf("reason = %q, want access.too_many_checks", got)
		}
	})

	failingReview := func(t *testing.T) *impersonationEnv {
		ie := newImpersonationEnv(t)
		ie.enable(t, map[string]any{"enabled": true})
		expect(t, ie.do(http.MethodGet, "/api/info", "alice", nil), http.StatusOK, "") // builds alice's view
		ie.view("kubebench:alice").PrependReactor("create", "selfsubjectaccessreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewServiceUnavailable("etcd is down")
		})
		return ie
	}

	t.Run("503: the cluster cannot answer", func(t *testing.T) {
		ie := failingReview(t)
		rec := ie.do(http.MethodPost, "/api/access/review", "alice",
			map[string]any{"checks": []map[string]string{{"verb": "get", "resource": "secrets", "namespace": "default"}}})
		expect(t, rec, http.StatusServiceUnavailable, plugin.CodeKubernetes)
	})
}

// GET /api/metrics/* on an impersonating cluster: the series come from the
// stored credential's sampler, so the user needs metrics.k8s.io access.
func TestImpersonatedMetrics(t *testing.T) {
	for _, tc := range []struct {
		name, target, reason, resource string
	}{
		{"403: cluster series without list on node metrics", "/api/metrics/cluster?metric=cpu", "kubernetes.forbidden_cluster", "nodes.metrics.k8s.io"},
		{"403: node series without get on node metrics", "/api/metrics/node?metric=cpu&node=n1", "kubernetes.forbidden_cluster", "nodes.metrics.k8s.io"},
		{"403: pod series without get on pod metrics in its namespace", "/api/metrics/pod?metric=cpu&ns=default&pod=web-1",
			"kubernetes.forbidden_namespace", "pods.metrics.k8s.io"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ie := newImpersonationEnv(t)
			ie.enable(t, map[string]any{"enabled": true})
			rec := ie.do(http.MethodGet, tc.target, "alice", nil)
			expect(t, rec, http.StatusForbidden, plugin.CodeKubernetes)
			if body := errorBody(t, rec); body.Reason != tc.reason || body.Params["resource"] != tc.resource {
				t.Fatalf("refusal = %+v, want %s on %s", body, tc.reason, tc.resource)
			}
		})
	}

	t.Run("503: with list on node metrics, the cluster series' own answer", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.rules["kubebench:alice"] = []string{"list nodes *"}
		ie.enable(t, map[string]any{"enabled": true})
		expect(t, ie.do(http.MethodGet, "/api/metrics/cluster?metric=cpu", "alice", nil), http.StatusServiceUnavailable, plugin.CodeCapabilityUnavailable)
	})
}

// waitLive waits for the stream's pods topic to be watched live.
func waitLive(t *testing.T, events <-chan sseEvent) {
	t.Helper()
	for {
		var st watch.TopicStatus
		if err := json.Unmarshal([]byte(nextEvent(t, events, "status")), &st); err != nil {
			t.Fatal(err)
		}
		if st.Mode == watch.ModeLive {
			return
		}
	}
}

// GET /api/watch on an impersonating cluster.
func TestImpersonatedWatch(t *testing.T) {
	// watching makes the cluster's hub serve pods from a metadata fake, and
	// returns a server running the API.
	watching := func(t *testing.T, ie *impersonationEnv) (*metafake.FakeMetadataClient, *httptest.Server) {
		t.Helper()
		ie.srv.streams.watchTimings = watchTimings{heartbeat: 20 * time.Millisecond, debounce: 5 * time.Millisecond}
		scheme := metafake.NewTestScheme()
		_ = metav1.AddMetaToScheme(scheme)
		meta := metafake.NewSimpleMetadataClient(scheme)
		cluster, err := ie.store.GetCluster(ie.cluster)
		if err != nil {
			t.Fatal(err)
		}
		rt, err := ie.srv.manager.Runtime(cluster)
		if err != nil {
			t.Fatal(err)
		}
		rt.SetWatchForTest(watch.NewHub(meta, nil, func(_ context.Context, topic string) (schema.GroupVersionResource, error) {
			return watchPodsGVR, nil
		}, watch.Options{Logf: func(string, ...any) {}}))
		srv := httptest.NewServer(ie.handler)
		t.Cleanup(srv.Close)
		t.Cleanup(rt.Close)
		return meta, srv
	}
	podsServed := []*metav1.APIResourceList{{GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: "pods", Kind: "Pod", Namespaced: true}}}}

	t.Run("200: only changes in namespaces the user may list", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.cs.Discovery().(*fakediscovery.FakeDiscovery).Resources = podsServed
		ie.rules["kubebench:alice"] = []string{"list pods team-a"}
		ie.enable(t, map[string]any{"enabled": true})
		meta, srv := watching(t, ie)
		events := openWatch(t, ie.testEnv, srv, "alice", "pods")
		waitLive(t, events)
		createPod(t, meta, "team-b", "hidden")
		time.Sleep(30 * time.Millisecond) // past the debounce: team-b's change would be sent alone, first
		createPod(t, meta, "team-a", "shown")
		if got := nextEvent(t, events, "change"); got != `{"topic":"pods","namespace":"team-a"}` {
			t.Fatalf("change = %s, want only team-a's", got)
		}
	})

	t.Run("409: a stream ends once the settings change", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		_, srv := watching(t, ie)
		events := openWatch(t, ie.testEnv, srv, "alice", "pods")
		nextEvent(t, events, "status")
		on := store.Impersonation{Enabled: true, UserPrefix: "kubebench:"}
		if err := ie.store.UpdateCluster(ie.cluster, store.ClusterUpdate{Impersonation: &on}); err != nil {
			t.Fatal(err)
		}
		if got := nextEvent(t, events, "end"); !strings.Contains(got, `"reason":"impersonation.changed"`) {
			t.Fatalf("end = %s, want impersonation.changed", got)
		}
	})

	t.Run("409: a stream ends once the user's role changes", func(t *testing.T) {
		ie := newImpersonationEnv(t)
		ie.enable(t, map[string]any{"enabled": true, "roleGroup": true})
		_, srv := watching(t, ie)
		events := openWatch(t, ie.testEnv, srv, "alice", "pods")
		nextEvent(t, events, "status")
		if err := ie.store.SetAssignments(ie.users["alice"], []store.Assignment{{ClusterID: ie.cluster, Role: store.ClusterRoleViewer}}); err != nil {
			t.Fatal(err)
		}
		if got := nextEvent(t, events, "end"); !strings.Contains(got, `"reason":"impersonation.changed"`) {
			t.Fatalf("end = %s, want impersonation.changed", got)
		}
	})
}

// Commit another edit after the handler reads the cluster but before it
// finishes reading the patch.
type concurrentPatchBody struct {
	*strings.Reader
	edit func()
}

func (b *concurrentPatchBody) Read(p []byte) (int, error) {
	if b.edit != nil {
		b.edit()
		b.edit = nil
	}
	return b.Reader.Read(p)
}

func TestPatchClusterConflictingImpersonationEdit(t *testing.T) {
	e := newTestEnv(t, nil)
	path := fmt.Sprintf("/api/clusters/%d", e.cluster)
	body := &concurrentPatchBody{Reader: strings.NewReader(`{"impersonation":{"roleGroup":true}}`), edit: func() {
		expect(t, e.do(http.MethodPatch, path, "admin", map[string]any{"impersonation": map[string]any{"enabled": true}}), http.StatusOK, "")
	}}
	req := httptest.NewRequest(http.MethodPatch, path, body)
	req.Header.Set("Content-Type", "application/json")
	req.SetPathValue("id", fmt.Sprint(e.cluster))
	rec := httptest.NewRecorder()
	e.srv.handleUpdateCluster(rec, req, &call{})
	expect(t, rec, http.StatusConflict, plugin.CodeConflict)
	cluster, err := e.store.GetCluster(e.cluster)
	if err != nil {
		t.Fatal(err)
	}
	if !cluster.Impersonation.Enabled || cluster.Impersonation.RoleGroup {
		t.Fatal("conflicting patch overwrote the committed settings")
	}
}
