package kube

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	authv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/kube/kubetest"
	"kubebench/internal/reason"
	"kubebench/internal/store"
)

// impersonator is a fake stored credential: its SelfSubjectAccessReviews
// allow impersonating the users, groups and extra values listed (a "*"
// entry allows all), each in its API group as Kubernetes names it, and it
// records how many reviews it answered.
type impersonator struct {
	mu      sync.Mutex
	users   []string
	groups  []string
	extras  []string
	reviews int
}

func (im *impersonator) react(action k8stesting.Action) (bool, runtime.Object, error) {
	review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview)
	attrs := review.Spec.ResourceAttributes
	im.mu.Lock()
	defer im.mu.Unlock()
	im.reviews++
	var list []string
	switch {
	case attrs.Resource == "users" && attrs.Group == "":
		list = im.users
	case attrs.Resource == "groups" && attrs.Group == "":
		list = im.groups
	case attrs.Resource == "userextras" && attrs.Group == "authentication.k8s.io":
		list = im.extras
	}
	review.Status.Allowed = attrs.Verb == "impersonate" &&
		(slices.Contains(list, "*") || (attrs.Name != "" && slices.Contains(list, attrs.Name)))
	return true, review, nil
}

func (im *impersonator) count() int {
	im.mu.Lock()
	defer im.mu.Unlock()
	return im.reviews
}

// impersonatingRuntime is a test runtime with impersonation settings,
// whose views get one fake clientset per impersonated user; the user's
// fake answers access reviews with allow(namespace, resource).
func impersonatingRuntime(t *testing.T, settings store.Impersonation, im *impersonator,
	allow func(user string, attrs *authv1.ResourceAttributes) bool) (*Runtime, func(user string) *fake.Clientset) {
	t.Helper()
	base := fake.NewClientset()
	base.PrependReactor("create", "selfsubjectaccessreviews", im.react)
	rt := NewRuntimeForTest(store.Cluster{ID: 1, Name: "prod", Impersonation: settings}, base,
		dynamicfake.NewSimpleDynamicClient(runtime.NewScheme()))
	var mu sync.Mutex
	clients := map[string]*fake.Clientset{}
	rt.SetViewClientsForTest(func(config *rest.Config) (kubernetes.Interface, dynamic.Interface) {
		user := config.Impersonate.UserName
		cs := fake.NewClientset()
		cs.PrependReactor("create", "selfsubjectaccessreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
			review := action.(k8stesting.CreateAction).GetObject().(*authv1.SelfSubjectAccessReview)
			review.Status.Allowed = allow != nil && allow(user, review.Spec.ResourceAttributes)
			return true, review, nil
		})
		cs.PrependReactor("list", "*", func(action k8stesting.Action) (bool, runtime.Object, error) {
			attrs := &authv1.ResourceAttributes{Verb: "list", Resource: action.GetResource().Resource, Namespace: action.GetNamespace()}
			if allow != nil && allow(user, attrs) {
				return false, nil, nil
			}
			return true, nil, apierrors.NewForbidden(action.GetResource().GroupResource(), "", fmt.Errorf("denied"))
		})
		mu.Lock()
		clients[user] = cs
		mu.Unlock()
		return cs, dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
			{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}: "CustomResourceDefinitionList",
		})
	})
	return rt, func(user string) *fake.Clientset {
		mu.Lock()
		defer mu.Unlock()
		return clients[user]
	}
}

var (
	alice = Subject{Username: "alice", Source: store.UserSourceLocal, Role: "operator"}
	bob   = Subject{Username: "bob", Source: store.UserSourceLocal, Role: "operator"}
	// impersonating turns impersonation on with the default user prefix.
	impersonating = store.Impersonation{Enabled: true, UserPrefix: "kubebench:"}
	// listPodsInTeamA is the access check most tests ask.
	listPodsInTeamA = AccessCheck{Verb: "list", Resource: "pods", Namespace: "team-a"}
)

// allowAliceToListTeamA lets kubebench:alice list in team-a, and nothing else.
func allowAliceToListTeamA(user string, attrs *authv1.ResourceAttributes) bool {
	return user == "kubebench:alice" && attrs.Verb == "list" && attrs.Namespace == "team-a"
}

// forUser is ForUser that fails the test on an error.
func forUser(t *testing.T, rt *Runtime, s Subject) *Runtime {
	t.Helper()
	view, _, err := rt.ForUser(context.Background(), s)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

// reviews counts the access reviews cs answered.
func reviews(cs *fake.Clientset) int {
	n := 0
	for _, a := range cs.Actions() {
		if a.GetResource().Resource == "selfsubjectaccessreviews" {
			n++
		}
	}
	return n
}

func TestAccessDenied(t *testing.T) {
	forbidden := func(group, resource, name, message string) error {
		return &apierrors.StatusError{ErrStatus: metav1.Status{
			Status: metav1.StatusFailure, Code: 403, Reason: metav1.StatusReasonForbidden, Message: message,
			Details: &metav1.StatusDetails{Group: group, Kind: resource, Name: name},
		}}
	}
	for _, tc := range []struct {
		name string
		q    AccessCheck
		want error
	}{
		{"a namespaced resource", AccessCheck{Verb: "list", Resource: "pods", Namespace: "team-a"},
			forbidden("", "pods", "", `pods is forbidden: User "kubebench:bob" cannot list resource "pods" in API group "" in the namespace "team-a"`)},
		{"a cluster-scoped resource", AccessCheck{Verb: "list", Resource: "nodes"},
			forbidden("", "nodes", "", `nodes is forbidden: User "kubebench:bob" cannot list resource "nodes" in API group "" at the cluster scope`)},
		{"a subresource", AccessCheck{Verb: "create", Resource: "pods", Subresource: "exec", Namespace: "team-a"},
			forbidden("", "pods/exec", "", `pods/exec is forbidden: User "kubebench:bob" cannot create resource "pods/exec" in API group "" in the namespace "team-a"`)},
		{"an API group", AccessCheck{Verb: "get", Group: "metrics.k8s.io", Resource: "nodes"},
			forbidden("metrics.k8s.io", "nodes", "", `nodes.metrics.k8s.io is forbidden: User "kubebench:bob" cannot get resource "nodes" in API group "metrics.k8s.io" at the cluster scope`)},
		{"a named object", AccessCheck{Verb: "delete", Group: "apps", Resource: "deployments", Namespace: "team-a", Name: "web"},
			forbidden("apps", "deployments", "web", `deployments.apps "web" is forbidden: User "kubebench:bob" cannot delete resource "deployments" in API group "apps" in the namespace "team-a"`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := accessDenied("kubebench:bob", tc.q); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("accessDenied = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestForUser(t *testing.T) {
	ctx := context.Background()

	t.Run("impersonation off: the runtime itself, without asking the cluster", func(t *testing.T) {
		im := &impersonator{users: []string{"*"}}
		rt, _ := impersonatingRuntime(t, store.Impersonation{UserPrefix: "kubebench:"}, im, nil)
		view, id, err := rt.ForUser(ctx, alice)
		if view != rt || id != nil || err != nil {
			t.Fatalf("ForUser = %p (runtime %p), %+v, %v", view, rt, id, err)
		}
		if im.count() != 0 {
			t.Fatalf("%d access reviews, want none", im.count())
		}
	})

	t.Run("a view asked for a user: the view itself", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, nil)
		view := forUser(t, rt, alice)
		again, id, err := view.ForUser(ctx, bob)
		if again != view || id != view.Identity() || err != nil {
			t.Fatalf("ForUser on a view = %p (view %p), %+v, %v", again, view, id, err)
		}
	})

	t.Run("a reserved user: refused without asking the cluster", func(t *testing.T) {
		im := &impersonator{users: []string{"*"}}
		rt, _ := impersonatingRuntime(t, store.Impersonation{Enabled: true}, im, nil)
		view, id, err := rt.ForUser(ctx, Subject{Username: "system:admin", Source: store.UserSourceOIDC})
		want := reason.New(reasonImpersonationReserved, reason.Params{"user": "system:admin"})
		if view != nil || id != nil || !reflect.DeepEqual(err, want) {
			t.Fatalf("ForUser = %v, %+v, %#v; want %#v", view, id, err, want)
		}
		if im.count() != 0 {
			t.Fatalf("%d access reviews, want none", im.count())
		}
	})

	t.Run("a permitted user: a view impersonating them", func(t *testing.T) {
		settings := store.Impersonation{Enabled: true, UserPrefix: "kubebench:", RoleGroup: true, SourceExtra: true}
		rt, _ := impersonatingRuntime(t, settings, &impersonator{users: []string{"*"}, groups: []string{"*"}, extras: []string{"*"}}, nil)
		view, id, err := rt.ForUser(ctx, alice)
		if err != nil {
			t.Fatal(err)
		}
		extra := map[string][]string{SourceExtraKey: {"local"}}
		wantID := &Identity{User: "kubebench:alice", Groups: []string{"kubebench:role:operator"}, Extra: extra}
		if !reflect.DeepEqual(id, wantID) || view.Identity() != id {
			t.Fatalf("identity = %+v, view's %+v; want %+v", id, view.Identity(), wantID)
		}
		wantConfig := rest.ImpersonationConfig{UserName: "kubebench:alice", Groups: []string{"kubebench:role:operator"}, Extra: extra}
		if !reflect.DeepEqual(view.Config.Impersonate, wantConfig) {
			t.Fatalf("view's impersonation = %+v, want %+v", view.Config.Impersonate, wantConfig)
		}
		if !reflect.DeepEqual(rt.Config.Impersonate, rest.ImpersonationConfig{}) {
			t.Fatalf("the stored credential's impersonation = %+v, want none", rt.Config.Impersonate)
		}
	})

	t.Run("the same identity again: the same view", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, nil)
		if first, again := forUser(t, rt, alice), forUser(t, rt, alice); again != first {
			t.Fatal("the same identity got a second view")
		}
	})

	t.Run("another role with the role group: another view", func(t *testing.T) {
		settings := store.Impersonation{Enabled: true, UserPrefix: "kubebench:", RoleGroup: true}
		rt, _ := impersonatingRuntime(t, settings, &impersonator{users: []string{"*"}, groups: []string{"*"}}, nil)
		viewer := alice
		viewer.Role = "viewer"
		if forUser(t, rt, alice) == forUser(t, rt, viewer) {
			t.Fatal("two roles share a view")
		}
	})

	t.Run("another user: another view with clients of its own", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, nil)
		a, b := forUser(t, rt, alice), forUser(t, rt, bob)
		if a == b || a.CS == b.CS {
			t.Fatal("two users share a view or its clients")
		}
	})

	t.Run("a view shares the runtime's background state", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, nil)
		view := forUser(t, rt, alice)
		if view.Watch() != rt.Watch() || view.Sampler != rt.Sampler {
			t.Fatal("the view has a watch hub or sampler of its own")
		}
	})

	t.Run("a user the credential may not impersonate: refused, with the identity", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"kubebench:alice"}}, nil)
		view, id, err := rt.ForUser(ctx, bob)
		want := reason.New(reasonImpersonationDenied, reason.Params{"cluster": "prod", "name": "kubebench:bob", "resource": "users"})
		if view != nil || !reflect.DeepEqual(id, &Identity{User: "kubebench:bob"}) || !reflect.DeepEqual(err, want) {
			t.Fatalf("ForUser = %v, %+v, %#v; want %#v", view, id, err, want)
		}
	})

	t.Run("a group the credential may not impersonate: refused", func(t *testing.T) {
		settings := store.Impersonation{Enabled: true, GroupPrefix: "oidc:"}
		rt, _ := impersonatingRuntime(t, settings, &impersonator{users: []string{"*"}, groups: []string{"oidc:dev"}}, nil)
		_, _, err := rt.ForUser(ctx, Subject{Username: "carol", Source: store.UserSourceOIDC, Groups: []string{"dev", "ops"}})
		want := reason.New(reasonImpersonationDenied, reason.Params{"cluster": "prod", "name": "oidc:ops", "resource": "groups"})
		if !reflect.DeepEqual(err, want) {
			t.Fatalf("ForUser error = %#v, want %#v", err, want)
		}
	})

	t.Run("groups each permitted by name: a view", func(t *testing.T) {
		settings := store.Impersonation{Enabled: true, GroupPrefix: "oidc:"}
		rt, _ := impersonatingRuntime(t, settings, &impersonator{users: []string{"*"}, groups: []string{"oidc:dev", "oidc:ops"}}, nil)
		if _, _, err := rt.ForUser(ctx, Subject{Username: "carol", Source: store.UserSourceOIDC, Groups: []string{"dev", "ops"}}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("groups permitted by a wildcard: one review for all of them", func(t *testing.T) {
		im := &impersonator{users: []string{"*"}, groups: []string{"*"}}
		rt, _ := impersonatingRuntime(t, store.Impersonation{Enabled: true}, im, nil)
		if _, _, err := rt.ForUser(ctx, Subject{Username: "carol", Source: store.UserSourceOIDC, Groups: []string{"a", "b", "c"}}); err != nil {
			t.Fatal(err)
		}
		if im.count() != 2 { // the user and the wildcard
			t.Fatalf("%d access reviews, want 2", im.count())
		}
	})

	t.Run("an extra value the credential may not impersonate: refused", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, store.Impersonation{Enabled: true, SourceExtra: true}, &impersonator{users: []string{"*"}}, nil)
		_, _, err := rt.ForUser(ctx, alice)
		want := reason.New(reasonImpersonationDenied, reason.Params{"cluster": "prod", "name": "local", "resource": "userextras/" + SourceExtraKey})
		if !reflect.DeepEqual(err, want) {
			t.Fatalf("ForUser error = %#v, want %#v", err, want)
		}
	})

	t.Run("an extra value permitted by name: a view", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, store.Impersonation{Enabled: true, SourceExtra: true},
			&impersonator{users: []string{"*"}, extras: []string{"local"}}, nil)
		if _, _, err := rt.ForUser(ctx, alice); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("extra values permitted by a wildcard: one review for all of them", func(t *testing.T) {
		im := &impersonator{users: []string{"*"}, extras: []string{"*"}}
		rt, _ := impersonatingRuntime(t, store.Impersonation{Enabled: true, SourceExtra: true}, im, nil)
		if _, _, err := rt.ForUser(ctx, alice); err != nil {
			t.Fatal(err)
		}
		if im.count() != 2 { // the user and the wildcard
			t.Fatalf("%d access reviews, want 2", im.count())
		}
	})

	t.Run("a refusal asked again: remembered, no review per request", func(t *testing.T) {
		im := &impersonator{}
		rt, _ := impersonatingRuntime(t, impersonating, im, nil)
		_, _, first := rt.ForUser(ctx, bob)
		before := im.count()
		_, _, again := rt.ForUser(ctx, bob)
		if again != first || im.count() != before {
			t.Fatalf("second refusal %v after %d more reviews; want the first refusal, no review", again, im.count()-before)
		}
	})

	t.Run("the permission check fails: refused with the cause, no view built", func(t *testing.T) {
		down := apierrors.NewServiceUnavailable("etcd is down")
		base := fake.NewClientset()
		base.PrependReactor("create", "selfsubjectaccessreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, down
		})
		rt := NewRuntimeForTest(store.Cluster{ID: 1, Name: "prod", Impersonation: impersonating}, base,
			dynamicfake.NewSimpleDynamicClient(runtime.NewScheme()))
		rt.SetViewClientsForTest(func(*rest.Config) (kubernetes.Interface, dynamic.Interface) {
			t.Error("built a view without the permission check")
			return nil, nil
		})
		view, id, err := rt.ForUser(ctx, alice)
		want := reason.Wrap(down, reasonImpersonationCheck, reason.Params{"cluster": "prod", "user": "kubebench:alice", "detail": "etcd is down"})
		if view != nil || !reflect.DeepEqual(id, &Identity{User: "kubebench:alice"}) || !reflect.DeepEqual(err, want) {
			t.Fatalf("ForUser = %v, %+v, %#v; want %#v", view, id, err, want)
		}
	})

	t.Run("a runtime without a client factory: refused", func(t *testing.T) {
		base := fake.NewClientset()
		base.PrependReactor("create", "selfsubjectaccessreviews", (&impersonator{users: []string{"*"}}).react)
		rt := NewRuntimeForTest(store.Cluster{ID: 1, Name: "prod", Impersonation: impersonating}, base,
			dynamicfake.NewSimpleDynamicClient(runtime.NewScheme()))
		_, _, err := rt.ForUser(ctx, alice)
		if err == nil || err.Error() != "cluster prod: no client factory for impersonation" {
			t.Fatalf("ForUser error = %v", err)
		}
	})
}

func TestCloseView(t *testing.T) {
	t.Run("closing a view leaves the runtime running", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, nil)
		forUser(t, rt, alice).Close()
		select {
		case <-rt.stop:
			t.Fatal("closing a view closed the runtime")
		default:
		}
	})
}

func TestIdentityKeyOfRuntime(t *testing.T) {
	rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, nil)

	t.Run("the stored credential", func(t *testing.T) {
		if key := rt.IdentityKey(); key != "" {
			t.Fatalf("IdentityKey = %q, want empty", key)
		}
	})

	t.Run("a view", func(t *testing.T) {
		if key := forUser(t, rt, alice).IdentityKey(); key != "kubebench:alice" {
			t.Fatalf("IdentityKey = %q, want kubebench:alice", key)
		}
	})
}

func TestAllowed(t *testing.T) {
	ctx := context.Background()

	t.Run("the stored credential: allowed without asking", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{}, nil)
		ok, err := rt.Allowed(ctx, AccessCheck{Verb: "delete", Resource: "pods"})
		if !ok || err != nil || reviews(rt.CS.(*fake.Clientset)) != 0 {
			t.Fatalf("Allowed = %v, %v after %d reviews; want true without asking", ok, err, reviews(rt.CS.(*fake.Clientset)))
		}
	})

	t.Run("a view whose user may: allowed", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, allowAliceToListTeamA)
		if ok, err := forUser(t, rt, alice).Allowed(ctx, listPodsInTeamA); !ok || err != nil {
			t.Fatalf("Allowed = %v, %v; want true", ok, err)
		}
	})

	t.Run("a view whose user may not: refused", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, allowAliceToListTeamA)
		if ok, err := forUser(t, rt, bob).Allowed(ctx, listPodsInTeamA); ok || err != nil {
			t.Fatalf("Allowed = %v, %v; want false", ok, err)
		}
	})

	t.Run("another user's answer: their own", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, allowAliceToListTeamA)
		if ok, err := forUser(t, rt, alice).Allowed(ctx, listPodsInTeamA); !ok || err != nil {
			t.Fatalf("alice: %v, %v", ok, err)
		}
		if ok, _ := forUser(t, rt, bob).Allowed(ctx, listPodsInTeamA); ok {
			t.Fatal("bob got alice's answer")
		}
	})

	t.Run("the same check again: answered from the cache, no second review", func(t *testing.T) {
		rt, clients := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, allowAliceToListTeamA)
		view := forUser(t, rt, alice)
		if err := view.WaitProbed(ctx); err != nil { // the probe asks reviews too
			t.Fatal(err)
		}
		_, _ = view.Allowed(ctx, listPodsInTeamA)
		before := reviews(clients("kubebench:alice"))
		ok, err := view.Allowed(ctx, listPodsInTeamA)
		if !ok || err != nil || reviews(clients("kubebench:alice")) != before {
			t.Fatalf("Allowed = %v, %v after %d more reviews; want the cached true", ok, err, reviews(clients("kubebench:alice"))-before)
		}
	})

	t.Run("the review fails: its error, not cached", func(t *testing.T) {
		rt, clients := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, allowAliceToListTeamA)
		view := forUser(t, rt, alice)
		if err := view.WaitProbed(ctx); err != nil {
			t.Fatal(err)
		}
		down := apierrors.NewServiceUnavailable("etcd is down")
		failing := true
		clients("kubebench:alice").PrependReactor("create", "selfsubjectaccessreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
			if failing {
				return true, nil, down
			}
			return false, nil, nil
		})
		if ok, err := view.Allowed(ctx, listPodsInTeamA); ok || !reflect.DeepEqual(err, error(down)) {
			t.Fatalf("Allowed = %v, %v; want the review's error", ok, err)
		}
		failing = false
		if ok, err := view.Allowed(ctx, listPodsInTeamA); !ok || err != nil {
			t.Fatalf("Allowed after the failure = %v, %v; want it asked again", ok, err)
		}
	})
}

func TestRequire(t *testing.T) {
	ctx := context.Background()

	t.Run("allowed: no error", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, allowAliceToListTeamA)
		if err := forUser(t, rt, alice).Require(ctx, listPodsInTeamA); err != nil {
			t.Fatalf("Require = %v, want nil", err)
		}
	})

	t.Run("refused: the user's 403", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, allowAliceToListTeamA)
		err := forUser(t, rt, bob).Require(ctx, listPodsInTeamA)
		if want := accessDenied("kubebench:bob", listPodsInTeamA); !reflect.DeepEqual(err, want) {
			t.Fatalf("Require = %v, want %v", err, want)
		}
	})

	t.Run("the review fails: its error", func(t *testing.T) {
		rt, clients := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, nil)
		view := forUser(t, rt, alice)
		if err := view.WaitProbed(ctx); err != nil {
			t.Fatal(err)
		}
		down := apierrors.NewServiceUnavailable("etcd is down")
		clients("kubebench:alice").PrependReactor("create", "selfsubjectaccessreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, down
		})
		if err := view.Require(ctx, listPodsInTeamA); !reflect.DeepEqual(err, error(down)) {
			t.Fatalf("Require = %v, want the review's error", err)
		}
	})
}

func TestViewCapabilities(t *testing.T) {
	// alice may exec in team-a only; nobody may do anything else.
	allow := func(user string, attrs *authv1.ResourceAttributes) bool {
		return user == "kubebench:alice" && attrs.Subresource == "exec" && attrs.Namespace == "team-a"
	}
	setup := func(t *testing.T) (*Runtime, *Runtime) {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, allow)
		finish := rt.ProbeForTest()
		finish(Capabilities{Exec: true, Helm: true, CRDs: true, OptionalResources: []string{"routes"}})
		rt.Cluster.AllowedNamespaces = "team-a,team-b"
		view := forUser(t, rt, alice)
		wait, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := view.WaitProbed(wait); err != nil {
			t.Fatal(err)
		}
		return rt, view
	}

	t.Run("a view: its user's access, the cluster's optional resources", func(t *testing.T) {
		_, view := setup(t)
		// The fake's dynamic client lets everyone list CRDs.
		want := Capabilities{CRDs: true, Exec: true, ExecNamespaces: []string{"team-a"},
			OptionalResources: []string{"routes"}, Namespaces: []string{"team-a", "team-b"}, DefaultNamespace: "team-a"}
		if got := view.Caps(); !reflect.DeepEqual(got, want) {
			t.Fatalf("view's capabilities = %+v, want %+v", got, want)
		}
	})

	t.Run("the runtime: its own capabilities stay", func(t *testing.T) {
		rt, _ := setup(t)
		want := Capabilities{Exec: true, Helm: true, CRDs: true, OptionalResources: []string{"routes"}}
		if got := rt.Caps(); !reflect.DeepEqual(got, want) {
			t.Fatalf("runtime's capabilities = %+v, want %+v", got, want)
		}
	})
}

func TestMayUseHubCache(t *testing.T) {
	pods := kubetest.Kind{GVK: schema.GroupVersionKind{Version: "v1", Kind: "Pod"}, Resource: "pods", Namespaced: true}
	nodes := kubetest.Kind{GVK: schema.GroupVersionKind{Version: "v1", Kind: "Node"}, Resource: "nodes"}
	// alice may list pods in team-a and nodes; nothing else.
	allow := func(user string, attrs *authv1.ResourceAttributes) bool {
		return user == "kubebench:alice" && attrs.Verb == "list" &&
			((attrs.Resource == "pods" && attrs.Namespace == "team-a") || (attrs.Resource == "nodes" && attrs.Namespace == ""))
	}
	setup := func(t *testing.T) *Runtime {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, allow)
		rt.CS.(*fake.Clientset).Fake.Resources = kubetest.Resources([]kubetest.Kind{pods, nodes})
		return rt
	}
	ctx := context.Background()
	for _, tc := range []struct {
		name      string
		subject   *Subject // nil: the stored credential
		topic, ns string
		want      bool
	}{
		{"the stored credential", nil, "pods", "team-b", true},
		{"a view whose user may list there", &alice, "pods", "team-a", true},
		{"a view whose user may not list there", &alice, "pods", "team-b", false},
		{"a view whose user may list only some namespaces, asked for all", &alice, "pods", "", false},
		{"a view, a cluster-scoped resource: the namespace ignored", &alice, "nodes", "team-b", true},
		{"a view, a resource the cluster does not serve", &alice, "widgets.example.com", "team-a", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := setup(t)
			if tc.subject != nil {
				rt = forUser(t, rt, *tc.subject)
			}
			if got := rt.mayUseHubCache(ctx, tc.topic, tc.ns); got != tc.want {
				t.Fatalf("mayUseHubCache(%s, %q) = %v, want %v", tc.topic, tc.ns, got, tc.want)
			}
		})
	}
}

func TestMeasureUsageOfAView(t *testing.T) {
	ctx := context.Background()
	listNodeMetrics := AccessCheck{Verb: "list", Group: "metrics.k8s.io", Resource: "nodes"}

	t.Run("a user who may not list node metrics: their 403", func(t *testing.T) {
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, nil)
		_, err := forUser(t, rt, alice).measureUsage(ctx, usage{cpu: 10, memMi: 1024})
		if want := accessDenied("kubebench:alice", listNodeMetrics); !reflect.DeepEqual(err, want) {
			t.Fatalf("measureUsage error = %v, want %v", err, want)
		}
	})

	t.Run("a user who may: the sampler's answer", func(t *testing.T) {
		allow := func(user string, attrs *authv1.ResourceAttributes) bool {
			return attrs.Group == "metrics.k8s.io" && attrs.Resource == "nodes" && attrs.Verb == "list"
		}
		rt, _ := impersonatingRuntime(t, impersonating, &impersonator{users: []string{"*"}}, allow)
		_, err := forUser(t, rt, alice).measureUsage(ctx, usage{cpu: 10, memMi: 1024})
		if code, _, _ := reason.Of(err); code != reasonMetricsMissing {
			t.Fatalf("measureUsage error = %v, want the sampler's %s", err, reasonMetricsMissing)
		}
	})
}
