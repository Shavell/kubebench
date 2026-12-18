package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

// fakeAPIServer answers like the Kubernetes API and records what reached it.
type fakeAPIServer struct {
	*httptest.Server
	mu   sync.Mutex
	hits []string
}

func newFakeAPIServer(t *testing.T) *fakeAPIServer {
	f := &fakeAPIServer{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.hits = append(f.hits, r.URL.RequestURI())
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/namespaces", "/version", "/apis", "/api/v1/namespaces/secrets/pods", "/api/v1/namespaces/default/status":
			_, _ = w.Write([]byte(`{"kind":"List","items":[]}`))
		case "/api/v1/namespaces/default/pods/gone":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"kind":"Status","message":"pods \"gone\" not found","code":404}`))
		case "/api/v1/nodes":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"kind":"Status","message":"Unauthorized","code":401}`))
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeAPIServer) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.hits...)
}

func TestPassthrough(t *testing.T) {
	e := newTestEnv(t, nil)
	upstream := newFakeAPIServer(t)
	e.apiServer = upstream.URL

	for _, tc := range []struct {
		target string
		status int
		code   string
	}{
		{"/api/k8s/api/v1/namespaces?limit=5", http.StatusOK, ""},
		{"/api/k8s/version", http.StatusOK, ""},
		{"/api/k8s/apis", http.StatusOK, ""},
		{"/api/k8s/api/v1/namespaces/secrets/pods", http.StatusOK, ""}, // a namespace named "secrets"
		{"/api/k8s/api/v1/namespaces/default/status", http.StatusOK, ""},
		{"/api/k8s/api/v1/namespaces/default/pods/gone", http.StatusNotFound, plugin.CodeKubernetes},
		// The cluster rejecting KubeBench's credential is not a KubeBench 401.
		{"/api/k8s/api/v1/nodes", http.StatusBadGateway, plugin.CodeKubernetes},

		{"/api/k8s/api/v1/secrets", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/api/v1/namespaces/default/secrets", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/api/v1/namespaces/default/secrets/db", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/api/v1/namespaces/default/Secrets", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/api/v1/namespaces/default/sec%72ets", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/api/v1/namespaces/default%2Fsecrets", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/api/v1/namespaces/default/pods/web-1/exec?command=sh", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/api/v1/namespaces/default/services/web:80/proxy/admin", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/api/v1/nodes/n1/proxy/metrics", http.StatusForbidden, plugin.CodeForbidden},
		// KubeVirt's streams and guest data, and the picture of the guest's screen.
		{"/api/k8s/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/fedora/console", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/fedora/vnc", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/fedora/vnc/screenshot", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/fedora/VNC/screenshot?moveCursor=true", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/fedora/usbredir", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/fedora/vsock?port=1", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/fedora/userlist", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/fedora/filesystemlist", http.StatusForbidden, plugin.CodeForbidden},
		// The VM's expanded spec, cloud-init data included, and the rest of
		// KubeVirt's aggregated API.
		{"/api/k8s/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachines/fedora/expand-spec", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachines/fedora/Expand-Spec", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/subresources.kubevirt.io/v1alpha3/namespaces/vms/virtualmachines/fedora/expand-spec", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachines/fedora/sev/fetchcertchain", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/fedora", http.StatusForbidden, plugin.CodeForbidden},
		// Kinds that can hold credentials: the bytes would pass unredacted.
		{"/api/k8s/apis/kubevirt.io/v1/virtualmachines", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/kubevirt.io/v1/namespaces/vms/virtualmachines/fedora", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/kubevirt.io/v1/namespaces/vms/virtualmachines/fedora/status", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/kubevirt.io/v1/namespaces/vms/VirtualMachineInstances", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/KubeVirt.io/v1/virtualmachineinstancereplicasets", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/pool.kubevirt.io/v1alpha1/virtualmachinepools", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/snapshot.kubevirt.io/v1beta1/virtualmachinesnapshotcontents", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/apps/v1/namespaces/vms/controllerrevisions", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/route.openshift.io/v1/routes", http.StatusForbidden, plugin.CodeForbidden},
		{"/api/k8s/apis/build.openshift.io/v1/namespaces/ci/buildconfigs/api", http.StatusForbidden, plugin.CodeForbidden},

		{"/api/k8s/api/v1/pods?watch=true", http.StatusBadRequest, plugin.CodeBadRequest},
		{"/api/k8s/api/v1/pods?watch=1", http.StatusBadRequest, plugin.CodeBadRequest},
		{"/api/k8s/api/v1/pods?watch=f", http.StatusBadRequest, plugin.CodeBadRequest}, // the API server reads "f" as true
		{"/api/k8s/api/v1/pods?watch", http.StatusBadRequest, plugin.CodeBadRequest},
		{"/api/k8s/api/v1/watch/namespaces/default/pods", http.StatusBadRequest, plugin.CodeBadRequest},
		{"/api/k8s/api/v1/namespaces/default/pods/web-1/log?follow=true", http.StatusBadRequest, plugin.CodeBadRequest},
		{"/api/k8s/healthz", http.StatusBadRequest, plugin.CodeBadRequest},
		{"/api/k8s/metrics", http.StatusBadRequest, plugin.CodeBadRequest},
	} {
		t.Run(tc.target, func(t *testing.T) {
			expect(t, e.do(http.MethodGet, tc.target, "bob", nil), tc.status, tc.code)
		})
	}

	got := upstream.requests()
	want := []string{
		"/api/v1/namespaces?limit=5", "/version", "/apis", "/api/v1/namespaces/secrets/pods",
		"/api/v1/namespaces/default/status", "/api/v1/namespaces/default/pods/gone", "/api/v1/nodes",
	}
	if len(got) != len(want) {
		t.Fatalf("upstream saw %v, want only %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("upstream request %d = %q, want %q", i, got[i], want[i])
		}
	}

	expect(t, e.do(http.MethodPost, "/api/k8s/api/v1/namespaces", "admin", nil), http.StatusMethodNotAllowed, plugin.CodeBadRequest)
	ok := e.do(http.MethodGet, "/api/k8s/api/v1/namespaces", "bob", nil)
	if ok.Header().Get("Content-Type") != "application/json" || ok.Body.String() != `{"kind":"List","items":[]}` {
		t.Fatalf("raw body = %q (%s)", ok.Body.String(), ok.Header().Get("Content-Type"))
	}
}

// Whatever an aggregated API or a proxy in front of the cluster answers,
// the passthrough serves data, never a page of KubeBench's origin, and it
// never follows a redirect with the stored credential.
func TestPassthroughServesOnlyData(t *testing.T) {
	var sinkHits atomic.Int32
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		sinkHits.Add(1)
		_, _ = w.Write([]byte(`{"internal":"metadata"}`))
	}))
	t.Cleanup(sink.Close)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/evil.example.com/v1/page":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<script>alert(document.cookie)</script>`))
		case "/apis/evil.example.com/v1/image":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`))
		case "/apis/evil.example.com/v1/redirect":
			http.Redirect(w, r, sink.URL+"/latest/meta-data/iam", http.StatusFound)
		case "/api/v1/namespaces/default/pods/web-1/log":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("line 1\n"))
		case "/apis/metrics.k8s.io/v1beta1/nodes":
			w.Header().Set("Content-Type", "application/json;charset=utf-8")
			_, _ = w.Write([]byte(`{"kind":"NodeMetricsList","items":[]}`))
		}
	}))
	t.Cleanup(upstream.Close)
	e := newTestEnv(t, nil)
	e.apiServer = upstream.URL

	for path, want := range map[string]string{
		"/api/k8s/apis/evil.example.com/v1/page":            "application/octet-stream",
		"/api/k8s/apis/evil.example.com/v1/image":           "application/octet-stream",
		"/api/k8s/api/v1/namespaces/default/pods/web-1/log": "text/plain; charset=utf-8",
		"/api/k8s/apis/metrics.k8s.io/v1beta1/nodes":        "application/json",
	} {
		rec := e.do(http.MethodGet, path, "bob", nil)
		expect(t, rec, http.StatusOK, "")
		h := rec.Header()
		if h.Get("Content-Type") != want || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Content-Security-Policy") != "sandbox; default-src 'none'" {
			t.Errorf("%s: headers %v, want Content-Type %q, nosniff and a sandbox CSP", path, h, want)
		}
	}

	rec := e.do(http.MethodGet, "/api/k8s/apis/evil.example.com/v1/redirect", "bob", nil)
	expect(t, rec, http.StatusBadGateway, plugin.CodeKubernetes)
	if rec.Header().Get("Location") != "" || sinkHits.Load() != 0 {
		t.Fatalf("the redirect was followed or passed on (sink hits %d, Location %q)", sinkHits.Load(), rec.Header().Get("Location"))
	}
}

// The passthrough cannot redact the bytes it returns, so kinds that can
// hold credentials are refused with their own reason, and the KubeVirt
// subresources that stream or show the guest with the subresource reason;
// KubeVirt's other kinds and data subresources stay readable.
func TestCheckPassthroughKubeVirt(t *testing.T) {
	for path, want := range map[string]reason.Code{
		"apis/kubevirt.io/v1/namespaces/vms/virtualmachines":                                           reasonPassthroughCreds,
		"apis/kubevirt.io/v1/virtualmachineinstances":                                                  reasonPassthroughCreds,
		"apis/apps/v1/controllerrevisions":                                                             reasonPassthroughCreds,
		"apis/route.openshift.io/v1/namespaces/shop/routes/web":                                        reasonPassthroughCreds,
		"api/v1/namespaces/vms/secrets":                                                                reasonPassthroughSecrets,
		"apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/a/vnc/screenshot":     reasonPassthroughSubres,
		"apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/a/console":            reasonPassthroughSubres,
		"apis/kubevirt.io/v1/namespaces/vms/virtualmachineinstancemigrations":                          {},
		"apis/cdi.kubevirt.io/v1beta1/namespaces/vms/datavolumes":                                      {},
		"apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/a/guestosinfo":        {},
		"apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachines/a/expand-spec":                reasonPassthroughSubres,
		"apis/Subresources.KubeVirt.io/v1/namespaces/vms/virtualmachines/a/expand-spec":                reasonPassthroughSubres,
		"apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachines/a/sev/fetchcertchain":         reasonPassthroughSubres,
		"apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachineinstances/a/sev/fetchcertchain": reasonPassthroughSubres,
		"apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachines/a/start":                      reasonPassthroughSubres,
		"apis/subresources.kubevirt.io/v1/namespaces/vms/expand-vm-spec":                               reasonPassthroughSubres,
		"apis/subresources.kubevirt.io/v1/namespaces/vms/virtualmachines/a":                            reasonPassthroughSubres,
		"apis/example.com/v1/namespaces/vms/widgets/a/expand-spec":                                     reasonPassthroughSubres,
		"apis/subresources.kubevirt.io/v1/version":                                                     {},
		"apis/subresources.kubevirt.io/v1/guestfs":                                                     {},
		"apis/subresources.kubevirt.io/v1":                                                             {},
		"apis/subresources.kubevirt.io":                                                                {},
		"apis/kubevirt.io/v1":                                                                          {},
		"apis/apps/v1/namespaces/vms/deployments":                                                      {},
		"api/v1/namespaces/vms/pods":                                                                   {},
	} {
		err := checkPassthrough(path, url.Values{})
		var got reason.Code
		if err != nil {
			var ae *apiError
			if !errors.As(err, &ae) {
				t.Fatalf("%s: %v", path, err)
			}
			got = ae.reason
		}
		if got != want {
			t.Errorf("checkPassthrough(%s) = %q, want %q", path, got.String(), want.String())
		}
	}
	err := checkPassthrough("apis/kubevirt.io/v1/namespaces/vms/virtualmachines", url.Values{})
	if ae, _ := err.(*apiError); ae == nil || ae.status != http.StatusForbidden || ae.params["resource"] != "virtualmachines" {
		t.Fatalf("refusal = %#v", err)
	}
}

func TestCredentialRefusalPointsToYAML(t *testing.T) {
	err := checkPassthrough("apis/apps/v1/controllerrevisions", url.Values{})
	if err == nil || !strings.Contains(err.Error(), "/api/yaml") {
		t.Fatalf("missing YAML guidance: %v", err)
	}
}
