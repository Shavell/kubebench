package kube

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/store"
)

// A Secret created with `kubectl apply` repeats its values in the
// last-applied-configuration annotation; no read path may return them.
func TestSecretValuesAreRedactedOnEveryReadPath(t *testing.T) {
	const value = "S3cr3t-Viewer-Must-Not-See"
	encoded := base64.StdEncoding.EncodeToString([]byte(value))
	applied := `{"apiVersion":"v1","kind":"Secret","metadata":{"name":"db","namespace":"shop"},"stringData":{"password":"` + value + `"}}`
	secret := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata": map[string]any{
			"name":      "db",
			"namespace": "shop",
			"annotations": map[string]any{
				lastAppliedAnnotation: applied,
				"team":                "payments",
			},
		},
		"data": map[string]any{"password": encoded},
	}}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{Catalog["secrets"].GVR: "SecretList"}, secret)
	rt := NewRuntimeForTest(store.Cluster{ID: 1, Name: "test"}, fake.NewClientset(), dyn)
	ctx := context.Background()

	list, _, err := rt.ListGeneric(ctx, "secrets", "shop", 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListGeneric = %v, %v", list, err)
	}
	one, err := rt.GetGeneric(ctx, "secrets", "shop", "db")
	if err != nil {
		t.Fatal(err)
	}
	ref := ObjectRef{Kind: "Secret", Namespace: "shop", Name: "db"}
	text, err := rt.ObjectYAML(ctx, ref, false)
	if err != nil {
		t.Fatal(err)
	}
	neat, err := rt.ObjectYAML(ctx, ref, true)
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]string{"ListGeneric": asJSON(t, list), "GetGeneric": asJSON(t, one), "ObjectYAML": text, "ObjectYAML neat": neat} {
		if strings.Contains(got, value) || strings.Contains(got, encoded) {
			t.Errorf("%s leaks the Secret value: %s", name, got)
		}
		if !strings.Contains(got, "payments") || !strings.Contains(got, "password") {
			t.Errorf("%s must keep other annotations and the keys: %s", name, got)
		}
	}
}

func TestListGenericDropsManagedFields(t *testing.T) {
	secret := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata": map[string]any{
			"name":          "db",
			"namespace":     "shop",
			"managedFields": []any{map[string]any{"manager": "kubectl"}},
		},
	}}
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{Catalog["secrets"].GVR: "SecretList"}, secret)
	rt := NewRuntimeForTest(store.Cluster{ID: 1, Name: "test"}, fake.NewClientset(), dyn)

	list, _, err := rt.ListGeneric(context.Background(), "secrets", "shop", 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListGeneric = %v, %v", list, err)
	}
	if _, ok := list[0]["managedFields"]; ok {
		t.Errorf("ListGeneric added top-level managedFields: %v", list[0])
	}
	if meta, _ := list[0]["metadata"].(map[string]any); meta != nil {
		if _, ok := meta["managedFields"]; ok {
			t.Errorf("ListGeneric kept metadata.managedFields: %v", meta)
		}
	}
	if got := asJSON(t, list); strings.Contains(got, "managedFields") {
		t.Errorf("ListGeneric JSON still mentions managedFields: %s", got)
	}
}

// ListGenericSelected sends its field selector with every page.
func TestListGenericSelected(t *testing.T) {
	dyn := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(),
		map[schema.GroupVersionResource]string{Catalog["events"].GVR: "EventList"})
	var calls []metav1.ListOptions
	dyn.PrependReactor("list", "events", func(action k8stesting.Action) (bool, runtime.Object, error) {
		calls = append(calls, action.(k8stesting.ListActionImpl).ListOptions)
		return false, nil, nil
	})
	rt := NewRuntimeForTest(store.Cluster{ID: 1, Name: "test"}, fake.NewClientset(), dyn)
	if _, _, err := rt.ListGenericSelected(context.Background(), "events", "shop", "type=Warning", 10); err != nil {
		t.Fatal(err)
	}
	if _, _, err := rt.ListGeneric(context.Background(), "events", "shop", 0); err != nil {
		t.Fatal(err)
	}
	want := []metav1.ListOptions{{FieldSelector: "type=Warning", Limit: 10}, {ResourceVersion: "0", Limit: listChunk}}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("list requests = %+v, want %+v", calls, want)
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
