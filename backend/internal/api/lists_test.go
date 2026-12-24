package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/plugin"
	"kubebench/internal/watch"
)

// The list routes take limit: the body stays a JSON array of at most
// limit objects, and a cut list says how many were left out.
func TestListLimit(t *testing.T) {
	e := newTestEnv(t, nil)
	for _, route := range []string{"/api/pods?", "/api/nodes?", "/api/namespaces?", "/api/deployments?", "/api/services?"} {
		rec := e.do(http.MethodGet, route, "bob", nil)
		expect(t, rec, http.StatusOK, "")
		total := len(decode[[]map[string]any](t, rec))
		if total == 0 && route == "/api/pods?" {
			t.Fatal("the test cluster has no pods")
		}
		if h := rec.Header().Get(headerListRemaining); h != "" {
			t.Fatalf("%s without limit: %s %q", route, headerListRemaining, h)
		}
		rec = e.do(http.MethodGet, route+"limit=1", "bob", nil)
		expect(t, rec, http.StatusOK, "")
		if got := len(decode[[]map[string]any](t, rec)); got != min(total, 1) {
			t.Fatalf("%slimit=1: %d objects", route, got)
		}
		want := ""
		if total > 1 {
			want = strconv.Itoa(total - 1)
		}
		if h := rec.Header().Get(headerListRemaining); h != want {
			t.Fatalf("%slimit=1: %s %q, want %q", route, headerListRemaining, h, want)
		}
		for _, bad := range []string{"0", "-1", "x"} {
			expect(t, e.do(http.MethodGet, route+"limit="+bad, "bob", nil), http.StatusBadRequest, plugin.CodeBadRequest)
		}
	}
}

// GET /api/count answers from the live informer's cache.
func TestCountFromLiveInformer(t *testing.T) {
	e, meta, srv := watchEnv(t)
	createPod(t, meta, "shop", "a")
	createPod(t, meta, "shop", "b")
	createPod(t, meta, "blog", "c")
	events := openWatch(t, e, srv, "bob", "pods")
	for {
		var st watch.TopicStatus
		if err := json.Unmarshal([]byte(nextEvent(t, events, "status")), &st); err != nil {
			t.Fatal(err)
		}
		if st.Mode == watch.ModeLive {
			break
		}
	}
	for query, want := range map[string]int{"topic=pods": 3, "topic=pods&ns=shop": 2, "topic=pods&ns=none": 0} {
		rec := e.do(http.MethodGet, "/api/count?"+query, "bob", nil)
		expect(t, rec, http.StatusOK, "")
		if got := decode[map[string]int](t, rec)["count"]; got != want {
			t.Errorf("%s: count %d, want %d", query, got, want)
		}
	}
	expect(t, e.do(http.MethodGet, "/api/count", "bob", nil), http.StatusBadRequest, plugin.CodeBadRequest)
	expect(t, e.do(http.MethodGet, "/api/count?topic=Pods!", "bob", nil), http.StatusBadRequest, plugin.CodeBadRequest)
	expect(t, e.do(http.MethodGet, "/api/count?topic=pods", "", nil), http.StatusUnauthorized, plugin.CodeUnauthenticated)
}

// GET /api/events/recent answers the newest events of a type, at most
// limit, and says how many more match.
func TestRecentEventsRoute(t *testing.T) {
	e := newTestEnv(t, nil)
	now := time.Now()
	for i, ago := range []time.Duration{time.Hour, time.Minute, 30 * time.Minute} {
		ev := &corev1.Event{ObjectMeta: metav1.ObjectMeta{Name: "e" + strconv.Itoa(i), Namespace: "default"},
			Type: corev1.EventTypeWarning, Reason: "R" + strconv.Itoa(i), LastTimestamp: metav1.NewTime(now.Add(-ago))}
		if _, err := e.cs.CoreV1().Events("default").Create(t.Context(), ev, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	rec := e.do(http.MethodGet, "/api/events/recent?type=Warning&limit=2", "bob", nil)
	expect(t, rec, http.StatusOK, "")
	var got []string
	for _, o := range decode[[]map[string]any](t, rec) {
		got = append(got, o["reason"].(string))
	}
	if !slices.Equal(got, []string{"R1", "R2"}) {
		t.Fatalf("events = %v", got)
	}
	if h := rec.Header().Get(headerListRemaining); h != "1" {
		t.Fatalf("%s %q, want 1", headerListRemaining, h)
	}
	list := e.cs.Actions()[len(e.cs.Actions())-1].(k8stesting.ListActionImpl)
	if f := list.GetListRestrictions().Fields.String(); f != "type=Warning" {
		t.Fatalf("field selector %q", f)
	}
	rec = e.do(http.MethodGet, "/api/events/recent?ns=default&limit=5", "bob", nil)
	expect(t, rec, http.StatusOK, "")
	if n := len(decode[[]map[string]any](t, rec)); n != 3 || rec.Header().Get(headerListRemaining) != "" {
		t.Fatalf("%d events, %s %q", n, headerListRemaining, rec.Header().Get(headerListRemaining))
	}
	for _, bad := range []string{"", "limit=0", "limit=x", "limit=10001", "limit=5&type=Bogus"} {
		expect(t, e.do(http.MethodGet, "/api/events/recent?"+bad, "bob", nil), http.StatusBadRequest, plugin.CodeBadRequest)
	}
	expect(t, e.do(http.MethodGet, "/api/events/recent?limit=5", "", nil), http.StatusUnauthorized, plugin.CodeUnauthenticated)
}

// The Events list takes type (Normal or Warning); other kinds have none.
func TestResourceListEventTypeParam(t *testing.T) {
	e := newTestEnv(t, nil)
	expect(t, e.do(http.MethodGet, "/api/resource?key=events&type=Bogus", "bob", nil), http.StatusBadRequest, plugin.CodeBadRequest)
	expect(t, e.do(http.MethodGet, "/api/resource?key=configmaps&type=Warning", "bob", nil), http.StatusBadRequest, plugin.CodeBadRequest)
}
