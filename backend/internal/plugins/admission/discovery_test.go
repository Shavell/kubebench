package admission

import (
	"sort"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func groupVersion(gv string) metav1.GroupVersionForDiscovery {
	return metav1.GroupVersionForDiscovery{GroupVersion: gv}
}

func TestVersionsOf(t *testing.T) {
	t.Run("only the preferred version", func(t *testing.T) {
		g := metav1.APIGroup{PreferredVersion: groupVersion("kyverno.io/v1"), Versions: []metav1.GroupVersionForDiscovery{groupVersion("kyverno.io/v1")}}
		equal(t, "versions", versionsOf(g), []string{"kyverno.io/v1"})
	})
	t.Run("a preferred version listed after the others", func(t *testing.T) {
		g := metav1.APIGroup{PreferredVersion: groupVersion("kyverno.io/v1"), Versions: []metav1.GroupVersionForDiscovery{
			groupVersion("kyverno.io/v2beta1"), groupVersion("kyverno.io/v1"), groupVersion("kyverno.io/v2"),
		}}
		equal(t, "versions", versionsOf(g), []string{"kyverno.io/v1", "kyverno.io/v2beta1", "kyverno.io/v2"})
	})
}

func TestResourceInfoAPIVersion(t *testing.T) {
	equal(t, "apiVersion", constraintRes.info().apiVersion(), "constraints.gatekeeper.sh/v1beta1")
}

func TestCatalogGet(t *testing.T) {
	cat := catalog{{Group: groupKyverno, Resource: "policies"}: policyRes.info()}
	type result struct {
		Info resourceInfo
		OK   bool
	}
	get := func(group, resource string) result {
		info, ok := cat.get(group, resource)
		return result{info, ok}
	}
	t.Run("a served resource", func(t *testing.T) {
		equal(t, "get", get(groupKyverno, "policies"), result{policyRes.info(), true})
	})
	t.Run("a resource of another group", func(t *testing.T) {
		equal(t, "get", get(groupReports, "policies"), result{})
	})
}

func TestCatalogConstraints(t *testing.T) {
	other := res{groupConstraints, "v1beta1", "k8sallowedrepos", "K8sAllowedRepos", false}
	t.Run("two constraint kinds and other resources", func(t *testing.T) {
		cat := catalog{
			{Group: groupConstraints, Resource: constraintRes.resource}: constraintRes.info(),
			{Group: groupConstraints, Resource: other.resource}:         other.info(),
			{Group: groupTemplates, Resource: templateRes.resource}:     templateRes.info(),
		}
		got := cat.constraints()
		sort.Slice(got, func(i, j int) bool { return got[i].Kind < got[j].Kind })
		equal(t, "constraints", got, []resourceInfo{other.info(), constraintRes.info()})
	})
	t.Run("no constraint kinds", func(t *testing.T) {
		equal(t, "constraints", catalog{}.constraints(), nil)
	})
}

func TestDiscover(t *testing.T) {
	setup := func(resources ...*metav1.APIResourceList) *fake.Clientset {
		cs := fake.NewClientset()
		cs.Resources = resources
		return cs
	}
	type result struct {
		Catalog catalog
		Err     error
	}
	run := func(cs *fake.Clientset) result {
		cat, err := discover(cs.Discovery())
		return result{cat, err}
	}

	t.Run("resources of the plugin's groups and of others", func(t *testing.T) {
		cs := setup(
			&metav1.APIResourceList{GroupVersion: "kyverno.io/v1", APIResources: []metav1.APIResource{
				{Name: "clusterpolicies", Kind: "ClusterPolicy"}, {Name: "clusterpolicies/status", Kind: "ClusterPolicy"},
			}},
			&metav1.APIResourceList{GroupVersion: "apps/v1", APIResources: []metav1.APIResource{{Name: "deployments", Kind: "Deployment", Namespaced: true}}},
		)
		equal(t, "catalog", run(cs), result{Catalog: catalog{
			{Group: groupKyverno, Resource: "clusterpolicies"}: clusterPolRes.info(),
		}})
	})
	t.Run("a resource served at two versions", func(t *testing.T) {
		cs := setup(
			&metav1.APIResourceList{GroupVersion: "admissionregistration.k8s.io/v1", APIResources: []metav1.APIResource{{Name: "validatingadmissionpolicies", Kind: "ValidatingAdmissionPolicy"}}},
			&metav1.APIResourceList{GroupVersion: "admissionregistration.k8s.io/v1beta1", APIResources: []metav1.APIResource{
				{Name: "validatingadmissionpolicies", Kind: "ValidatingAdmissionPolicy"}, {Name: "mutatingadmissionpolicies", Kind: "MutatingAdmissionPolicy"},
			}},
		)
		equal(t, "catalog", run(cs), result{Catalog: catalog{
			{Group: groupNative, Resource: "validatingadmissionpolicies"}: vapRes.info(),
			{Group: groupNative, Resource: "mutatingadmissionpolicies"}:   mapRes.info(),
		}})
	})
	t.Run("a group version that is gone", func(t *testing.T) {
		cs := setup(&metav1.APIResourceList{GroupVersion: "kyverno.io/v1", APIResources: []metav1.APIResource{{Name: "clusterpolicies", Kind: "ClusterPolicy"}}})
		cs.PrependReactor("get", "resource", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewNotFound(schema.GroupResource{}, "kyverno.io/v1")
		})
		equal(t, "catalog", run(cs), result{Catalog: catalog{}})
	})
	t.Run("groups that cannot be read", func(t *testing.T) {
		cs := setup()
		cs.PrependReactor("get", "group", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, errConnection
		})
		equal(t, "catalog", run(cs), result{Err: errConnection})
	})
	t.Run("a group version that cannot be read", func(t *testing.T) {
		cs := setup(&metav1.APIResourceList{GroupVersion: "kyverno.io/v1", APIResources: []metav1.APIResource{{Name: "clusterpolicies", Kind: "ClusterPolicy"}}})
		cs.PrependReactor("get", "resource", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, errConnection
		})
		equal(t, "catalog", run(cs), result{Err: errConnection})
	})
}
