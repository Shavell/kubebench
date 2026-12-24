package kube

import (
	"context"
	"slices"
	"strconv"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/store"
)

func TestMapEventSeries(t *testing.T) {
	now := time.Now()
	for name, tc := range map[string]struct {
		ev    corev1.Event
		count int32
		age   time.Duration
	}{
		"legacy": {corev1.Event{Count: 4, LastTimestamp: metav1.NewTime(now.Add(-2 * time.Minute))}, 4, 2 * time.Minute},
		"series": {corev1.Event{
			EventTime: metav1.NewMicroTime(now.Add(-time.Hour)),
			Series:    &corev1.EventSeries{Count: 17, LastObservedTime: metav1.NewMicroTime(now.Add(-3 * time.Minute))},
		}, 17, 3 * time.Minute},
		"eventTime only": {corev1.Event{EventTime: metav1.NewMicroTime(now.Add(-5 * time.Minute))}, 1, 5 * time.Minute},
	} {
		got := MapEvent(&tc.ev)
		if got.Count != tc.count || got.Age != FormatAge(now.Add(-tc.age)) {
			t.Errorf("%s: count %d age %s, want %d %s", name, got.Count, got.Age, tc.count, FormatAge(now.Add(-tc.age)))
		}
	}
}

func TestListEventsNewestFirst(t *testing.T) {
	now := time.Now()
	ev := func(name string, ago time.Duration, series bool) *corev1.Event {
		e := &corev1.Event{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"}, Reason: name,
			LastTimestamp: metav1.NewTime(now.Add(-ago))}
		if series {
			e.LastTimestamp = metav1.NewTime(now.Add(-2 * time.Hour))
			e.Series = &corev1.EventSeries{Count: 3, LastObservedTime: metav1.NewMicroTime(now.Add(-ago))}
		}
		return e
	}
	cs := fake.NewClientset(ev("old", time.Hour, false), ev("new", time.Minute, false), ev("mid", 10*time.Minute, true))
	rt := NewRuntimeForTest(store.Cluster{Name: "t"}, cs, nil)
	out, err := rt.ListEvents(context.Background(), "default", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range out {
		got = append(got, e.Reason)
	}
	if len(got) != 3 || got[0] != "new" || got[1] != "mid" || got[2] != "old" {
		t.Fatalf("order = %v", got)
	}
}

// RecentEvents keeps the newest n events of every page (the cluster's
// list order is not by time), asks only for events of the type, reads
// the watch cache, and counts every match.
func TestRecentEvents(t *testing.T) {
	now := time.Now()
	ev := func(name string, ago time.Duration) corev1.Event {
		return corev1.Event{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"}, Type: corev1.EventTypeWarning,
			Reason: name, LastTimestamp: metav1.NewTime(now.Add(-ago))}
	}
	pages := [][]corev1.Event{
		{ev("p1-old", 5*time.Hour), ev("p1-newest", time.Minute), ev("p1-mid", time.Hour)},
		{ev("p2-new", 2*time.Minute), ev("p2-old", 4*time.Hour)},
		{ev("p3-newer", 90*time.Second), ev("p3-oldest", 9*time.Hour)},
	}
	for _, tc := range []struct {
		name      string
		n         int
		namespace string
		eventType string
		want      []string
	}{
		{"newest three", 3, "", corev1.EventTypeWarning, []string{"p1-newest", "p3-newer", "p2-new"}},
		{"more than there are", 50, "default", "", []string{"p1-newest", "p3-newer", "p2-new", "p1-mid", "p2-old", "p1-old", "p3-oldest"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs := fake.NewClientset()
			var calls []metav1.ListOptions
			var namespaces []string
			cs.PrependReactor("list", "events", func(action k8stesting.Action) (bool, runtime.Object, error) {
				opts := action.(k8stesting.ListActionImpl).ListOptions
				calls = append(calls, opts)
				namespaces = append(namespaces, action.GetNamespace())
				i := 0
				if opts.Continue != "" {
					i, _ = strconv.Atoi(opts.Continue)
				}
				l := &corev1.EventList{Items: pages[i]}
				if i+1 < len(pages) {
					l.Continue = strconv.Itoa(i + 1)
				}
				return true, l, nil
			})
			rt := NewRuntimeForTest(store.Cluster{Name: "t"}, cs, nil)
			out, total, err := rt.RecentEvents(context.Background(), tc.namespace, tc.eventType, tc.n)
			if err != nil {
				t.Fatal(err)
			}
			if total != 7 {
				t.Errorf("total = %d, want 7", total)
			}
			var got []string
			for _, o := range out {
				if o["kind"] != "Event" || o["apiVersion"] != "v1" {
					t.Fatalf("object without its type: %v", o)
				}
				got = append(got, o["reason"].(string))
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("events = %v, want %v", got, tc.want)
			}
			wantField := ""
			if tc.eventType != "" {
				wantField = "type=" + tc.eventType
			}
			if len(calls) != len(pages) {
				t.Fatalf("%d list requests, want %d", len(calls), len(pages))
			}
			if calls[0].ResourceVersion != "0" {
				t.Errorf("first page resourceVersion %q, want 0", calls[0].ResourceVersion)
			}
			for i, c := range calls {
				if c.FieldSelector != wantField || c.Limit != listChunk || namespaces[i] != tc.namespace {
					t.Errorf("request %d = %+v in %q", i, c, namespaces[i])
				}
			}
		})
	}
}

// An object's events are read from the watch cache, and a caller that
// names the object's UID causes no read of the object.
func TestListEventsWatchCacheAndUID(t *testing.T) {
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "web-1", Namespace: "shop", UID: "uid-now"}}
	for _, tc := range []struct {
		name, uid, wantUID string
		wantGet            bool
	}{
		{"uid given", "uid-given", "uid-given", false},
		{"uid looked up", "", "uid-now", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs := fake.NewClientset(pod)
			rt := NewRuntimeForTest(store.Cluster{Name: "t"}, cs, nil)
			if _, err := rt.ListEvents(context.Background(), "shop", "Pod", "web-1", tc.uid); err != nil {
				t.Fatal(err)
			}
			var gets int
			var list *k8stesting.ListActionImpl
			for _, a := range cs.Actions() {
				switch a := a.(type) {
				case k8stesting.GetActionImpl:
					gets++
				case k8stesting.ListActionImpl:
					list = &a
				}
			}
			if (gets > 0) != tc.wantGet {
				t.Errorf("%d object reads, want any: %v", gets, tc.wantGet)
			}
			if list == nil {
				t.Fatal("no events list")
			}
			if list.ListOptions.ResourceVersion != "0" {
				t.Errorf("resourceVersion %q, want 0", list.ListOptions.ResourceVersion)
			}
			want := "involvedObject.kind=Pod,involvedObject.name=web-1,involvedObject.namespace=shop,involvedObject.uid=" + tc.wantUID
			if got := list.ListOptions.FieldSelector; got != want {
				t.Errorf("field selector %q, want %q", got, want)
			}
		})
	}
}

// The views' objects carry their UID, which their events tables send.
func TestMappedObjectsCarryUID(t *testing.T) {
	meta := metav1.ObjectMeta{Name: "x", Namespace: "shop", UID: "uid-1"}
	for kind, uid := range map[string]string{
		"Pod":        string(MapPod(&corev1.Pod{ObjectMeta: meta}).UID),
		"Deployment": string(MapDeployment(&appsv1.Deployment{ObjectMeta: meta}).UID),
		"Service":    string(MapService(&corev1.Service{ObjectMeta: meta}).UID),
		"Node":       string(MapNode(&corev1.Node{ObjectMeta: meta}).UID),
	} {
		if uid != "uid-1" {
			t.Errorf("%s uid = %q", kind, uid)
		}
	}
}
