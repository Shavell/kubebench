package kube

import "k8s.io/apimachinery/pkg/runtime/schema"

// ResourceType describes a browsable Kubernetes resource. The generic
// lister/getter handle any type registered here via the dynamic client,
// so adding a type is a one-line catalog entry (frontend + backend).
type ResourceType struct {
	Key        string // stable id used by the API (e.g. "configmaps")
	Kind       string // for YAML rendering / detail
	GVR        schema.GroupVersionResource
	Namespaced bool
}

func gvr(group, version, resource string) schema.GroupVersionResource {
	return schema.GroupVersionResource{Group: group, Version: version, Resource: resource}
}

// Catalog is the set of resource types the generic browser supports.
// Pods/Deployments/Services/Nodes/Namespaces keep their rich typed
// handlers; everything else flows through the generic path.
var Catalog = map[string]ResourceType{
	// Config
	"configmaps":                      {"configmaps", "ConfigMap", gvr("", "v1", "configmaps"), true},
	"secrets":                         {"secrets", "Secret", gvr("", "v1", "secrets"), true},
	"resourcequotas":                  {"resourcequotas", "ResourceQuota", gvr("", "v1", "resourcequotas"), true},
	"limitranges":                     {"limitranges", "LimitRange", gvr("", "v1", "limitranges"), true},
	"horizontalpodautoscalers":        {"horizontalpodautoscalers", "HorizontalPodAutoscaler", gvr("autoscaling", "v2", "horizontalpodautoscalers"), true},
	"poddisruptionbudgets":            {"poddisruptionbudgets", "PodDisruptionBudget", gvr("policy", "v1", "poddisruptionbudgets"), true},
	"priorityclasses":                 {"priorityclasses", "PriorityClass", gvr("scheduling.k8s.io", "v1", "priorityclasses"), false},
	"runtimeclasses":                  {"runtimeclasses", "RuntimeClass", gvr("node.k8s.io", "v1", "runtimeclasses"), false},
	"leases":                          {"leases", "Lease", gvr("coordination.k8s.io", "v1", "leases"), true},
	"mutatingwebhookconfigurations":   {"mutatingwebhookconfigurations", "MutatingWebhookConfiguration", gvr("admissionregistration.k8s.io", "v1", "mutatingwebhookconfigurations"), false},
	"validatingwebhookconfigurations": {"validatingwebhookconfigurations", "ValidatingWebhookConfiguration", gvr("admissionregistration.k8s.io", "v1", "validatingwebhookconfigurations"), false},
	"mutatingadmissionpolicies":       {"mutatingadmissionpolicies", "MutatingAdmissionPolicy", gvr("admissionregistration.k8s.io", "v1", "mutatingadmissionpolicies"), false},
	"mutatingadmissionpolicybindings": {"mutatingadmissionpolicybindings", "MutatingAdmissionPolicyBinding", gvr("admissionregistration.k8s.io", "v1", "mutatingadmissionpolicybindings"), false},
	// Workloads (beyond deployments)
	"statefulsets":           {"statefulsets", "StatefulSet", gvr("apps", "v1", "statefulsets"), true},
	"daemonsets":             {"daemonsets", "DaemonSet", gvr("apps", "v1", "daemonsets"), true},
	"replicasets":            {"replicasets", "ReplicaSet", gvr("apps", "v1", "replicasets"), true},
	"replicationcontrollers": {"replicationcontrollers", "ReplicationController", gvr("", "v1", "replicationcontrollers"), true},
	"jobs":                   {"jobs", "Job", gvr("batch", "v1", "jobs"), true},
	"cronjobs":               {"cronjobs", "CronJob", gvr("batch", "v1", "cronjobs"), true},
	// Network
	"ingresses":       {"ingresses", "Ingress", gvr("networking.k8s.io", "v1", "ingresses"), true},
	"ingressclasses":  {"ingressclasses", "IngressClass", gvr("networking.k8s.io", "v1", "ingressclasses"), false},
	"endpoints":       {"endpoints", "Endpoints", gvr("", "v1", "endpoints"), true},
	"endpointslices":  {"endpointslices", "EndpointSlice", gvr("discovery.k8s.io", "v1", "endpointslices"), true},
	"networkpolicies": {"networkpolicies", "NetworkPolicy", gvr("networking.k8s.io", "v1", "networkpolicies"), true},
	// Storage
	"persistentvolumeclaims":  {"persistentvolumeclaims", "PersistentVolumeClaim", gvr("", "v1", "persistentvolumeclaims"), true},
	"persistentvolumes":       {"persistentvolumes", "PersistentVolume", gvr("", "v1", "persistentvolumes"), false},
	"storageclasses":          {"storageclasses", "StorageClass", gvr("storage.k8s.io", "v1", "storageclasses"), false},
	"volumeattributesclasses": {"volumeattributesclasses", "VolumeAttributesClass", gvr("storage.k8s.io", "v1", "volumeattributesclasses"), false},
	// Dynamic resource allocation
	"deviceclasses":          {"deviceclasses", "DeviceClass", gvr("resource.k8s.io", "v1", "deviceclasses"), false},
	"resourceclaims":         {"resourceclaims", "ResourceClaim", gvr("resource.k8s.io", "v1", "resourceclaims"), true},
	"resourceclaimtemplates": {"resourceclaimtemplates", "ResourceClaimTemplate", gvr("resource.k8s.io", "v1", "resourceclaimtemplates"), true},
	"resourceslices":         {"resourceslices", "ResourceSlice", gvr("resource.k8s.io", "v1", "resourceslices"), false},
	// Access control
	"serviceaccounts":     {"serviceaccounts", "ServiceAccount", gvr("", "v1", "serviceaccounts"), true},
	"roles":               {"roles", "Role", gvr("rbac.authorization.k8s.io", "v1", "roles"), true},
	"rolebindings":        {"rolebindings", "RoleBinding", gvr("rbac.authorization.k8s.io", "v1", "rolebindings"), true},
	"clusterroles":        {"clusterroles", "ClusterRole", gvr("rbac.authorization.k8s.io", "v1", "clusterroles"), false},
	"clusterrolebindings": {"clusterrolebindings", "ClusterRoleBinding", gvr("rbac.authorization.k8s.io", "v1", "clusterrolebindings"), false},
	// Cluster
	"events": {"events", "Event", gvr("", "v1", "events"), true},
	// OpenShift (§7.15): listed only where served (see OptionalResources).
	"routes":                     {"routes", "Route", gvr("route.openshift.io", "v1", "routes"), true},
	"projects":                   {"projects", "Project", gvr("project.openshift.io", "v1", "projects"), false},
	"securitycontextconstraints": {"securitycontextconstraints", "SecurityContextConstraints", gvr("security.openshift.io", "v1", "securitycontextconstraints"), false},
	"deploymentconfigs":          {"deploymentconfigs", "DeploymentConfig", gvr("apps.openshift.io", "v1", "deploymentconfigs"), true},
	"buildconfigs":               {"buildconfigs", "BuildConfig", gvr("build.openshift.io", "v1", "buildconfigs"), true},
	"builds":                     {"builds", "Build", gvr("build.openshift.io", "v1", "builds"), true},
	"imagestreams":               {"imagestreams", "ImageStream", gvr("image.openshift.io", "v1", "imagestreams"), true},
	"imagestreamtags":            {"imagestreamtags", "ImageStreamTag", gvr("image.openshift.io", "v1", "imagestreamtags"), true},
}

// draVersions are the versions of resource.k8s.io whose objects the
// catalog lists (v1 since Kubernetes 1.34, v1beta2 since 1.33, v1beta1
// since 1.32), newest first.
var draVersions = []string{"v1", "v1beta2", "v1beta1"}

// catalogVersions are the catalog types whose API version depends on the
// Kubernetes release, with the versions they are read at, newest first:
// the first one the cluster serves is used (CatalogResource). Their
// Catalog entry names the newest. A cluster that serves none of them
// answers lists with capability_unavailable rather than an empty list.
var catalogVersions = map[string][]string{
	"mutatingadmissionpolicies":       {"v1", "v1beta1", "v1alpha1"},
	"mutatingadmissionpolicybindings": {"v1", "v1beta1", "v1alpha1"},
	"volumeattributesclasses":         {"v1", "v1beta1", "v1alpha1"},
	"deviceclasses":                   draVersions,
	"resourceclaims":                  draVersions,
	"resourceclaimtemplates":          draVersions,
	"resourceslices":                  draVersions,
}

// catalogByKind resolves a Kind (used by /api/yaml) to its ResourceType.
var catalogByKind = func() map[string]ResourceType {
	m := make(map[string]ResourceType, len(Catalog))
	for _, rt := range Catalog {
		m[rt.Kind] = rt
	}
	return m
}()
