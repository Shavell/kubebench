package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"kubebench/internal/kube"
	"kubebench/internal/plugins/notes"
	"kubebench/internal/store"
)

func TestExpectedCluster(t *testing.T) {
	p := newFakePlugin("sample")
	e := newTestEnv(t, nil, p, &notes.Plugin{})
	other, err := e.store.AddCluster(store.Cluster{Name: "other", Source: store.SourceKubeconfig, Kubeconfig: testKubeconfig})
	if err != nil {
		t.Fatal(err)
	}
	web, err := e.cs.AppsV1().Deployments("default").Get(t.Context(), "web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.cs.ClearActions()
	second := fake.NewClientset(web)
	clients := map[int64]*fake.Clientset{e.cluster: e.cs, other: second}
	built := false
	e.srv.manager = kube.NewManagerWith(e.store.GetCluster, func(c store.Cluster) (*kube.Runtime, error) {
		built = true
		return kube.NewRuntimeForTest(c, clients[c.ID], e.dyn), nil
	})
	if err := e.store.SetActiveCluster(e.users["admin"], other); err != nil {
		t.Fatal(err)
	}
	pin := fmt.Sprint(e.cluster)
	const scale = "/api/deployments/scale?ns=default&name=web&replicas=5"
	for _, tc := range []struct {
		method, path, header string
		status               int
	}{
		{"POST", scale, pin, 409},
		{"POST", scale, "", 428},
		{"POST", scale + "&cluster=" + pin, "", 428},
		{"POST", scale, "-1", 400},
		{"GET", "/api/pods", "abc", 400},
		{"GET", "/api/pods", "none", 409},
		{"GET", "/api/plugins/sample/items", "none", 409},
		{"GET", "/api/watch?cluster=none", "", 409},
		{"GET", "/api/logs/stream?cluster=none", "", 409},
		{"GET", "/api/pods", pin, 409},
		{"GET", "/api/plugins", pin, 409},
		{"GET", "/api/plugins/sample/items", pin, 409},
		{"DELETE", "/api/plugins/notes/notes/personal/1", "", 428},
		{"POST", "/api/exec", "", 428},
		{"GET", "/api/watch?cluster=1&cluster=2", "", 400},
		{"GET", "/api/watch?cluster=", "", 400},
		{"POST", "/api/plugins/sample/items/a", pin, 409},
		{"POST", "/api/plugins/sample/items/a", "", 428},
		{"POST", "/api/plugins/sample/settings", "", 428},
		{"POST", "/api/proxy/services/default/web/80", "", 428},
		{"GET", "/api/watch?cluster=" + pin, "", 409},
		{"GET", "/api/logs/stream?cluster=" + pin, "", 409},
		{"GET", "/api/exec/ws?cluster=" + pin, "", 409},
		{"GET", "/api/exec/ws", "", 428},
	} {
		t.Run(tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: e.tokens["admin"]})
			if tc.header != "" {
				req.Header.Set("X-KubeBench-Cluster", tc.header)
			}
			previous := len(e.audit())
			rec := e.serve(req)
			expect(t, rec, tc.status, "")
			if tc.status == 409 && errorBody(t, rec).Reason != "cluster.changed" {
				t.Fatal(rec.Body.String())
			}
			if tc.status == 428 && errorBody(t, rec).Reason != "cluster.expected_required" {
				t.Fatal(rec.Body.String())
			}
			if tc.method == "POST" || req.URL.Path == "/api/exec/ws" {
				rows := e.audit()
				if len(rows) != previous+1 || rows[0].Status != tc.status || rows[0].Cluster != "other" {
					t.Fatal("missing refusal audit")
				}
			}
		})
	}
	if built || len(e.cs.Actions())+len(second.Actions()) != 0 || p.detects.Load() != 0 {
		t.Fatal("refusal reached a cluster or plugin")
	}

	// Legacy reads still work. Explicit activation ignores the stale pin.
	req := httptest.NewRequest(http.MethodGet, "/api/pods", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: e.tokens["admin"]})
	expect(t, e.serve(req), 200, "")
	req = httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/clusters/activate?id=%d", e.cluster), nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: e.tokens["admin"]})
	req.Header.Set("X-KubeBench-Cluster", pin)
	expect(t, e.serve(req), 200, "")
	expect(t, e.do("POST", scale, "admin", nil), 200, "")
	if e.replicas() != 5 {
		t.Fatal("switch back did not target the original cluster")
	}
}
