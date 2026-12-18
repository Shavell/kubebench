package kube

import (
	"fmt"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
)

// credentialKind is a kind other than Secret that holds credentials in
// its own fields: every read path redacts them the way it redacts Secret
// values, and no write may store a redaction marker in them.
type credentialKind struct {
	group, kind, resource string
	// fields are the paths of the credentials; "*" stands for every item
	// of a list.
	fields [][]string
}

// credentialKinds are OpenShift's and KubeVirt's.
//
// OpenShift: a Route's TLS private key (edge and re-encrypt termination),
// the inline webhook secrets of a BuildConfig's triggers, and the webhook
// secrets a Build repeats in the cause that triggered it (obfuscated by
// current OpenShift releases, redacted anyway).
//
// KubeVirt: the inline cloud-init data (user data and network data, plain
// or base64) of every kind that embeds a VirtualMachineInstance spec, which
// often holds passwords and SSH keys; references to Secrets stay visible.
// KubeVirt also keeps copies of specs in ControllerRevisions: a
// VirtualMachine owns its "revision-start-vm-…" revisions and the
// instancetype and preference revisions, and a VirtualMachinePool owns the
// revisions of its spec, VM template and cloud-init included. A field path
// cannot reach into their opaque data, so the whole of it is redacted in
// revisions identified by owner, embedded API group or inline volumes.
var credentialKinds = []credentialKind{
	{group: "route.openshift.io", kind: "Route", resource: "routes", fields: [][]string{{"spec", "tls", "key"}}},
	{group: "build.openshift.io", kind: "BuildConfig", resource: "buildconfigs",
		fields: listItemFields([]string{"spec", "triggers"}, "secret", "github", "generic", "gitlab", "bitbucket")},
	{group: "build.openshift.io", kind: "Build", resource: "builds",
		fields: listItemFields([]string{"spec", "triggeredBy"}, "secret", "githubWebHook", "genericWebHook", "gitlabWebHook", "bitbucketWebHook")},
	{group: "kubevirt.io", kind: "VirtualMachine", resource: "virtualmachines",
		fields: cloudInitFields("spec", "template", "spec", "volumes")},
	{group: "kubevirt.io", kind: "VirtualMachineInstance", resource: "virtualmachineinstances",
		fields: cloudInitFields("spec", "volumes")},
	{group: "kubevirt.io", kind: "VirtualMachineInstanceReplicaSet", resource: "virtualmachineinstancereplicasets",
		fields: cloudInitFields("spec", "template", "spec", "volumes")},
	{group: "pool.kubevirt.io", kind: "VirtualMachinePool", resource: "virtualmachinepools",
		fields: cloudInitFields("spec", "virtualMachineTemplate", "spec", "template", "spec", "volumes")},
	{group: "snapshot.kubevirt.io", kind: "VirtualMachineSnapshotContent", resource: "virtualmachinesnapshotcontents",
		fields: cloudInitFields("spec", "source", "virtualMachine", "spec", "template", "spec", "volumes")},
	{group: "apps", kind: "ControllerRevision", resource: "controllerrevisions",
		fields: [][]string{{"data"}}},
}

// cloudInitFields are the inline cloud-init data fields of every volume of
// the volumes list at path.
func cloudInitFields(path ...string) [][]string {
	var out [][]string
	for _, leaf := range []string{"userData", "userDataBase64", "networkData", "networkDataBase64"} {
		out = append(out, listItemFields(path, leaf, "cloudInitNoCloud", "cloudInitConfigDrive")...)
	}
	return out
}

// listItemFields is the field leaf of every item's members of the list
// at list, one path per member.
func listItemFields(list []string, leaf string, members ...string) [][]string {
	out := make([][]string, 0, len(members))
	for _, member := range members {
		path := append(append(append([]string{}, list...), "*"), member, leaf)
		out = append(out, path)
	}
	return out
}

// credentialKindOf is the credential kind of resource gr, if it is one.
func credentialKindOf(gr schema.GroupResource) (credentialKind, bool) {
	for _, ck := range credentialKinds {
		if ck.group == gr.Group && ck.resource == gr.Resource {
			return ck, true
		}
	}
	return credentialKind{}, false
}

// credentialKindByKind is the credential kind of a manifest's apiVersion
// and kind, if it is one.
func credentialKindByKind(apiVersion, kind string) (credentialKind, bool) {
	group := apiGroup(apiVersion)
	for _, ck := range credentialKinds {
		if ck.group == group && ck.kind == kind {
			return ck, true
		}
	}
	return credentialKind{}, false
}

// apiGroup is the group of apiVersion ("" for the core group).
func apiGroup(apiVersion string) string {
	if i := strings.IndexByte(apiVersion, '/'); i >= 0 {
		return apiVersion[:i]
	}
	return ""
}

func kubeVirtObject(value any) bool {
	m, _ := value.(map[string]any)
	apiVersion, _ := m["apiVersion"].(string)
	group := strings.ToLower(apiGroup(apiVersion))
	return group == "kubevirt.io" || strings.HasSuffix(group, ".kubevirt.io")
}

// Orphaning removes owner references. The revision may contain a typed
// object or just a patch with volumes below arbitrary maps and lists.
func (ck credentialKind) holds(obj map[string]any) bool {
	if ck.kind != "ControllerRevision" || kubeVirtObject(obj["data"]) {
		return true
	}
	meta, _ := obj["metadata"].(map[string]any)
	refs, _ := meta["ownerReferences"].([]any)
	for _, ref := range refs {
		if kubeVirtObject(ref) {
			return true
		}
	}
	return revisionField(obj["data"], "data", false) != ""
}

var revisionCloudInitFields = cloudInitFields("volumes")

// revisionField finds the first inline cloud-init field, optionally
// limiting the search to redaction markers in a write.
func revisionField(node any, name string, markersOnly bool) string {
	switch v := node.(type) {
	case map[string]any:
		if _, ok := v["volumes"].([]any); ok {
			for _, path := range revisionCloudInitFields {
				found := ""
				eachField(v, path, name, func(field string, parent map[string]any, key string) {
					value, _ := parent[key].(string)
					if found == "" && (!markersOnly || IsRedacted(value)) {
						found = field
					}
				})
				if found != "" {
					return found
				}
			}
		}
		for key, child := range v {
			if found := revisionField(child, name+"."+key, markersOnly); found != "" {
				return found
			}
		}
	case []any:
		for i, child := range v {
			if found := revisionField(child, name+"["+strconv.Itoa(i)+"]", markersOnly); found != "" {
				return found
			}
		}
	}
	return ""
}

// HoldsCredentials reports whether objects of resource gr can carry
// values that read paths redact, including sensitive ControllerRevisions.
func HoldsCredentials(gr schema.GroupResource) bool {
	if gr == (schema.GroupResource{Resource: "secrets"}) {
		return true
	}
	_, ok := credentialKindOf(gr)
	return ok
}

// redactObject redacts the values an object of resource gr must not show:
// a Secret's data, a credential kind's credential fields, and in both the
// last-applied annotation that repeats them.
func redactObject(gr schema.GroupResource, obj map[string]any) {
	if gr == (schema.GroupResource{Resource: "secrets"}) {
		redactSecret(obj)
		return
	}
	if ck, ok := credentialKindOf(gr); ok && ck.holds(obj) {
		ck.redact(obj)
	}
}

// RedactManifestObject redacts obj, an object of a manifest read outside
// the runtime's clients (a Helm release's), by its apiVersion and kind
// like every read path, and reports whether it is a kind that holds
// credentials.
func RedactManifestObject(obj map[string]any) bool {
	apiVersion, _ := obj["apiVersion"].(string)
	kind, _ := obj["kind"].(string)
	if apiVersion == "v1" && kind == "Secret" {
		redactSecret(obj)
		return true
	}
	ck, ok := credentialKindByKind(apiVersion, kind)
	if !ok || !ck.holds(obj) {
		return false
	}
	ck.redact(obj)
	return true
}

// CredentialKindNames are the kinds RedactManifestObject can redact.
func CredentialKindNames() []string {
	names := []string{"Secret"}
	for _, ck := range credentialKinds {
		names = append(names, ck.kind)
	}
	return names
}

// redact replaces the credential values in obj with byte-count markers
// and the last-applied annotation with redactedValue.
func (ck credentialKind) redact(obj map[string]any) {
	for _, field := range ck.fields {
		eachField(obj, field, "", func(_ string, parent map[string]any, key string) {
			if s, ok := parent[key].(string); ok {
				parent[key] = fmt.Sprintf("<%d bytes, redacted>", len(s))
			} else if parent[key] != nil {
				parent[key] = redactedValue
			}
		})
	}
	redactLastApplied(obj)
	eachEmbeddedLastApplied(obj, "", func(_ string, annotations map[string]any) {
		annotations[lastAppliedAnnotation] = redactedValue
	})
}

// placeholder is the first credential field of obj (e.g.
// "spec.triggers[0].github.secret") that holds a redaction marker.
func (ck credentialKind) placeholder(obj map[string]any) (string, bool) {
	found := ""
	for _, field := range ck.fields {
		eachField(obj, field, "", func(name string, parent map[string]any, key string) {
			if s, ok := parent[key].(string); ok && found == "" && IsRedacted(s) {
				found = name
			}
		})
		if found != "" {
			return found, true
		}
	}
	if ck.kind == "ControllerRevision" {
		if field := revisionField(obj["data"], "data", true); field != "" {
			return field, true
		}
	}
	eachEmbeddedLastApplied(obj, "", func(name string, annotations map[string]any) {
		if s, ok := annotations[lastAppliedAnnotation].(string); ok && found == "" && IsRedacted(s) {
			found = name
		}
	})
	return found, found != ""
}

// Embedded objects (including templates in lists) can carry their own
// copy of the applied manifest. The root annotation has separate write
// errors, so leave it to the caller.
func eachEmbeddedLastApplied(node any, name string, visit func(string, map[string]any)) {
	switch v := node.(type) {
	case map[string]any:
		if name != "" {
			meta, _ := v["metadata"].(map[string]any)
			annotations, _ := meta["annotations"].(map[string]any)
			if _, ok := annotations[lastAppliedAnnotation]; ok {
				visit(name+".metadata.annotations."+lastAppliedAnnotation, annotations)
			}
			name += "."
		}
		for key, child := range v {
			eachEmbeddedLastApplied(child, name+key, visit)
		}
	case []any:
		for i, child := range v {
			eachEmbeddedLastApplied(child, name+"["+strconv.Itoa(i)+"]", visit)
		}
	}
}

// eachField calls fn for every value present at path below node, with the
// field's dotted name, the map holding it and its key.
func eachField(node any, path []string, name string, fn func(name string, parent map[string]any, key string)) {
	if len(path) == 0 {
		return
	}
	if path[0] == "*" {
		items, _ := node.([]any)
		for i, item := range items {
			eachField(item, path[1:], name+"["+strconv.Itoa(i)+"]", fn)
		}
		return
	}
	m, ok := node.(map[string]any)
	if !ok {
		return
	}
	value, present := m[path[0]]
	if !present {
		return
	}
	child := path[0]
	if name != "" {
		child = name + "." + path[0]
	}
	if len(path) == 1 {
		fn(child, m, path[0])
		return
	}
	eachField(value, path[1:], child, fn)
}

// redactLastApplied replaces kubectl's last-applied annotation, which
// repeats every value of the manifest last applied.
func redactLastApplied(obj map[string]any) {
	meta, _ := obj["metadata"].(map[string]any)
	annotations, _ := meta["annotations"].(map[string]any)
	if _, found := annotations[lastAppliedAnnotation]; found {
		annotations[lastAppliedAnnotation] = redactedValue
	}
}
