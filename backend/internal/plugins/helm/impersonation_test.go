package helm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	authv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/kube"
	"kubebench/internal/store"
)

// apiRequest is what fakeAPIServer saw of one request.
type apiRequest struct {
	method, path string
	user         string
	groups       []string
}

// fakeAPIServer is a Kubernetes API server, enough for Helm's list,
// history and server-side dry-run install: discovery, one release Secret
// (sh.helm.release.v1.web.v1 in shop) and 404 for everything else. It
// records who every request was sent as.
type fakeAPIServer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []apiRequest
}

func newFakeAPIServer(t *testing.T, secret *corev1.Secret) *fakeAPIServer {
	t.Helper()
	f := &fakeAPIServer{}
	secret.TypeMeta = metav1.TypeMeta{APIVersion: "v1", Kind: "Secret"}
	write := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, apiRequest{
			method: r.Method, path: r.URL.Path,
			user: r.Header.Get("Impersonate-User"), groups: r.Header.Values("Impersonate-Group"),
		})
		f.mu.Unlock()
		switch r.URL.Path {
		case "/version":
			write(w, map[string]string{"major": "1", "minor": "35", "gitVersion": "v1.35.0"})
		case "/api":
			write(w, metav1.APIVersions{TypeMeta: metav1.TypeMeta{Kind: "APIVersions"}, Versions: []string{"v1"}})
		case "/apis":
			write(w, metav1.APIGroupList{TypeMeta: metav1.TypeMeta{Kind: "APIGroupList", APIVersion: "v1"}})
		case "/api/v1":
			write(w, metav1.APIResourceList{
				TypeMeta: metav1.TypeMeta{Kind: "APIResourceList", APIVersion: "v1"}, GroupVersion: "v1",
				APIResources: []metav1.APIResource{
					{Name: "configmaps", Namespaced: true, Kind: "ConfigMap", Verbs: []string{"get", "list", "create"}},
					{Name: "secrets", Namespaced: true, Kind: "Secret", Verbs: []string{"get", "list", "create"}},
					{Name: "namespaces", Kind: "Namespace", Verbs: []string{"get", "list", "create"}},
				},
			})
		// OpenAPI v3, only to say that the server validates fields itself,
		// so that Helm's validation of the manifest needs no schemas.
		case "/openapi/v3":
			write(w, map[string]any{"paths": map[string]any{"api/v1": map[string]string{"serverRelativeURL": "/openapi/v3/api/v1?hash=1"}}})
		case "/openapi/v3/api/v1":
			write(w, map[string]any{
				"openapi": "3.0.0", "info": map[string]string{"title": "Kubernetes", "version": "v1"},
				"paths": map[string]any{"/api/v1/namespaces/{namespace}/configmaps/{name}": map[string]any{"patch": map[string]any{
					"x-kubernetes-group-version-kind": map[string]string{"group": "", "version": "v1", "kind": "ConfigMap"},
					"parameters":                      []map[string]any{{"name": "fieldValidation", "in": "query", "schema": map[string]string{"type": "string"}}},
					"responses":                       map[string]any{},
				}}},
			})
		case "/api/v1/secrets", "/api/v1/namespaces/shop/secrets":
			// The release list asks for metadata only.
			if strings.Contains(r.Header.Get("Accept"), "as=PartialObjectMetadataList") {
				write(w, metav1.PartialObjectMetadataList{
					TypeMeta: metav1.TypeMeta{APIVersion: "meta.k8s.io/v1", Kind: "PartialObjectMetadataList"},
					Items: []metav1.PartialObjectMetadata{{
						TypeMeta: metav1.TypeMeta{APIVersion: "meta.k8s.io/v1", Kind: "PartialObjectMetadata"}, ObjectMeta: secret.ObjectMeta,
					}},
				})
				return
			}
			write(w, corev1.SecretList{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "SecretList"}, Items: []corev1.Secret{*secret}})
		case "/api/v1/namespaces/shop/secrets/" + secret.Name:
			write(w, secret)
		default:
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			write(w, metav1.Status{TypeMeta: metav1.TypeMeta{Kind: "Status", APIVersion: "v1"}, Status: metav1.StatusFailure,
				Reason: metav1.StatusReasonNotFound, Code: http.StatusNotFound, Message: r.URL.Path + " not found"})
		}
	}))
	t.Cleanup(f.Close)
	return f
}

// take returns and forgets the requests seen so far.
func (f *fakeAPIServer) take() []apiRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.requests
	f.requests = nil
	return out
}

// releaseSecret is release web, revision 1 in shop, stored as Helm does.
func releaseSecret(t *testing.T) *corev1.Secret {
	t.Helper()
	cs := fake.NewClientset()
	secrets := driver.NewSecrets(cs.CoreV1().Secrets("shop"))
	rel := &release.Release{
		Name: "web", Namespace: "shop", Version: 1, Chart: testChart("demo", "0.1.0"),
		Info: &release.Info{Status: release.StatusDeployed},
	}
	if err := secrets.Create("sh.helm.release.v1.web.v1", rel); err != nil {
		t.Fatal(err)
	}
	s, err := cs.CoreV1().Secrets("shop").Get(context.Background(), "sh.helm.release.v1.web.v1", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// impersonatingView is alice's view (§7.20) of a cluster at server whose
// impersonation is on: the stored credential may impersonate anyone.
func impersonatingView(t *testing.T, server string) *kube.Runtime {
	t.Helper()
	base := fake.NewClientset()
	base.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview)
		review.Status.Allowed = true
		return true, review, nil
	})
	settings := store.Impersonation{Enabled: true, UserPrefix: "kubebench:", RoleGroup: true}
	rt := kube.NewRuntimeForTest(store.Cluster{ID: 1, Name: "test", Impersonation: settings}, base, nil)
	rt.Config = &rest.Config{Host: server}
	rt.SetViewClientsForTest(func(*rest.Config) (kubernetes.Interface, dynamic.Interface) {
		return fake.NewClientset(), dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
			{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}: "CustomResourceDefinitionList",
		})
	})
	view, id, err := rt.ForUser(context.Background(), kube.Subject{Username: "alice", Source: store.UserSourceLocal, Role: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	if view == rt || id == nil {
		t.Fatal("ForUser did not return an impersonating view")
	}
	return view
}

// On a cluster with impersonation, every request Helm sends for a user
// (discovery, the REST mapping, release Secret reads, a server-side dry
// run) carries that user's Impersonate-User and Impersonate-Group headers:
// Helm's clients are built from the view the router hands the plugin,
// never from the stored credential.
func TestHelmRequestsImpersonateTheUser(t *testing.T) {
	api := newFakeAPIServer(t, releaseSecret(t))
	h := newHarness(t)
	// The action configuration New builds, not the harness's in-memory one.
	real := New()
	real.env = h.p.env
	h.p.actions = real.actions
	upload := h.upload(testChart("demo", "0.1.0"))
	h.rt = impersonatingView(t, api.URL)
	api.take() // nothing so far, but start clean

	check := func(what string, wantPaths ...string) {
		t.Helper()
		reqs := api.take()
		if len(reqs) == 0 {
			t.Fatalf("%s: no request reached the API server", what)
		}
		var paths []string
		for _, r := range reqs {
			paths = append(paths, r.path)
			if r.user != "kubebench:alice" || !slices.Equal(r.groups, []string{"kubebench:role:operator"}) {
				t.Errorf("%s: %s %s sent as user %q groups %q, want kubebench:alice in kubebench:role:operator",
					what, r.method, r.path, r.user, r.groups)
			}
		}
		for _, want := range wantPaths {
			if !slices.Contains(paths, want) {
				t.Errorf("%s: no request to %s among %v", what, want, paths)
			}
		}
	}

	if got := ok[[]Release](t, h.do(http.MethodGet, "/releases", nil)); len(got) != 1 || got[0].Name != "web" {
		t.Fatalf("releases = %+v", got)
	}
	check("list", "/api/v1/secrets", "/api/v1/namespaces/shop/secrets/sh.helm.release.v1.web.v1")

	if got := ok[ReleaseDetail](t, h.do(http.MethodGet, "/releases/shop/web", nil)); got.Name != "web" {
		t.Fatalf("release = %+v", got)
	}
	check("status", "/api/v1/namespaces/shop/secrets")

	dry := ok[InstallResult](t, h.do(http.MethodPost, "/install?dryRun=true", InstallRequest{
		Name: "api", Namespace: "shop", Chart: ChartRef{UploadID: upload},
	}))
	if !strings.Contains(dry.Manifest, "kind: ConfigMap") {
		t.Fatalf("dry-run manifest = %q", dry.Manifest)
	}
	check("install dry run", "/version", "/api", "/api/v1", "/openapi/v3/api/v1", "/api/v1/namespaces/shop/configmaps/api")
}
