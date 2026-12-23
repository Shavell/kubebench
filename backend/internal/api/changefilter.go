package api

import (
	"context"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"kubebench/internal/kube"
	"kubebench/internal/watch"
)

type changeResource struct {
	schema.GroupResource
	namespaced bool
}

// changeFilter keeps the changes of a user's view (§7.20) that its user
// may see. The hub is shared by all users and watches with the stored
// credential, so without it a user would learn in which namespaces
// objects they may not list change. A change passes when the user may
// list the topic's resource in all namespaces (or, cluster-scoped, at
// all), or in the change's namespace. A change after an overflow
// (namespace "" of a namespaced resource) becomes one change per
// namespace the stream has already seen the user may list. Answers come
// from the view's access cache.
type changeFilter struct {
	rt        *kube.Runtime
	resources map[string]changeResource
	seen      map[string]map[string]bool // topic → namespaces the user may list
}

func newChangeFilter(rt *kube.Runtime) *changeFilter {
	return &changeFilter{rt: rt, resources: map[string]changeResource{}, seen: map[string]map[string]bool{}}
}

// maxSeenNamespaces bounds the namespaces remembered per topic.
const maxSeenNamespaces = 256

func (f *changeFilter) keep(ctx context.Context, changes []watch.Change) []watch.Change {
	var out []watch.Change
	for _, ch := range changes {
		resolved, ok := f.resources[ch.Topic]
		if !ok {
			resource, group := watch.SplitTopic(ch.Topic)
			gvr, ns, err := f.rt.ResolveResource(ctx, group, resource)
			if err != nil {
				continue // cannot tell what the change reveals
			}
			resolved = changeResource{gvr.GroupResource(), ns}
			f.resources[ch.Topic] = resolved
		}
		allowed := func(namespace string) bool {
			ok, err := f.rt.Allowed(ctx, kube.AccessCheck{Verb: "list", Group: resolved.Group, Resource: resolved.Resource, Namespace: namespace})
			return err == nil && ok
		}
		if allowed("") {
			out = append(out, ch)
			continue
		}
		if !resolved.namespaced {
			continue
		}
		if ch.Namespace == "" {
			for ns := range f.seen[ch.Topic] {
				if allowed(ns) {
					out = append(out, watch.Change{Topic: ch.Topic, Namespace: ns})
				}
			}
			continue
		}
		if allowed(ch.Namespace) {
			out = append(out, ch)
			if f.seen[ch.Topic] == nil {
				f.seen[ch.Topic] = map[string]bool{}
			}
			if len(f.seen[ch.Topic]) < maxSeenNamespaces {
				f.seen[ch.Topic][ch.Namespace] = true
			}
		}
	}
	return out
}
