package kube

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/store"
)

// fakePages serves total items in pages as an API server does: Limit and
// Continue (an offset) honoured unless ignoreLimit (a watch cache that
// cannot page); RemainingItemCount only when withCount.
type fakePages struct {
	total       int
	ignoreLimit bool
	withCount   bool
	expireOnce  bool // the first continuation answers 410 Gone
	calls       []metav1.ListOptions
}

func (f *fakePages) page(_ context.Context, opts metav1.ListOptions) ([]int, metav1.ListMeta, error) {
	f.calls = append(f.calls, opts)
	start := 0
	if opts.Continue != "" {
		if f.expireOnce {
			f.expireOnce = false
			return nil, metav1.ListMeta{}, apierrors.NewResourceExpired("continue expired")
		}
		start, _ = strconv.Atoi(opts.Continue)
	}
	end := f.total
	if opts.Limit > 0 && !f.ignoreLimit && start+int(opts.Limit) < f.total {
		end = start + int(opts.Limit)
	}
	items := make([]int, 0, end-start)
	for i := start; i < end; i++ {
		items = append(items, i)
	}
	var meta metav1.ListMeta
	if end < f.total {
		meta.Continue = strconv.Itoa(end)
		if f.withCount {
			n := int64(f.total - end)
			meta.RemainingItemCount = &n
		}
	}
	return items, meta, nil
}

func TestPagedList(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name      string
		pages     fakePages
		limit     int
		wantLen   int
		wantCut   int64 // -2 = not truncated
		wantCalls int
	}{
		{"all, paged", fakePages{total: 1234}, 0, 1234, -2, 3},
		{"all, small", fakePages{total: 7}, 0, 7, -2, 1},
		{"limit not reached", fakePages{total: 300}, 1000, 300, -2, 1},
		{"limit exactly reached", fakePages{total: 500}, 500, 500, -2, 1},
		{"limit with count", fakePages{total: 2000, withCount: true}, 700, 700, 1300, 2},
		{"limit without count", fakePages{total: 2000}, 700, 700, -1, 2},
		{"cache ignores limit", fakePages{total: 2000, ignoreLimit: true}, 700, 700, 1300, 1},
		{"expired continue restarts", fakePages{total: 1200, expireOnce: true}, 0, 1200, -2, 3},
		{"expired continue restarts with limit", fakePages{total: 2000, expireOnce: true}, 700, 700, -1, 4},
		{"cache ignores limit with count", fakePages{total: 2000, ignoreLimit: true, withCount: true}, 700, 700, 1300, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.pages
			items, cut, err := pagedList(ctx, tc.limit, f.page)
			if err != nil {
				t.Fatal(err)
			}
			if len(items) != tc.wantLen {
				t.Errorf("len = %d, want %d", len(items), tc.wantLen)
			}
			for i, v := range items {
				if v != i {
					t.Fatalf("items[%d] = %d: duplicates or gaps", i, v)
				}
			}
			switch {
			case tc.wantCut == -2 && cut != nil:
				t.Errorf("truncated %+v, want complete", *cut)
			case tc.wantCut != -2 && (cut == nil || cut.Remaining != tc.wantCut):
				t.Errorf("cut = %+v, want remaining %d", cut, tc.wantCut)
			}
			if len(f.calls) != tc.wantCalls {
				t.Errorf("%d calls, want %d: %+v", len(f.calls), tc.wantCalls, f.calls)
			}
			// A complete list reads the watch cache (resourceVersion 0, which
			// ignores limit); a limited one names no version, so that every
			// request, a restart included, is bounded by its limit.
			// Continuations name no version.
			for i, c := range f.calls {
				switch {
				case c.Continue != "":
					if c.ResourceVersion != "" {
						t.Errorf("continuation with resourceVersion %q", c.ResourceVersion)
					}
				case tc.limit == 0 && i == 0:
					if c.ResourceVersion != "0" {
						t.Errorf("first page resourceVersion %q, want 0", c.ResourceVersion)
					}
				case tc.limit > 0:
					if c.ResourceVersion != "" {
						t.Errorf("request %d of a limited list with resourceVersion %q", i, c.ResourceVersion)
					}
				}
				if tc.limit > 0 && (c.Limit <= 0 || c.Limit > int64(tc.limit)) {
					t.Errorf("request %d: page limit %d, want 1..%d", i, c.Limit, tc.limit)
				}
			}
		})
	}
}

func TestCountPaged(t *testing.T) {
	for _, tc := range []struct {
		name      string
		pages     fakePages
		wantCalls int
	}{
		{"one page", fakePages{total: 42}, 1},
		{"paged", fakePages{total: 1700}, 4},
		{"remaining count ends early", fakePages{total: 1700, withCount: true}, 1},
		{"cache ignores limit", fakePages{total: 1700, ignoreLimit: true}, 1},
		{"expired continue restarts paged", fakePages{total: 1200, expireOnce: true}, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.pages
			n, err := countPaged(context.Background(), func(ctx context.Context, opts metav1.ListOptions) (int, metav1.ListMeta, error) {
				items, meta, err := f.page(ctx, opts)
				return len(items), meta, err
			})
			if err != nil || n != f.total {
				t.Fatalf("count = %d, %v; want %d", n, err, f.total)
			}
			if len(f.calls) != tc.wantCalls {
				t.Errorf("%d calls, want %d", len(f.calls), tc.wantCalls)
			}
			// Every request is a bounded page without a resourceVersion,
			// so the cluster reports remainingItemCount where it can.
			for i, c := range f.calls {
				if c.ResourceVersion != "" || c.Limit != listChunk {
					t.Errorf("request %d: resourceVersion %q, limit %d; want \"\", %d", i, c.ResourceVersion, c.Limit, listChunk)
				}
			}
		})
	}
}

// scanList hands over every page once, from the watch cache, and starts
// over after an expired continue token.
func TestScanList(t *testing.T) {
	for _, tc := range []struct {
		name      string
		pages     fakePages
		wantCalls int
	}{
		{"paged", fakePages{total: 1234}, 3},
		{"cache ignores limit", fakePages{total: 1234, ignoreLimit: true}, 1},
		{"expired continue restarts", fakePages{total: 1200, expireOnce: true}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.pages
			var seen []int
			err := scanList(context.Background(), f.page, func() { seen = seen[:0] }, func(items []int) { seen = append(seen, items...) })
			if err != nil {
				t.Fatal(err)
			}
			if len(seen) != f.total {
				t.Fatalf("saw %d items, want %d", len(seen), f.total)
			}
			for i, v := range seen {
				if v != i {
					t.Fatalf("seen[%d] = %d: duplicates or gaps", i, v)
				}
			}
			if len(f.calls) != tc.wantCalls || f.calls[0].ResourceVersion != "0" {
				t.Errorf("requests = %+v", f.calls)
			}
		})
	}
}

func TestNodeFieldSelector(t *testing.T) {
	for _, tc := range []struct{ name, node, want string }{
		{"no node", "", ""},
		{"a node", "worker-1", "spec.nodeName=worker-1"},
		{"a name with selector syntax", "a,b=c", `spec.nodeName=a\,b\=c`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := nodeFieldSelector(tc.node); got != tc.want {
				t.Fatalf("nodeFieldSelector(%q) = %q, want %q", tc.node, got, tc.want)
			}
		})
	}
}

// podPages makes pod lists answer in two pages, a then b, and records the
// options of each list request.
func podPages(cs *fake.Clientset, a, b corev1.Pod) *[]metav1.ListOptions {
	var calls []metav1.ListOptions
	cs.PrependReactor("list", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		opts := action.(k8stesting.ListActionImpl).ListOptions
		calls = append(calls, opts)
		if opts.Continue == "" {
			return true, &corev1.PodList{ListMeta: metav1.ListMeta{Continue: "page-2"}, Items: []corev1.Pod{a}}, nil
		}
		return true, &corev1.PodList{Items: []corev1.Pod{b}}, nil
	})
	return &calls
}

func TestListPods(t *testing.T) {
	dns := map[string]string{"k8s-app": "kube-dns"}
	a := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "a", Namespace: "shop", Labels: dns}, Spec: corev1.PodSpec{NodeName: "worker-1"}}
	b := corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "b", Namespace: "shop", Labels: dns}, Spec: corev1.PodSpec{NodeName: "worker-1"}}
	for _, tc := range []struct {
		name, namespace, node string
		filter                ListFilter
		selector, labels      string
	}{
		{"every pod", "", "", ListFilter{}, "", ""},
		{"the pods on one node", "", "worker-1", ListFilter{}, "spec.nodeName=worker-1", ""},
		{"the pods of one namespace on one node", "shop", "worker-1", ListFilter{}, "spec.nodeName=worker-1", ""},
		{"one pod by name", "shop", "", ListFilter{Name: "a"}, "metadata.name=a", ""},
		{"one pod by name on one node", "shop", "worker-1", ListFilter{Name: "a"}, "spec.nodeName=worker-1,metadata.name=a", ""},
		{"the pods a selector matches", "shop", "", ListFilter{LabelSelector: "k8s-app=kube-dns"}, "", "k8s-app=kube-dns"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs := fake.NewClientset()
			calls := podPages(cs, a, b)
			rt := NewRuntimeForTest(store.Cluster{ID: 1, Name: "test"}, cs, dynamicfake.NewSimpleDynamicClient(runtime.NewScheme()))

			pods, cut, err := rt.ListPods(context.Background(), tc.namespace, tc.node, tc.filter, 0)
			if err != nil {
				t.Fatal(err)
			}
			if want := []PodInfo{MapPod(&a), MapPod(&b)}; !reflect.DeepEqual(pods, want) {
				t.Fatalf("pods = %+v, want %+v", pods, want)
			}
			if cut != nil {
				t.Fatalf("cut = %+v", cut)
			}
			// The selectors go with every page, from the watch cache.
			want := []metav1.ListOptions{
				{FieldSelector: tc.selector, LabelSelector: tc.labels, ResourceVersion: "0", Limit: listChunk},
				{FieldSelector: tc.selector, LabelSelector: tc.labels, Continue: "page-2", Limit: listChunk},
			}
			if !reflect.DeepEqual(*calls, want) {
				t.Fatalf("list requests = %+v, want %+v", *calls, want)
			}
			var namespaces []string
			for _, action := range cs.Actions() {
				namespaces = append(namespaces, action.GetNamespace())
			}
			if want := []string{tc.namespace, tc.namespace}; !slices.Equal(namespaces, want) {
				t.Fatalf("namespaces = %q, want %q", namespaces, want)
			}
		})
	}
}

// TestListFilters checks that the Deployment, Service and Node lists send
// a ListFilter's selectors with their list requests.
func TestListFilters(t *testing.T) {
	filter := ListFilter{Name: "web", LabelSelector: "tier in (front),!legacy"}
	want := metav1.ListOptions{FieldSelector: "metadata.name=web", LabelSelector: "tier in (front),!legacy", ResourceVersion: "0", Limit: listChunk}
	for _, tc := range []struct {
		resource string
		list     func(rt *Runtime) error
	}{
		{"deployments", func(rt *Runtime) error {
			_, _, err := rt.ListDeployments(context.Background(), "shop", filter, 0)
			return err
		}},
		{"services", func(rt *Runtime) error {
			_, _, err := rt.ListServices(context.Background(), "shop", filter, 0)
			return err
		}},
		{"nodes", func(rt *Runtime) error { _, _, err := rt.ListNodes(context.Background(), filter, 0); return err }},
	} {
		t.Run(tc.resource, func(t *testing.T) {
			cs := fake.NewClientset()
			var calls []metav1.ListOptions
			cs.PrependReactor("list", tc.resource, func(action k8stesting.Action) (bool, runtime.Object, error) {
				calls = append(calls, action.(k8stesting.ListActionImpl).ListOptions)
				return false, nil, nil
			})
			rt := NewRuntimeForTest(store.Cluster{ID: 1, Name: "test"}, cs, dynamicfake.NewSimpleDynamicClient(runtime.NewScheme()))
			if err := tc.list(rt); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(calls, []metav1.ListOptions{want}) {
				t.Fatalf("list requests = %+v, want %+v", calls, want)
			}
		})
	}
}

func TestMapDeploymentSelector(t *testing.T) {
	for _, tc := range []struct {
		name     string
		selector *metav1.LabelSelector
		want     string
	}{
		{"none", nil, ""},
		{"empty", &metav1.LabelSelector{}, ""},
		{"matchLabels without app", &metav1.LabelSelector{MatchLabels: map[string]string{"k8s-app": "kube-dns"}}, "k8s-app=kube-dns"},
		{"matchLabels and matchExpressions", &metav1.LabelSelector{
			MatchLabels: map[string]string{"app.kubernetes.io/name": "web", "app.kubernetes.io/instance": "shop"},
			MatchExpressions: []metav1.LabelSelectorRequirement{
				{Key: "tier", Operator: metav1.LabelSelectorOpIn, Values: []string{"front", "edge"}},
				{Key: "legacy", Operator: metav1.LabelSelectorOpDoesNotExist},
			},
		}, "app.kubernetes.io/instance=shop,app.kubernetes.io/name=web,!legacy,tier in (edge,front)"},
		{"invalid", &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "tier", Operator: "Near"}}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Labels: map[string]string{"app": "web"}}, Spec: appsv1.DeploymentSpec{Selector: tc.selector}}
			if got := MapDeployment(&d).Selector; got != tc.want {
				t.Fatalf("Selector = %q, want %q", got, tc.want)
			}
		})
	}
}
