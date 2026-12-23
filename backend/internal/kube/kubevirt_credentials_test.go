package kube

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	"sigs.k8s.io/yaml"

	"kubebench/internal/kube/kubetest"
	"kubebench/internal/store"
)

// cloudInitSentinel stands for a password in a VM's cloud-init data; no
// read path may show it, plain or base64-encoded.
const cloudInitSentinel = "CLOUDINIT-SENTINEL-hunter2"

var cloudInitSentinel64 = base64.StdEncoding.EncodeToString([]byte(cloudInitSentinel))

// kubeVirtKinds are the fake cluster's kinds plus KubeVirt's kinds that
// embed a VM spec, ControllerRevisions and CRDs (for reads by kind alone).
var kubeVirtKinds = append(append([]kubetest.Kind{}, kubetest.Kinds...),
	kubetest.Kind{GVK: schema.GroupVersionKind{Group: "kubevirt.io", Version: "v1", Kind: "VirtualMachine"}, Resource: "virtualmachines", Namespaced: true},
	kubetest.Kind{GVK: schema.GroupVersionKind{Group: "kubevirt.io", Version: "v1", Kind: "VirtualMachineInstance"}, Resource: "virtualmachineinstances", Namespaced: true},
	kubetest.Kind{GVK: schema.GroupVersionKind{Group: "kubevirt.io", Version: "v1", Kind: "VirtualMachineInstanceReplicaSet"}, Resource: "virtualmachineinstancereplicasets", Namespaced: true},
	kubetest.Kind{GVK: schema.GroupVersionKind{Group: "pool.kubevirt.io", Version: "v1alpha1", Kind: "VirtualMachinePool"}, Resource: "virtualmachinepools", Namespaced: true},
	kubetest.Kind{GVK: schema.GroupVersionKind{Group: "snapshot.kubevirt.io", Version: "v1beta1", Kind: "VirtualMachineSnapshotContent"}, Resource: "virtualmachinesnapshotcontents", Namespaced: true},
	kubetest.Kind{GVK: schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "ControllerRevision"}, Resource: "controllerrevisions", Namespaced: true},
	kubetest.Kind{GVK: schema.GroupVersionKind{Group: "apiextensions.k8s.io", Version: "v1", Kind: "CustomResourceDefinition"}, Resource: "customresourcedefinitions"},
)

// cloudInitVolumes is a volumes list with every inline cloud-init field
// holding the sentinel, a Secret reference and a disk without cloud-init.
func cloudInitVolumes() []any {
	return []any{
		map[string]any{"name": "cloudinit", "cloudInitNoCloud": map[string]any{
			"userData": "#cloud-config\npassword: " + cloudInitSentinel + "\n", "networkDataBase64": cloudInitSentinel64,
		}},
		map[string]any{"name": "configdrive", "cloudInitConfigDrive": map[string]any{
			"userDataBase64": cloudInitSentinel64, "networkData": "token: " + cloudInitSentinel,
			"networkDataSecretRef": map[string]any{"name": "keep-network-ref"},
		}},
		map[string]any{"name": "fromsecret", "cloudInitNoCloud": map[string]any{"userDataSecretRef": map[string]any{"name": "keep-user-ref"}}},
		map[string]any{"name": "rootdisk", "containerDisk": map[string]any{"image": "quay.io/containerdisks/fedora:keep"}},
	}
}

// vmTemplate is a VirtualMachine's template holding cloudInitVolumes.
func vmTemplate() map[string]any {
	return map[string]any{"spec": map[string]any{"volumes": cloudInitVolumes()}}
}

func kubeVirtCRD(group, kind, plural, version string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "apiextensions.k8s.io/v1",
		"kind":       "CustomResourceDefinition",
		"metadata":   map[string]any{"name": plural + "." + group},
		"spec": map[string]any{
			"group": group, "scope": "Namespaced",
			"names":    map[string]any{"plural": plural, "kind": kind},
			"versions": []any{map[string]any{"name": version, "served": true, "storage": true}},
		},
	}}
}

// kubeVirtObjects are one object of every kind that embeds cloud-init
// data, a ControllerRevision of a VM, one of a VirtualMachinePool, one of a
// StatefulSet and the CRDs.
func kubeVirtObjects() []*unstructured.Unstructured {
	vm := kubetest.Object("kubevirt.io/v1", "VirtualMachine", "vms", "fedora", map[string]any{
		"spec": map[string]any{"runStrategy": "Always", "template": vmTemplate()},
	})
	vm.SetLabels(map[string]string{"team": "virt"})
	vm.SetAnnotations(map[string]string{lastAppliedAnnotation: `{"spec":{"template":{"spec":{"volumes":[{"cloudInitNoCloud":{"userData":"` + cloudInitSentinel + `"}}]}}}}`})
	vmi := kubetest.Object("kubevirt.io/v1", "VirtualMachineInstance", "vms", "fedora", map[string]any{
		"spec": map[string]any{"volumes": cloudInitVolumes()},
	})
	rs := kubetest.Object("kubevirt.io/v1", "VirtualMachineInstanceReplicaSet", "vms", "fleet", map[string]any{
		"spec": map[string]any{"replicas": int64(2), "template": vmTemplate()},
	})
	pool := kubetest.Object("pool.kubevirt.io/v1alpha1", "VirtualMachinePool", "vms", "pool", map[string]any{
		"spec": map[string]any{"virtualMachineTemplate": map[string]any{"spec": map[string]any{"template": vmTemplate()}}},
	})
	content := kubetest.Object("snapshot.kubevirt.io/v1beta1", "VirtualMachineSnapshotContent", "vms", "snap", map[string]any{
		"spec": map[string]any{"source": map[string]any{"virtualMachine": map[string]any{"spec": map[string]any{"template": vmTemplate()}}}},
	})
	vmRevision := kubetest.Object("apps/v1", "ControllerRevision", "vms", "revision-start-vm-1234-1", map[string]any{
		"revision": int64(1),
		"data":     map[string]any{"spec": map[string]any{"template": vmTemplate()}},
	})
	vmRevision.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "kubevirt.io/v1", Kind: "VirtualMachine", Name: "fedora", UID: "1234"}})
	poolRevision := kubetest.Object("apps/v1", "ControllerRevision", "vms", "pool-1", map[string]any{
		"revision": int64(1),
		"data": map[string]any{"spec": map[string]any{
			"virtualMachineTemplate": map[string]any{"spec": map[string]any{"template": vmTemplate()}},
		}},
	})
	poolRevision.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "pool.kubevirt.io/v1alpha1", Kind: "VirtualMachinePool", Name: "pool", UID: "4321"}})
	stsRevision := kubetest.Object("apps/v1", "ControllerRevision", "vms", "web-5d8f", map[string]any{
		"revision": int64(3),
		"data":     map[string]any{"spec": map[string]any{"template": map[string]any{"metadata": map[string]any{"labels": map[string]any{"app": "keep-statefulset"}}}}},
	})
	stsRevision.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "StatefulSet", Name: "web", UID: "5678"}})
	return []*unstructured.Unstructured{vm, vmi, rs, pool, content, vmRevision, poolRevision, stsRevision,
		kubeVirtCRD("kubevirt.io", "VirtualMachine", "virtualmachines", "v1"),
		kubeVirtCRD("kubevirt.io", "VirtualMachineInstance", "virtualmachineinstances", "v1"),
		kubeVirtCRD("pool.kubevirt.io", "VirtualMachinePool", "virtualmachinepools", "v1alpha1"),
	}
}

func kubeVirtRuntime(t *testing.T) *Runtime {
	t.Helper()
	cs := fake.NewClientset()
	cs.Fake.Resources = kubetest.Resources(kubeVirtKinds)
	rt := NewRuntimeForTest(store.Cluster{ID: 1, Name: "test"}, cs, kubetest.NewDynamic(kubeVirtKinds, kubeVirtObjects()...))
	t.Cleanup(rt.Close)
	return rt
}

func leaksCloudInit(text string) bool {
	return strings.Contains(text, cloudInitSentinel) || strings.Contains(text, cloudInitSentinel64)
}

// The cloud-init data of every KubeVirt kind that embeds a VM spec, and the
// VM specs KubeVirt copies into ControllerRevisions, never reach a reader:
// not through the YAML views (by apiVersion, or by kind alone through the
// CRD lookup), not through a Helm release's manifest. What is not a
// credential stays visible.
func TestCloudInitIsRedactedOnEveryReadPath(t *testing.T) {
	rt := kubeVirtRuntime(t)
	ctx := context.Background()
	keepVolumes := []string{"keep-user-ref", "keep-network-ref", "fedora:keep", "rootdisk", "bytes, redacted"}
	for _, tc := range []struct {
		apiVersion, kind, name string
		byKind                 bool // also read by kind alone (CRD branch of objectByKind)
		keep                   []string
	}{
		{"kubevirt.io/v1", "VirtualMachine", "fedora", true, append([]string{"runStrategy", "team"}, keepVolumes...)},
		{"kubevirt.io/v1", "VirtualMachineInstance", "fedora", true, keepVolumes},
		{"kubevirt.io/v1", "VirtualMachineInstanceReplicaSet", "fleet", false, keepVolumes},
		{"pool.kubevirt.io/v1alpha1", "VirtualMachinePool", "pool", true, keepVolumes},
		{"snapshot.kubevirt.io/v1beta1", "VirtualMachineSnapshotContent", "snap", false, keepVolumes},
		{"apps/v1", "ControllerRevision", "revision-start-vm-1234-1", false, []string{"redacted", "revision"}},
		{"apps/v1", "ControllerRevision", "pool-1", false, []string{"redacted", "revision"}},
	} {
		reads := map[string]string{}
		text, err := rt.ObjectYAML(ctx, ObjectRef{APIVersion: tc.apiVersion, Kind: tc.kind, Namespace: "vms", Name: tc.name}, false)
		if err != nil {
			t.Fatalf("%s: ObjectYAML: %v", tc.kind, err)
		}
		reads["ObjectYAML apiVersion"] = text
		if tc.byKind {
			if reads["ObjectYAML kind"], err = rt.ObjectYAML(ctx, ObjectRef{Kind: tc.kind, Namespace: "vms", Name: tc.name}, true); err != nil {
				t.Fatalf("%s: ObjectYAML by kind: %v", tc.kind, err)
			}
			unstr, err := rt.GetCustomResourceByKind(ctx, tc.kind, "vms", tc.name)
			if err != nil {
				t.Fatal(err)
			}
			reads["GetCustomResourceByKind"] = asJSON(t, unstr.Object)
		}
		// The Helm manifest view: the object as a release would hold it.
		stored, err := rt.Dyn.Resource(kindGVR(t, tc.apiVersion, tc.kind)).Namespace("vms").Get(ctx, tc.name, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if !leaksCloudInit(asJSON(t, stored.Object)) {
			t.Fatalf("%s: the fixture holds no sentinel", tc.kind)
		}
		if !RedactManifestObject(stored.Object) {
			t.Fatalf("%s: RedactManifestObject did not take it for a credential kind", tc.kind)
		}
		reads["RedactManifestObject"] = asJSON(t, stored.Object)
		for path, got := range reads {
			if leaksCloudInit(got) {
				t.Errorf("%s %s leaks cloud-init data: %s", tc.kind, path, got)
			}
			for _, want := range tc.keep {
				if !strings.Contains(got, want) {
					t.Errorf("%s %s lacks %q: %s", tc.kind, path, want, got)
				}
			}
		}
		// A manifest built from what a reader saw cannot be applied back:
		// it would store the markers in place of the data.
		if _, err := ParseManifests([]byte(text)); err == nil {
			t.Errorf("%s: the redacted YAML can be applied back", tc.kind)
		}
	}

	// A ControllerRevision of anything but a KubeVirt object is not touched.
	text, err := rt.ObjectYAML(ctx, ObjectRef{APIVersion: "apps/v1", Kind: "ControllerRevision", Namespace: "vms", Name: "web-5d8f"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "keep-statefulset") || strings.Contains(text, "redacted") {
		t.Errorf("a StatefulSet's revision was redacted: %s", text)
	}
	other := map[string]any{"apiVersion": "apps/v1", "kind": "ControllerRevision", "metadata": map[string]any{"name": "x"}, "data": map[string]any{"a": "b"}}
	if RedactManifestObject(other) || other["data"] == redactedValue {
		t.Error("RedactManifestObject redacted a ControllerRevision without a KubeVirt owner")
	}
	// Any kind of any KubeVirt group counts as an owner; a lookalike group
	// does not.
	for apiVersion, want := range map[string]bool{
		"kubevirt.io/v1":                   true,
		"pool.kubevirt.io/v1alpha1":        true,
		"instancetype.kubevirt.io/v1beta1": true,
		"notkubevirt.io/v1":                false,
		"kubevirt.io.example.com/v1":       false,
		"apps/v1":                          false,
	} {
		rev := map[string]any{"apiVersion": "apps/v1", "kind": "ControllerRevision", "data": map[string]any{"a": "b"},
			"metadata": map[string]any{"name": "x", "ownerReferences": []any{map[string]any{"apiVersion": apiVersion, "kind": "Anything", "name": "o"}}}}
		if got := RedactManifestObject(rev); got != want || (rev["data"] == redactedValue) != want {
			t.Errorf("owner %s: redacted %v, want %v", apiVersion, got, want)
		}
	}
}

// kindGVR is the resource of kind in kubeVirtKinds.
func kindGVR(t *testing.T, apiVersion, kind string) schema.GroupVersionResource {
	t.Helper()
	for _, k := range kubeVirtKinds {
		if k.GVK.GroupVersion().String() == apiVersion && k.GVK.Kind == kind {
			return k.GVR()
		}
	}
	t.Fatalf("no kind %s %s", apiVersion, kind)
	return schema.GroupVersionResource{}
}

// An edit of a VM that leaves its volumes alone keeps the cloud-init data;
// one that changes the volumes list while it holds a marker is refused.
func TestEditVirtualMachineKeepsCloudInit(t *testing.T) {
	rt := kubeVirtRuntime(t)
	ctx := context.Background()
	ref := ObjectRef{APIVersion: "kubevirt.io/v1", Kind: "VirtualMachine", Namespace: "vms", Name: "fedora"}
	vm, err := rt.ResolveObject(context.Background(), ref.APIVersion, ref.Kind, ref.Namespace, ref.Name)
	if err != nil {
		t.Fatal(err)
	}
	original, err := rt.ObjectYAML(ctx, ref, true)
	if err != nil {
		t.Fatal(err)
	}
	halted := strings.Replace(original, "runStrategy: Always", "runStrategy: Halted", 1)
	if halted == original {
		t.Fatalf("unexpected YAML:\n%s", original)
	}
	if res, err := rt.EditObject(ctx, vm, []byte(original), []byte(halted), "", false); err != nil || res.Err != nil {
		t.Fatalf("run strategy edit = %+v, %v", res, err)
	}
	stored, err := rt.Dyn.Resource(vm.Resource).Namespace("vms").Get(ctx, "fedora", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	volumes, _, _ := unstructured.NestedSlice(stored.Object, "spec", "template", "spec", "volumes")
	if data, _, _ := unstructured.NestedString(volumes[0].(map[string]any), "cloudInitNoCloud", "userData"); !strings.Contains(data, cloudInitSentinel) {
		t.Fatalf("the edit changed the user data to %q", data)
	}

	// Adding a volume replaces the list, markers included.
	var edited map[string]any
	if err := yaml.Unmarshal([]byte(original), &edited); err != nil {
		t.Fatal(err)
	}
	spec := edited["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	spec["volumes"] = append(spec["volumes"].([]any), map[string]any{"name": "extra", "emptyDisk": map[string]any{"capacity": "1Gi"}})
	more, err := yaml.Marshal(edited)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rt.EditObject(ctx, vm, []byte(original), more, "", false)
	var ee *EditError
	if !errors.As(err, &ee) || !ee.Redacted || ee.Code != reasonEditCredential || !strings.HasPrefix(fmt.Sprint(ee.Params["field"]), "spec.template.spec.volumes[0].cloudInitNoCloud.") {
		t.Fatalf("a changed volumes list with a marker: %v", err)
	}
}

func TestHoldsCredentialsKubeVirt(t *testing.T) {
	for gr, want := range map[schema.GroupResource]bool{
		{Group: "kubevirt.io", Resource: "virtualmachines"}:                         true,
		{Group: "kubevirt.io", Resource: "virtualmachineinstances"}:                 true,
		{Group: "kubevirt.io", Resource: "virtualmachineinstancereplicasets"}:       true,
		{Group: "pool.kubevirt.io", Resource: "virtualmachinepools"}:                true,
		{Group: "snapshot.kubevirt.io", Resource: "virtualmachinesnapshotcontents"}: true,
		{Group: "apps", Resource: "controllerrevisions"}:                            true,
		{Group: "kubevirt.io", Resource: "virtualmachineinstancemigrations"}:        false,
		{Group: "subresources.kubevirt.io", Resource: "virtualmachineinstances"}:    false,
		{Group: "cdi.kubevirt.io", Resource: "datavolumes"}:                         false,
		{Group: "snapshot.kubevirt.io", Resource: "virtualmachinesnapshots"}:        false,
		{Group: "example.com", Resource: "virtualmachines"}:                         false,
		{Resource: "controllerrevisions"}:                                           false,
	} {
		if got := HoldsCredentials(gr); got != want {
			t.Errorf("HoldsCredentials(%v) = %v", gr, got)
		}
	}
}

func TestEmbeddedLastApplied(t *testing.T) {
	for _, tc := range []struct {
		version, kind string
		path          []string
	}{
		{"snapshot.kubevirt.io/v1beta1", "VirtualMachineSnapshotContent", []string{"spec", "source", "virtualMachine"}},
		{"pool.kubevirt.io/v1alpha1", "VirtualMachinePool", []string{"spec", "virtualMachineTemplate"}},
		{"kubevirt.io/v1", "VirtualMachine", []string{"spec", "template"}},
		{"kubevirt.io/v1", "VirtualMachineInstanceReplicaSet", []string{"spec", "template"}},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			obj := kubetest.Object(tc.version, tc.kind, "vms", "sample", map[string]any{})
			path := append(tc.path, "metadata", "annotations")
			if err := unstructured.SetNestedStringMap(obj.Object, map[string]string{lastAppliedAnnotation: cloudInitSentinel, "keep": "yes"}, path...); err != nil {
				t.Fatal(err)
			}
			RedactManifestObject(obj.Object)
			annotations, _, _ := unstructured.NestedStringMap(obj.Object, path...)
			if annotations[lastAppliedAnnotation] != redactedValue || annotations["keep"] != "yes" {
				t.Error("embedded annotation redaction failed")
			}
			annotations[lastAppliedAnnotation] = redactedValue
			if err := unstructured.SetNestedStringMap(obj.Object, annotations, path...); err != nil {
				t.Fatal(err)
			}
			ck, _ := credentialKindByKind(tc.version, tc.kind)
			if checkCredentialManifest(ck, obj) == nil {
				t.Error("apply accepted annotation marker")
			}
			if checkCredentialPatch(ck, Object{}, obj.Object) == nil {
				t.Error("edit accepted annotation marker")
			}
		})
	}
}

func TestCustomResourceColumnsRedactCloudInit(t *testing.T) {
	rt := kubeVirtRuntime(t)
	ctx := context.Background()
	crd := kubeVirtCRD("kubevirt.io", "VirtualMachine", "virtualmachines", "v1")
	version := crd.Object["spec"].(map[string]any)["versions"].([]any)[0].(map[string]any)
	version["additionalPrinterColumns"] = []any{
		map[string]any{"name": "Data", "type": "string", "jsonPath": ".spec.template.spec.volumes[0].cloudInitNoCloud.userData"},
		map[string]any{"name": "Strategy", "type": "string", "jsonPath": ".spec.runStrategy"},
	}
	if _, err := rt.Dyn.Resource(crdGVR).Update(ctx, crd, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	rows, _, err := rt.ListCustomResources(ctx, crd.GetName(), 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("list: %d rows, %v", len(rows), err)
	}
	if extra := rows[0].Extra; !IsRedacted(extra["Data"]) || extra["Strategy"] != "Always" {
		t.Errorf("unexpected columns: %v", extra)
	}
}

func TestOrphanedRevision(t *testing.T) {
	ck, _ := credentialKindByKind("apps/v1", "ControllerRevision")
	for _, tc := range []struct {
		name string
		data any
		want bool
	}{
		{"vm", map[string]any{"apiVersion": "kubevirt.io/v1", "kind": "VirtualMachine"}, true},
		{"pool", map[string]any{"apiVersion": "pool.kubevirt.io/v1alpha1", "kind": "VirtualMachinePool"}, true},
		{"nested", map[string]any{"templates": []any{vmTemplate()}}, true},
		{"daemonset", map[string]any{"apiVersion": "apps/v1", "kind": "DaemonSet", "spec": map[string]any{"volumes": []any{map[string]any{"emptyDir": map[string]any{}}}}}, false},
	} {
		obj := map[string]any{"apiVersion": "apps/v1", "kind": "ControllerRevision", "data": tc.data}
		if RedactManifestObject(obj) != tc.want || (obj["data"] == redactedValue) != tc.want {
			t.Errorf("%s: expected redaction %v", tc.name, tc.want)
		}
		if _, found := ck.placeholder(obj); found != tc.want {
			t.Errorf("%s: expected write refusal %v", tc.name, tc.want)
		}
	}
	patch := map[string]any{"data": map[string]any{"items": []any{map[string]any{"volumes": []any{
		map[string]any{"cloudInitConfigDrive": map[string]any{"networkDataBase64": redactedValue}},
	}}}}}
	if field, _ := ck.placeholder(patch); field != "data.items[0].volumes[0].cloudInitConfigDrive.networkDataBase64" {
		t.Errorf("missed nested marker, got %q", field)
	}
}
