package kube

import (
	"context"
	"os"
	"strings"

	authv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	"kubebench/internal/store"
)

// Namespace-scoped credentials (docs/design-v0.5.md §7.16). A credential
// that may only use some namespaces (a tenant ServiceAccount bound to
// "edit" in one namespace) cannot list namespaces or use anything
// cluster-wide. The capability probe then looks at a bounded set of
// namespaces instead: the cluster's allowed namespaces (an admin setting),
// else the ones KubeBench can tell from the credential itself.

// MaxProbeNamespaces bounds the namespaces the capability probe checks one
// by one, and so the allowed namespaces an admin can set.
const MaxProbeNamespaces = 20

// inClusterNamespaceFile holds the namespace of KubeBench's own
// ServiceAccount when it runs in the cluster; a variable for tests.
var inClusterNamespaceFile = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"

// ContextNamespace is the namespace the kubeconfig context of a cluster
// sets (as kubectl would use it), "" when it sets none or the cluster has
// no kubeconfig.
func ContextNamespace(c *store.Cluster) string {
	if c.Source != store.SourceKubeconfig || c.Kubeconfig == "" {
		return ""
	}
	kc, err := clientcmd.Load([]byte(c.Kubeconfig))
	if err != nil {
		return ""
	}
	name := c.Context
	if name == "" {
		name = kc.CurrentContext
	}
	if ctx, ok := kc.Contexts[name]; ok {
		return ctx.Namespace
	}
	return ""
}

// detectedNamespaces are the namespaces the credential evidently belongs
// to: the kubeconfig context's namespace, or KubeBench's own namespace when
// it runs in the cluster with its ServiceAccount.
func detectedNamespaces(c *store.Cluster) []string {
	if ns := ContextNamespace(c); ns != "" {
		return []string{ns}
	}
	if c.Source == store.SourceInCluster {
		if data, err := os.ReadFile(inClusterNamespaceFile); err == nil {
			if ns := strings.TrimSpace(string(data)); ns != "" {
				return []string{ns}
			}
		}
	}
	return nil
}

// candidateNamespaces are the namespaces the UI offers when the credential
// cannot list them: the allowed namespaces when set, else the detected
// ones; at most MaxProbeNamespaces, never nil.
func candidateNamespaces(c *store.Cluster) []string {
	names := c.Namespaces()
	if len(names) == 0 {
		names = detectedNamespaces(c)
	}
	if names == nil {
		names = []string{}
	}
	if len(names) > MaxProbeNamespaces {
		names = names[:MaxProbeNamespaces]
	}
	return names
}

// probeNamespaces fills the namespace part of caps: whether the credential
// may list namespaces, the namespaces to offer without that, the default
// namespace, and, for exec and Helm when they are not allowed cluster-wide,
// the namespaces where they are. helmClusterWide is the result of the
// cluster-wide Helm probe. It returns the capabilities it could not check
// (see probeKey): those stay false.
func probeNamespaces(ctx context.Context, cs kubernetes.Interface, c *store.Cluster, helmClusterWide bool, caps *Capabilities) (incomplete []string) {
	_, err := cs.CoreV1().Namespaces().List(ctx, metav1.ListOptions{Limit: 1})
	caps.ListNamespaces = err == nil
	if err != nil && !refused(err) {
		incomplete = append(incomplete, probeListNamespaces)
	}
	caps.Namespaces = candidateNamespaces(c)
	caps.DefaultNamespace = ContextNamespace(c)
	if caps.DefaultNamespace == "" && !caps.ListNamespaces && len(caps.Namespaces) > 0 {
		caps.DefaultNamespace = caps.Namespaces[0]
	}
	// The namespaces worth checking one by one: those the UI offers, plus
	// the default namespace (when the admin's list leaves it out).
	probe := caps.Namespaces
	if caps.DefaultNamespace != "" && !contains(probe, caps.DefaultNamespace) && len(probe) < MaxProbeNamespaces {
		probe = append(append([]string{}, probe...), caps.DefaultNamespace)
	}

	exec := authv1.ResourceAttributes{Verb: "create", Resource: "pods", Subresource: "exec"}
	if ok, err := allowed(ctx, cs, exec, ""); ok {
		caps.Exec = true
	} else {
		names, nsErr := allowedIn(ctx, cs, exec, probe)
		if len(names) > 0 {
			caps.Exec, caps.ExecNamespaces = true, names
		}
		if err != nil || nsErr != nil {
			incomplete = append(incomplete, probeExec)
		}
	}
	// Helm keeps releases in Secrets labelled owner=helm.
	if helmClusterWide {
		caps.Helm = true
	} else {
		names, err := allowedIn(ctx, cs, authv1.ResourceAttributes{Verb: "list", Resource: "secrets"}, probe)
		if len(names) > 0 {
			caps.Helm, caps.HelmNamespaces = true, names
		}
		if err != nil {
			incomplete = append(incomplete, probeHelm)
		}
	}
	return incomplete
}

// allowedIn returns the namespaces of names in which the credential may
// do what attrs describe, and the first error of a check that failed
// (the namespace then counts as not allowed).
func allowedIn(ctx context.Context, cs kubernetes.Interface, attrs authv1.ResourceAttributes, names []string) ([]string, error) {
	var out []string
	var first error
	for _, ns := range names {
		ok, err := allowed(ctx, cs, attrs, ns)
		if ok {
			out = append(out, ns)
		} else if err != nil && first == nil {
			first = err
		}
	}
	return out, first
}

// allowed asks the API server (SelfSubjectAccessReview) whether the
// credential may do what attrs describe in namespace ("" = in all
// namespaces, or cluster-wide for cluster-scoped resources). Only an
// answer counts as a refusal (also a 403 to the review itself); a review
// that failed otherwise (the network, a 5xx, a timeout, a 401) is an
// error: the probe could not tell.
func allowed(ctx context.Context, cs kubernetes.Interface, attrs authv1.ResourceAttributes, namespace string) (bool, error) {
	ok, err := review(ctx, cs, attrs, namespace)
	if err != nil && refused(err) {
		return false, nil
	}
	return ok, err
}

// refused reports a probe request the cluster answered with no (403),
// unlike one that failed and may succeed when retried.
func refused(err error) bool { return apierrors.IsForbidden(err) }

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
