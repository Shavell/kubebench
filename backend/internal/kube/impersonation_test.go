package kube

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	authv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/reason"
	"kubebench/internal/store"
)

func TestIdentityFor(t *testing.T) {
	settings := store.Impersonation{Enabled: true, UserPrefix: "kubebench:", GroupPrefix: "oidc:"}
	for _, tc := range []struct {
		name     string
		settings store.Impersonation
		subject  Subject
		user     string
		groups   []string
		extra    map[string][]string
	}{
		{"local user with prefix", settings, Subject{Username: "alice", Source: store.UserSourceLocal, Role: "operator"},
			"kubebench:alice", nil, nil},
		{"local users have no groups", settings, Subject{Username: "alice", Source: store.UserSourceLocal, Groups: []string{"x"}},
			"kubebench:alice", nil, nil},
		{"external user keeps its name, groups prefixed, sorted and deduplicated",
			settings, Subject{Username: "bob@example.com", Source: store.UserSourceOIDC, Groups: []string{"ops", "dev", "ops"}},
			"bob@example.com", []string{"oidc:dev", "oidc:ops"}, nil},
		{"external user prefix", store.Impersonation{Enabled: true, ExternalUserPrefix: "ldap:"},
			Subject{Username: "carol", Source: store.UserSourceLDAP, Groups: []string{"admins"}},
			"ldap:carol", []string{"admins"}, nil},
		{"role group and source extra", store.Impersonation{Enabled: true, UserPrefix: "kb-", RoleGroup: true, SourceExtra: true},
			Subject{Username: "dave", Source: store.UserSourceLocal, Role: "viewer"},
			"kb-dave", []string{"kubebench:role:viewer"}, map[string][]string{SourceExtraKey: {"local"}}},
		{"system groups, empty and unprintable groups are left out",
			store.Impersonation{Enabled: true},
			Subject{Username: "eve", Source: store.UserSourceOIDC, Groups: []string{"system:masters", "System:Nodes", "", "a b", "ok"}},
			"eve", []string{"ok"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, err := IdentityFor(tc.settings, tc.subject)
			if err != nil {
				t.Fatal(err)
			}
			if id.User != tc.user || !slices.Equal(id.Groups, tc.groups) || fmt.Sprint(id.Extra) != fmt.Sprint(tc.extra) {
				t.Fatalf("identity = %+v, want %s %v %v", id, tc.user, tc.groups, tc.extra)
			}
		})
	}
}

func TestIdentityForRefusesReservedUsers(t *testing.T) {
	for _, s := range []Subject{
		{Username: "system:admin", Source: store.UserSourceOIDC},
		{Username: "SYSTEM:kube-controller-manager", Source: store.UserSourceLDAP},
		{Username: "", Source: store.UserSourceLocal},
	} {
		_, err := IdentityFor(store.Impersonation{Enabled: true}, s)
		if code, _, _ := reason.Of(err); code != reasonImpersonationReserved {
			t.Errorf("%q: err = %v", s.Username, err)
		}
	}
	// A prefix keeps a local "system:x" away from the reserved names.
	if id, err := IdentityFor(store.Impersonation{Enabled: true, UserPrefix: "kubebench:"},
		Subject{Username: "system:x", Source: store.UserSourceLocal}); err != nil || id.User != "kubebench:system:x" {
		t.Fatalf("prefixed = %+v, %v", id, err)
	}
}

func TestIdentityForBoundsGroups(t *testing.T) {
	var groups []string
	for i := range maxImpersonatedGroups + 10 {
		groups = append(groups, fmt.Sprintf("g%04d", i))
	}
	groups = append(groups, strings.Repeat("x", maxGroupName+1))
	id, err := IdentityFor(store.Impersonation{Enabled: true}, Subject{Username: "u", Source: store.UserSourceOIDC, Groups: groups})
	if err != nil || len(id.Groups) != maxImpersonatedGroups {
		t.Fatalf("groups = %d, %v", len(id.Groups), err)
	}
}

func TestValidatePrefix(t *testing.T) {
	for _, ok := range []string{"", "kubebench:", "oidc:", "corp/"} {
		if err := ValidatePrefix("userPrefix", ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"system:", "System:x", "a b", "tab\t", strings.Repeat("p", MaxImpersonationPrefix+1)} {
		if err := ValidatePrefix("userPrefix", bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// impersonator is a fake stored credential: its SelfSubjectAccessReviews
// allow impersonating the users and groups listed (a "*" entry allows
// all), and it records how many reviews it answered.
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
	switch attrs.Resource {
	case "users":
		list = im.users
	case "groups":
		list = im.groups
	case "userextras":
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

func TestForUserWithImpersonationOff(t *testing.T) {
	im := &impersonator{users: []string{"*"}}
	rt, _ := impersonatingRuntime(t, store.Impersonation{UserPrefix: "kubebench:"}, im, nil)
	view, id, err := rt.ForUser(context.Background(), Subject{Username: "alice", Source: store.UserSourceLocal})
	if err != nil || view != rt || id != nil {
		t.Fatalf("view = %p (runtime %p), %v, %v", view, rt, id, err)
	}
	if im.count() != 0 {
		t.Fatal("asked the cluster although impersonation is off")
	}
	if ok, err := rt.Allowed(context.Background(), AccessCheck{Verb: "delete", Resource: "pods"}); !ok || err != nil {
		t.Fatalf("the stored credential's Allowed = %v, %v", ok, err)
	}
}

func TestForUserBuildsOneViewPerIdentity(t *testing.T) {
	im := &impersonator{users: []string{"*"}, groups: []string{"*"}}
	settings := store.Impersonation{Enabled: true, UserPrefix: "kubebench:", RoleGroup: true}
	rt, _ := impersonatingRuntime(t, settings, im, nil)
	ctx := context.Background()
	alice, id, err := rt.ForUser(ctx, Subject{Username: "alice", Source: store.UserSourceLocal, Role: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	if alice == rt || alice.Identity() != id || id.User != "kubebench:alice" {
		t.Fatalf("view = %+v, identity %+v", alice.Identity(), id)
	}
	imp := alice.Config.Impersonate
	if imp.UserName != "kubebench:alice" || !slices.Equal(imp.Groups, []string{"kubebench:role:operator"}) {
		t.Fatalf("impersonation config = %+v", imp)
	}
	if rt.Config.Impersonate.UserName != "" {
		t.Fatal("the view changed the stored credential's config")
	}
	again, _, _ := rt.ForUser(ctx, Subject{Username: "alice", Source: store.UserSourceLocal, Role: "operator"})
	if again != alice {
		t.Fatal("the same identity got a second view")
	}
	// Another role is another identity (another role group).
	viewer, _, _ := rt.ForUser(ctx, Subject{Username: "alice", Source: store.UserSourceLocal, Role: "viewer"})
	bob, _, _ := rt.ForUser(ctx, Subject{Username: "bob", Source: store.UserSourceLocal, Role: "operator"})
	if viewer == alice || bob == alice || bob.CS == alice.CS {
		t.Fatal("different identities share a view or clients")
	}
	if alice.Watch() != rt.Watch() || alice.Sampler != rt.Sampler {
		t.Fatal("views do not share the cluster's background state")
	}
	if rt.IdentityKey() != "" || alice.IdentityKey() == bob.IdentityKey() || alice.IdentityKey() == "" {
		t.Fatal("identity keys do not tell users apart")
	}
	// Closing a view leaves the runtime running.
	alice.Close()
	select {
	case <-rt.stop:
		t.Fatal("closing a view closed the runtime")
	default:
	}
}

func TestForUserRefusesWithoutImpersonatePermission(t *testing.T) {
	im := &impersonator{users: []string{"kubebench:alice", "alice"}, groups: []string{"oidc:dev"}}
	settings := store.Impersonation{Enabled: true, UserPrefix: "kubebench:", GroupPrefix: "oidc:"}
	rt, _ := impersonatingRuntime(t, settings, im, nil)
	ctx := context.Background()

	if _, _, err := rt.ForUser(ctx, Subject{Username: "alice", Source: store.UserSourceLocal}); err != nil {
		t.Fatalf("a permitted user: %v", err)
	}
	view, id, err := rt.ForUser(ctx, Subject{Username: "bob", Source: store.UserSourceLocal})
	code, params, _ := reason.Of(err)
	if view != nil || code != reasonImpersonationDenied || params["resource"] != "users" || params["name"] != "kubebench:bob" {
		t.Fatalf("user refused = %v, %v (%v)", view, err, params)
	}
	if id == nil || id.User != "kubebench:bob" {
		t.Fatalf("a refused view keeps its identity for the audit log: %+v", id)
	}
	// One group of several is enough to refuse.
	_, _, err = rt.ForUser(ctx, Subject{Username: "alice", Source: store.UserSourceOIDC, Groups: []string{"dev", "ops"}})
	if code, params, _ := reason.Of(err); code != reasonImpersonationDenied || params["name"] != "oidc:ops" {
		t.Fatalf("group refused = %v", err)
	}
	// A refusal is remembered for a while: no review per request.
	before := im.count()
	if _, _, err := rt.ForUser(ctx, Subject{Username: "bob", Source: store.UserSourceLocal}); err == nil {
		t.Fatal("refusal forgotten")
	}
	if im.count() != before {
		t.Fatal("a cached refusal asked the cluster again")
	}
}

func TestForUserChecksExtraPermission(t *testing.T) {
	im := &impersonator{users: []string{"*"}}
	rt, _ := impersonatingRuntime(t, store.Impersonation{Enabled: true, SourceExtra: true}, im, nil)
	_, _, err := rt.ForUser(context.Background(), Subject{Username: "alice", Source: store.UserSourceLocal})
	if code, params, _ := reason.Of(err); code != reasonImpersonationDenied || params["resource"] != "userextras/"+SourceExtraKey {
		t.Fatalf("extra refused = %v", err)
	}
}

func TestForUserReportsFailedChecks(t *testing.T) {
	base := fake.NewClientset()
	base.PrependReactor("create", "selfsubjectaccessreviews", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewServiceUnavailable("etcd is down")
	})
	rt := NewRuntimeForTest(store.Cluster{ID: 1, Name: "prod", Impersonation: store.Impersonation{Enabled: true}}, base,
		dynamicfake.NewSimpleDynamicClient(runtime.NewScheme()))
	rt.SetViewClientsForTest(func(*rest.Config) (kubernetes.Interface, dynamic.Interface) {
		t.Fatal("built a view without the permission check")
		return nil, nil
	})
	_, _, err := rt.ForUser(context.Background(), Subject{Username: "alice", Source: store.UserSourceLocal})
	if code, _, _ := reason.Of(err); code != reasonImpersonationCheck {
		t.Fatalf("err = %v", err)
	}
}

func TestViewAccessIsPerUser(t *testing.T) {
	im := &impersonator{users: []string{"*"}}
	allow := func(user string, attrs *authv1.ResourceAttributes) bool {
		return user == "kubebench:alice" && attrs.Namespace == "team-a" && attrs.Verb == "list"
	}
	rt, clients := impersonatingRuntime(t, store.Impersonation{Enabled: true, UserPrefix: "kubebench:"}, im, allow)
	ctx := context.Background()
	alice, _, _ := rt.ForUser(ctx, Subject{Username: "alice", Source: store.UserSourceLocal})
	bob, _, _ := rt.ForUser(ctx, Subject{Username: "bob", Source: store.UserSourceLocal})
	for _, v := range []*Runtime{alice, bob} {
		if err := v.WaitProbed(ctx); err != nil { // the probe asks reviews too
			t.Fatal(err)
		}
	}
	q := AccessCheck{Verb: "list", Resource: "pods", Namespace: "team-a"}
	if ok, err := alice.Allowed(ctx, q); !ok || err != nil {
		t.Fatalf("alice: %v, %v", ok, err)
	}
	if ok, _ := bob.Allowed(ctx, q); ok {
		t.Fatal("bob got alice's answer")
	}
	if err := bob.Require(ctx, q); err == nil || !apierrors.IsForbidden(err) ||
		!strings.Contains(err.Error(), `User "kubebench:bob" cannot list resource "pods" in API group "" in the namespace "team-a"`) {
		t.Fatalf("bob's refusal = %v", err)
	}
	if err := bob.Require(ctx, AccessCheck{Verb: "get", Group: "metrics.k8s.io", Resource: "nodes"}); err == nil ||
		!strings.Contains(err.Error(), `cannot get resource "nodes" in API group "metrics.k8s.io" at the cluster scope`) {
		t.Fatalf("cluster-scope refusal = %v", err)
	}
	// Answers are cached per view.
	reviews := func(user string) int {
		n := 0
		for _, a := range clients(user).Actions() {
			if a.GetResource().Resource == "selfsubjectaccessreviews" {
				n++
			}
		}
		return n
	}
	before := reviews("kubebench:alice")
	for range 5 {
		_, _ = alice.Allowed(ctx, q)
	}
	if after := reviews("kubebench:alice"); after != before {
		t.Fatalf("cached answer asked again: %d → %d reviews", before, after)
	}
}

func TestViewCacheIsBounded(t *testing.T) {
	c := newViewCache()
	clock := time.Unix(0, 0)
	c.now = func() time.Time { return clock }
	ctx := context.Background()
	built := 0
	build := func() (*Runtime, error) { built++; return &Runtime{}, nil }
	for i := range maxViews + 20 {
		clock = clock.Add(time.Second)
		if _, err := c.get(ctx, fmt.Sprint(i), build); err != nil {
			t.Fatal(err)
		}
	}
	if n := c.size(); n > maxViews {
		t.Fatalf("%d views cached, at most %d", n, maxViews)
	}
	// The least recently used went first; recent ones are kept.
	before := built
	if _, err := c.get(ctx, fmt.Sprint(maxViews+19), build); err != nil || built != before {
		t.Fatal("a recent view was evicted")
	}
	if _, err := c.get(ctx, "0", build); err != nil || built != before+1 {
		t.Fatal("the oldest view was kept")
	}
	// Views expire, so permissions and probes are checked again.
	clock = clock.Add(viewTTL + time.Second)
	before = built
	if _, err := c.get(ctx, "0", build); err != nil || built != before+1 {
		t.Fatal("an expired view was reused")
	}
}

func TestAccessCacheIsBounded(t *testing.T) {
	c := newAccessCache()
	for i := range maxAccessEntries + 5 {
		c.store(AccessCheck{Verb: "get", Resource: "pods", Namespace: fmt.Sprint(i)}, true)
	}
	if len(c.entries) > maxAccessEntries {
		t.Fatalf("%d entries", len(c.entries))
	}
}

func TestViewCapabilitiesAreTheUsers(t *testing.T) {
	im := &impersonator{users: []string{"*"}}
	allow := func(user string, attrs *authv1.ResourceAttributes) bool {
		// alice may exec in team-a only; nobody may do anything else.
		return user == "kubebench:alice" && attrs.Subresource == "exec" && attrs.Namespace == "team-a"
	}
	cluster := store.Impersonation{Enabled: true, UserPrefix: "kubebench:"}
	rt, _ := impersonatingRuntime(t, cluster, im, allow)
	finish := rt.ProbeForTest()
	finish(Capabilities{Exec: true, Helm: true, CRDs: true, OptionalResources: []string{"routes"}})
	rt.Cluster.AllowedNamespaces = "team-a,team-b"
	ctx := context.Background()
	alice, _, err := rt.ForUser(ctx, Subject{Username: "alice", Source: store.UserSourceLocal})
	if err != nil {
		t.Fatal(err)
	}
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := alice.WaitProbed(wait); err != nil {
		t.Fatal(err)
	}
	caps := alice.Caps()
	if !caps.Exec || !slices.Equal(caps.ExecNamespaces, []string{"team-a"}) || caps.Helm || caps.ListNamespaces ||
		!slices.Equal(caps.OptionalResources, []string{"routes"}) {
		t.Fatalf("alice's capabilities = %+v", caps)
	}
	if !rt.Caps().Exec || !rt.Caps().Helm {
		t.Fatal("the view's probe changed the runtime's capabilities")
	}
}
