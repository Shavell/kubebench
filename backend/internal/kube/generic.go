package kube

import (
	"context"
	"fmt"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"kubebench/internal/reason"
)

// ListGeneric lists any catalog resource via the dynamic client and
// returns the raw objects (the frontend renders columns from them).
// Secret data values and the credentials of the credential kinds (a
// Route's TLS key, webhook secrets) are redacted; keys are kept. At most
// limit objects (0 = all) are returned, see pagedList.
//
// A type of catalogVersions is read at the version the cluster serves; one
// it serves in none of them is an OpUnavailable error (CatalogResource).
func (r *Runtime) ListGeneric(ctx context.Context, key, namespace string, limit int) ([]map[string]any, *Truncated, error) {
	return r.ListGenericSelected(ctx, key, namespace, "", limit)
}

// ListGenericSelected is ListGeneric for the objects a field selector
// ("" = all) matches, sent with every page.
func (r *Runtime) ListGenericSelected(ctx context.Context, key, namespace, fieldSelector string, limit int) ([]map[string]any, *Truncated, error) {
	rt, err := r.CatalogResource(key)
	if err != nil {
		return nil, nil, err
	}
	var res dynamic.ResourceInterface = r.Dyn.Resource(rt.GVR)
	if rt.Namespaced && namespace != "" {
		res = r.Dyn.Resource(rt.GVR).Namespace(namespace)
	}
	page := unstructuredPage(res)
	items, cut, err := pagedList(ctx, limit, func(ctx context.Context, opts metav1.ListOptions) ([]unstructured.Unstructured, metav1.ListMeta, error) {
		opts.FieldSelector = fieldSelector
		return page(ctx, opts)
	})
	if err != nil {
		// A type not served by this cluster (older version / not installed)
		// reads as empty rather than an error.
		if apierrors.IsNotFound(err) || meta.IsNoMatchError(err) {
			return []map[string]any{}, nil, nil
		}
		return nil, nil, err
	}
	out := make([]map[string]any, 0, len(items))
	for i := range items {
		obj := items[i].Object
		if meta, ok := obj["metadata"].(map[string]any); ok {
			delete(meta, "managedFields")
		}
		redactObject(rt.GVR.GroupResource(), obj)
		out = append(out, obj)
	}
	return out, cut, nil
}

// unstructuredPage lists one page of res for pagedList.
func unstructuredPage(res dynamic.ResourceInterface) listPage[unstructured.Unstructured] {
	return func(ctx context.Context, opts metav1.ListOptions) ([]unstructured.Unstructured, metav1.ListMeta, error) {
		l, err := res.List(ctx, opts)
		if err != nil {
			return nil, metav1.ListMeta{}, err
		}
		return l.Items, metav1.ListMeta{Continue: l.GetContinue(), RemainingItemCount: l.GetRemainingItemCount()}, nil
	}
}

// GetGeneric fetches one catalog object (used for the detail view),
// redacted like ListGeneric.
func (r *Runtime) GetGeneric(ctx context.Context, key, namespace, name string) (map[string]any, error) {
	rt, err := r.CatalogResource(key)
	if err != nil {
		return nil, err
	}
	var obj *unstructured.Unstructured
	if rt.Namespaced && namespace != "" {
		obj, err = r.Dyn.Resource(rt.GVR).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	} else {
		obj, err = r.Dyn.Resource(rt.GVR).Get(ctx, name, metav1.GetOptions{})
	}
	if err != nil {
		return nil, err
	}
	if meta, ok := obj.Object["metadata"].(map[string]any); ok {
		delete(meta, "managedFields")
	}
	redactObject(rt.GVR.GroupResource(), obj.Object)
	return obj.Object, nil
}

// CatalogResource returns the catalog type of key with the resource it is
// read at: its Catalog entry, or for a type of catalogVersions the entry
// at the first of its versions the cluster serves (from cached discovery,
// refreshed on a miss as ResolveKind does). A cluster that serves none of
// them is an OpUnavailable error.
func (r *Runtime) CatalogResource(key string) (ResourceType, error) {
	rt, ok := Catalog[key]
	if !ok {
		return rt, unknownResource(key)
	}
	versions, ok := catalogVersions[key]
	if !ok {
		return rt, nil
	}
	gk := schema.GroupKind{Group: rt.GVR.Group, Kind: rt.Kind}
	var found *meta.RESTMapping
	err := r.retryOnNoMatch(func() error {
		for _, v := range versions {
			m, err := r.mapper.RESTMapping(gk, v)
			if err == nil {
				found = m
				return nil
			}
			if !meta.IsNoMatchError(err) {
				return err
			}
		}
		return &meta.NoKindMatchError{GroupKind: gk, SearchedVersions: versions}
	})
	if meta.IsNoMatchError(err) {
		return rt, opError(OpUnavailable, reasonNotServed, reason.Params{
			"kind": rt.Kind, "group": rt.GVR.Group, "versions": strings.Join(versions, ", "),
		})
	}
	if err != nil {
		return rt, err
	}
	rt.GVR = found.Resource
	return rt, nil
}

// unknownResource is a 400 for a catalog key the API does not know.
func unknownResource(key string) error {
	return apierrors.NewBadRequest(fmt.Sprintf("unknown resource %q", key))
}

// lastAppliedAnnotation is kubectl's client-side apply state: a copy of
// the manifest last applied, which for a Secret includes its values.
const lastAppliedAnnotation = "kubectl.kubernetes.io/last-applied-configuration"

// redactedValue replaces a hidden value that has no byte count to show.
const redactedValue = "<redacted>"

// redactSecret replaces data/stringData values with a byte-count marker
// so the values never reach the browser, keeping keys visible. kubectl's
// last-applied-configuration annotation repeats the values and is
// redacted too.
func redactSecret(obj map[string]any) {
	for _, field := range []string{"data", "stringData"} {
		if data, ok := obj[field].(map[string]any); ok {
			for k, v := range data {
				if s, ok := v.(string); ok {
					data[k] = fmt.Sprintf("<%d bytes, redacted>", len(s))
				} else {
					data[k] = redactedValue
				}
			}
		}
	}
	redactLastApplied(obj)
}

// IsRedacted reports whether s is one of redactSecret's markers ("<12
// bytes, redacted>", "<redacted>") rather than a real value. A base64
// data value cannot look like one.
func IsRedacted(s string) bool {
	return strings.HasPrefix(s, "<") && strings.HasSuffix(s, "redacted>")
}
