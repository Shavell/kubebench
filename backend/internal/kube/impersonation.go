package kube

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	authv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"kubebench/internal/reason"
	"kubebench/internal/store"
)

// Kubernetes impersonation per user (docs/design-v0.5.md §7.20). On a
// cluster whose impersonation settings are enabled, every request a user
// makes is sent with Impersonate-User/-Group/-Extra headers naming that
// user, so the cluster's RBAC decides what they may do and its audit log
// names them. The stored credential then needs the impersonate verb; it
// stays in use, unimpersonated, for the cluster's background work.

// RoleGroupPrefix starts the group that carries a user's KubeBench role on
// the cluster (Impersonation.RoleGroup): kubebench:role:viewer, …:operator
// or …:admin.
const RoleGroupPrefix = "kubebench:role:"

// SourceExtraKey is the extra field that says where the account comes from
// (Impersonation.SourceExtra).
const SourceExtraKey = "kubebench.io/source"

// reservedPrefix starts the users and groups of the cluster itself
// (system:masters, system:serviceaccount:…, system:node:…). KubeBench never
// impersonates them: an identity provider's group named system:masters
// would otherwise make its members cluster administrators.
const reservedPrefix = "system:"

// Bounds of impersonation.
const (
	// MaxImpersonationPrefix bounds the prefixes of the settings.
	MaxImpersonationPrefix = 64
	// maxImpersonatedGroups bounds the groups one request carries; more
	// are left out (RBAC only grants, so a missing group only takes
	// permissions away).
	maxImpersonatedGroups = 256
	// maxGroupName bounds one group name; longer ones are left out.
	maxGroupName = 256
	// maxViews bounds the user views cached per cluster.
	maxViews = 256
	// viewTTL is how long a view is reused before it is built again,
	// which re-checks the impersonation permission and re-runs the
	// user's capability probe.
	viewTTL = 5 * time.Minute
	// refusedViewTTL is how long a refused impersonation is remembered.
	refusedViewTTL = 30 * time.Second
	// accessTTL and maxAccessEntries bound a view's access review cache.
	accessTTL        = time.Minute
	maxAccessEntries = 2048
	// impersonationCheckTimeout bounds the permission check of a new view.
	impersonationCheckTimeout = 10 * time.Second
)

var (
	reasonImpersonationDenied = reason.Define("impersonation.not_permitted",
		"impersonation is enabled for cluster {{cluster}}, but its stored credential may not impersonate {{resource}} \"{{name}}\"; grant it the impersonate verb on {{resource}}")
	reasonImpersonationCheck = reason.Define("impersonation.check_failed",
		"cannot check whether the stored credential of cluster {{cluster}} may impersonate {{user}}: {{detail}}")
	reasonImpersonationReserved = reason.Define("impersonation.reserved_user",
		"KubeBench does not impersonate the Kubernetes user \"{{user}}\": names starting with system: belong to the cluster itself")
	// ReasonImpersonationPrefix refuses a prefix of the settings.
	ReasonImpersonationPrefix = reason.Define("impersonation.invalid_prefix",
		"{{field}} \"{{value}}\" is not a valid prefix: {{detail}}")
)

// Subject is the KubeBench user a request comes from, as impersonation
// needs it.
type Subject struct {
	Username string
	Source   string   // store.UserSource*
	Groups   []string // the groups of an external user's last sign-in
	Role     string   // the effective role on the cluster (admin, operator, viewer)
}

// Identity is the Kubernetes identity a view impersonates.
type Identity struct {
	User   string
	Groups []string
	Extra  map[string][]string
}

// key identifies an identity in the view cache.
func (id *Identity) key() string {
	var b strings.Builder
	b.WriteString(id.User)
	for _, g := range id.Groups {
		b.WriteString("\x00g")
		b.WriteString(g)
	}
	keys := make([]string, 0, len(id.Extra))
	for k := range id.Extra {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		b.WriteString("\x00e")
		b.WriteString(k)
		for _, v := range id.Extra[k] {
			b.WriteString("\x00v")
			b.WriteString(v)
		}
	}
	return b.String()
}

// config is the client-go form of id.
func (id *Identity) config() rest.ImpersonationConfig {
	return rest.ImpersonationConfig{UserName: id.User, Groups: slices.Clone(id.Groups), Extra: id.Extra}
}

// ValidatePrefix checks a prefix of the impersonation settings: printable
// characters without white space, at most MaxImpersonationPrefix bytes,
// and not the system: prefix of the cluster's own users and groups.
func ValidatePrefix(field, value string) error {
	fail := func(detail string) error {
		return reason.New(ReasonImpersonationPrefix, reason.Params{"field": field, "value": value, "detail": detail})
	}
	if len(value) > MaxImpersonationPrefix {
		return fail(fmt.Sprintf("longer than %d bytes", MaxImpersonationPrefix))
	}
	if !printableName(value) {
		return fail("it contains white space or control characters")
	}
	if strings.HasPrefix(strings.ToLower(value), reservedPrefix) {
		return fail("system: is reserved for the cluster's own users and groups")
	}
	return nil
}

// printableName reports a name without white space or control
// characters, which could not be sent in a header.
func printableName(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// IdentityFor maps a KubeBench user to the Kubernetes identity the
// cluster's settings impersonate:
//
//   - user: UserPrefix + name for local users, ExternalUserPrefix + name
//     for OIDC and LDAP users;
//   - groups: GroupPrefix + each group of an external user's last sign-in
//     (local users have none), plus RoleGroupPrefix + role when RoleGroup
//     is set; sorted, without duplicates, at most maxImpersonatedGroups;
//   - extra: SourceExtraKey = [source] when SourceExtra is set.
//
// Groups that would start with system: (or are empty, too long or not
// printable) are left out; a user name that would start with system: is
// refused. The API server adds system:authenticated itself.
func IdentityFor(settings store.Impersonation, s Subject) (*Identity, error) {
	prefix := settings.UserPrefix
	external := s.Source != "" && s.Source != store.UserSourceLocal
	if external {
		prefix = settings.ExternalUserPrefix
	}
	id := &Identity{User: prefix + s.Username}
	if s.Username == "" || strings.HasPrefix(strings.ToLower(id.User), reservedPrefix) || !printableName(id.User) {
		return nil, reason.New(reasonImpersonationReserved, reason.Params{"user": id.User})
	}
	groups := map[string]bool{}
	if external {
		for _, g := range s.Groups {
			groups[settings.GroupPrefix+g] = true
		}
	}
	if settings.RoleGroup && s.Role != "" {
		groups[RoleGroupPrefix+s.Role] = true
	}
	for g := range groups {
		if g == "" || g == settings.GroupPrefix || len(g) > maxGroupName || !printableName(g) ||
			strings.HasPrefix(strings.ToLower(g), reservedPrefix) {
			continue
		}
		id.Groups = append(id.Groups, g)
	}
	slices.Sort(id.Groups)
	if len(id.Groups) > maxImpersonatedGroups {
		id.Groups = id.Groups[:maxImpersonatedGroups]
	}
	if settings.SourceExtra {
		source := s.Source
		if source == "" {
			source = store.UserSourceLocal
		}
		id.Extra = map[string][]string{SourceExtraKey: {source}}
	}
	return id, nil
}

// Identity is the user a view impersonates, nil for the stored credential.
func (r *Runtime) Identity() *Identity { return r.identity }

// IdentityKey identifies whose access r's requests have: "" for the stored
// credential, else the impersonated identity. Caches of what was read
// through a runtime (a security scan) are kept per key, never shared
// between users.
func (r *Runtime) IdentityKey() string {
	if r.identity == nil {
		return ""
	}
	return r.identity.key()
}

// ForUser returns the runtime that sends s's requests: r itself when the
// cluster's impersonation is off, else s's view of r, built on first use
// and cached (bounded, for viewTTL). It returns the identity whenever it
// could be mapped, also with an error: a view is refused when the stored
// credential may not impersonate it, never replaced by the stored
// credential.
func (r *Runtime) ForUser(ctx context.Context, s Subject) (*Runtime, *Identity, error) {
	settings := r.Cluster.Impersonation
	if r.identity != nil || !settings.Enabled {
		return r, r.identity, nil
	}
	id, err := IdentityFor(settings, s)
	if err != nil {
		return nil, nil, err
	}
	view, err := r.views.get(ctx, id.key(), func() (*Runtime, error) { return r.buildView(id) })
	return view, id, err
}

// buildView checks that the stored credential may impersonate id and
// builds id's view: impersonating clients, an empty access cache and its
// own capability probe, started in the background.
func (r *Runtime) buildView(id *Identity) (*Runtime, error) {
	ctx, cancel := context.WithTimeout(context.Background(), impersonationCheckTimeout)
	defer cancel()
	if err := r.mayImpersonate(ctx, id); err != nil {
		return nil, err
	}
	if r.newClients == nil {
		return nil, fmt.Errorf("cluster %s: no client factory for impersonation", r.Cluster.Name)
	}
	config := rest.CopyConfig(r.Config)
	config.Impersonate = id.config()
	c, err := r.newClients(config)
	if err != nil {
		return nil, err
	}
	view := &Runtime{
		Cluster: r.Cluster, Config: config,
		CS: c.cs, Dyn: c.dyn, Metrics: c.metrics, meta: c.meta,
		Sampler:  r.Sampler,
		shared:   r.shared,
		identity: id,
		access:   newAccessCache(),
		probed:   make(chan struct{}),
	}
	go view.probeCapabilities()
	return view, nil
}

// mayImpersonate asks the API server whether the stored credential may
// impersonate id's user, each of its groups and extra values (a wildcard
// permission answers for all groups or values at once).
func (r *Runtime) mayImpersonate(ctx context.Context, id *Identity) error {
	check := func(resource, subresource, name string) (bool, error) {
		group := "" // users and groups are core resources
		if resource == "userextras" {
			group = "authentication.k8s.io"
		}
		return review(ctx, r.CS, authv1.ResourceAttributes{Verb: "impersonate", Group: group, Resource: resource, Subresource: subresource, Name: name}, "")
	}
	denied := func(resource, name string) error {
		return reason.New(reasonImpersonationDenied, reason.Params{"cluster": r.Cluster.Name, "name": name, "resource": resource})
	}
	failed := func(err error) error {
		return reason.Wrap(err, reasonImpersonationCheck, reason.Params{"cluster": r.Cluster.Name, "user": id.User, "detail": err.Error()})
	}
	ok, err := check("users", "", id.User)
	if err != nil {
		return failed(err)
	}
	if !ok {
		return denied("users", id.User)
	}
	if len(id.Groups) > 0 {
		all, err := check("groups", "", "")
		if err != nil {
			return failed(err)
		}
		for _, g := range id.Groups {
			if all {
				break
			}
			ok, err := check("groups", "", g)
			if err != nil {
				return failed(err)
			}
			if !ok {
				return denied("groups", g)
			}
		}
	}
	for key, values := range id.Extra {
		all, err := check("userextras", key, "")
		if err != nil {
			return failed(err)
		}
		for _, v := range values {
			if all {
				break
			}
			ok, err := check("userextras", key, v)
			if err != nil {
				return failed(err)
			}
			if !ok {
				return denied("userextras/"+key, v)
			}
		}
	}
	return nil
}

// review asks the API server (SelfSubjectAccessReview) whether cs's user
// may do what attrs describe in namespace.
func review(ctx context.Context, cs kubernetes.Interface, attrs authv1.ResourceAttributes, namespace string) (bool, error) {
	attrs.Namespace = namespace
	res, err := cs.AuthorizationV1().SelfSubjectAccessReviews().Create(ctx,
		&authv1.SelfSubjectAccessReview{Spec: authv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &attrs}},
		metav1.CreateOptions{})
	if err != nil {
		return false, err
	}
	return res.Status.Allowed, nil
}

// viewCache keeps the users' views of one runtime, at most maxViews; a
// refused view is remembered for refusedViewTTL so that a misconfigured
// cluster does not cost an access review per request.
type viewCache struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[string]*viewEntry
}

type viewEntry struct {
	done    chan struct{} // closed once view or err is set
	view    *Runtime
	err     error
	expires time.Time
	used    time.Time
}

func newViewCache() *viewCache {
	return &viewCache{now: time.Now, entries: map[string]*viewEntry{}}
}

// get returns the view cached under key, building it with build when
// there is none (or it expired); concurrent callers share one build.
func (c *viewCache) get(ctx context.Context, key string, build func() (*Runtime, error)) (*Runtime, error) {
	c.mu.Lock()
	now := c.now()
	e, ok := c.entries[key]
	if ok {
		select {
		case <-e.done:
			if now.After(e.expires) {
				ok = false
			}
		default: // being built
		}
	}
	if !ok {
		e = &viewEntry{done: make(chan struct{})}
		c.evictLocked(now)
		c.entries[key] = e
		c.mu.Unlock()
		view, err := build()
		c.mu.Lock()
		e.view, e.err = view, err
		ttl := viewTTL
		if err != nil {
			ttl = refusedViewTTL
		}
		e.expires = c.now().Add(ttl)
		close(e.done)
	}
	e.used = now
	c.mu.Unlock()
	select {
	case <-e.done:
		return e.view, e.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// evictLocked makes room for one entry: expired entries go first, then
// the least recently used one.
func (c *viewCache) evictLocked(now time.Time) {
	if len(c.entries) < maxViews {
		return
	}
	var oldest string
	var oldestUse time.Time
	for k, e := range c.entries {
		select {
		case <-e.done:
		default:
			continue // being built
		}
		if now.After(e.expires) {
			delete(c.entries, k)
			continue
		}
		if oldest == "" || e.used.Before(oldestUse) {
			oldest, oldestUse = k, e.used
		}
	}
	if len(c.entries) >= maxViews && oldest != "" {
		delete(c.entries, oldest)
	}
}

// size is the number of cached views (tests).
func (c *viewCache) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// AccessCheck is one access question about the impersonated user: may
// they Verb Resource (Subresource) of Group in Namespace ("" = in all
// namespaces, or cluster-wide for cluster-scoped resources), the object
// Name ("" = any)?
type AccessCheck struct {
	Verb        string `json:"verb"`
	Group       string `json:"group"`
	Resource    string `json:"resource"`
	Subresource string `json:"subresource"`
	Namespace   string `json:"namespace"`
	Name        string `json:"name"`
}

// accessCache remembers a view's access reviews for accessTTL, at most
// maxAccessEntries.
type accessCache struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[AccessCheck]accessEntry
}

type accessEntry struct {
	allowed bool
	expires time.Time
}

func newAccessCache() *accessCache {
	return &accessCache{now: time.Now, entries: map[AccessCheck]accessEntry{}}
}

func (c *accessCache) lookup(q AccessCheck) (allowed, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[q]
	if !ok || c.now().After(e.expires) {
		return false, false
	}
	return e.allowed, true
}

func (c *accessCache) store(q AccessCheck, allowed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.entries) >= maxAccessEntries {
		for k, e := range c.entries {
			if now.After(e.expires) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= maxAccessEntries {
			clear(c.entries) // a burst of distinct questions; start over
		}
	}
	c.entries[q] = accessEntry{allowed: allowed, expires: now.Add(accessTTL)}
}

// Allowed answers q for the impersonated user of a view, by
// SelfSubjectAccessReview as that user, cached. With the stored
// credential it answers true without asking: the credential's own limits
// show in the answers of the requests themselves (§7.16).
func (r *Runtime) Allowed(ctx context.Context, q AccessCheck) (bool, error) {
	if r.identity == nil {
		return true, nil
	}
	if allowed, ok := r.access.lookup(q); ok {
		return allowed, nil
	}
	allowed, err := review(ctx, r.CS, authv1.ResourceAttributes{
		Verb: q.Verb, Group: q.Group, Resource: q.Resource, Subresource: q.Subresource, Name: q.Name,
	}, q.Namespace)
	if err != nil {
		return false, err
	}
	r.access.store(q, allowed)
	return allowed, nil
}

// Require is Allowed as an error: nil when q is allowed, else the
// Kubernetes 403 the API server would answer the user's request with,
// so that the UI explains it as any other refusal. A failed review
// refuses too.
func (r *Runtime) Require(ctx context.Context, q AccessCheck) error {
	allowed, err := r.Allowed(ctx, q)
	if err != nil {
		return err
	}
	if allowed {
		return nil
	}
	resource := q.Resource
	if q.Subresource != "" {
		resource += "/" + q.Subresource
	}
	scope := "at the cluster scope"
	if q.Namespace != "" {
		scope = fmt.Sprintf("in the namespace %q", q.Namespace)
	}
	msg := fmt.Sprintf("User %q cannot %s resource %q in API group %q %s", r.identity.User, q.Verb, resource, q.Group, scope)
	return apierrors.NewForbidden(schema.GroupResource{Group: q.Group, Resource: resource}, q.Name, fmt.Errorf("%s", msg))
}
