package kube

import (
	"container/heap"
	"context"
	"sort"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/runtime"
)

// RecentEvents returns the n most recently seen events (eventLastSeen) in
// namespace ("" = all) of eventType ("" = every type, else a field
// selector on type), newest first, as raw objects like ListGeneric's, and
// how many events match in all. The list is read from the watch cache
// page by page and only the newest n are kept while reading: the cluster
// lists events by namespace and name, not by time, so no page can be cut
// before all are seen.
func (r *Runtime) RecentEvents(ctx context.Context, namespace, eventType string, n int) ([]map[string]any, int, error) {
	selector := ""
	if eventType != "" {
		selector = fields.OneTermEqualSelector("type", eventType).String()
	}
	newest := &eventHeap{}
	total := 0
	err := scanList(ctx, func(ctx context.Context, opts metav1.ListOptions) ([]corev1.Event, metav1.ListMeta, error) {
		opts.FieldSelector = selector
		l, err := r.CS.CoreV1().Events(namespace).List(ctx, opts)
		if err != nil {
			return nil, metav1.ListMeta{}, err
		}
		return l.Items, l.ListMeta, nil
	}, func() {
		*newest = (*newest)[:0]
		total = 0
	}, func(items []corev1.Event) {
		total += len(items)
		for i := range items {
			if newest.Len() < n {
				heap.Push(newest, items[i])
			} else if n > 0 && newerEvent(&items[i], &(*newest)[0]) {
				(*newest)[0] = items[i]
				heap.Fix(newest, 0)
			}
		}
	})
	if err != nil {
		return nil, 0, err
	}
	kept := *newest
	sort.Slice(kept, func(i, j int) bool { return newerEvent(&kept[i], &kept[j]) })
	out := make([]map[string]any, 0, len(kept))
	for i := range kept {
		obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&kept[i])
		if err != nil {
			return nil, 0, err
		}
		obj["apiVersion"], obj["kind"] = "v1", "Event"
		if meta, ok := obj["metadata"].(map[string]any); ok {
			delete(meta, "managedFields")
		}
		out = append(out, obj)
	}
	return out, total, nil
}

// newerEvent orders events newest first, by namespace and name among
// events seen at the same time.
func newerEvent(a, b *corev1.Event) bool {
	ta, tb := eventLastSeen(a), eventLastSeen(b)
	if !ta.Equal(tb) {
		return ta.After(tb)
	}
	if a.Namespace != b.Namespace {
		return a.Namespace < b.Namespace
	}
	return a.Name < b.Name
}

// eventHeap holds the newest events read so far with the oldest of them
// on top, so a newer one replaces it.
type eventHeap []corev1.Event

func (h eventHeap) Len() int           { return len(h) }
func (h eventHeap) Less(i, j int) bool { return newerEvent(&h[j], &h[i]) }
func (h eventHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *eventHeap) Push(x any)        { *h = append(*h, x.(corev1.Event)) }
func (h *eventHeap) Pop() any {
	old := *h
	last := old[len(old)-1]
	*h = old[:len(old)-1]
	return last
}
