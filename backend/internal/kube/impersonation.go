package kube

import (
	"context"
	"fmt"
	"time"

	authv1 "k8s.io/api/authorization/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"kubebench/internal/reason"
)

// Kubernetes impersonation per user (docs/design-v0.5.md §7.20). On a
// cluster whose impersonation settings are enabled, every request a user
// makes is sent with Impersonate-User/-Group/-Extra headers naming that
// user, so the cluster's RBAC decides what they may do and its audit log
// names them. The stored credential then needs the impersonate verb; it
// stays in use, unimpersonated, for the cluster's background work.

// impersonationCheckTimeout bounds the permission check of a new view.
const impersonationCheckTimeout = 10 * time.Second

var (
	reasonImpersonationDenied = reason.Define("impersonation.not_permitted",
		"impersonation is enabled for cluster {{cluster}}, but its stored credential may not impersonate {{resource}} \"{{name}}\"; grant it the impersonate verb on {{resource}}")
	reasonImpersonationCheck = reason.Define("impersonation.check_failed",
		"cannot check whether the stored credential of cluster {{cluster}} may impersonate {{user}}: {{detail}}")
)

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
		Sampler:   r.Sampler,
		shared:    r.shared,
		identity:  id,
		access:    newAccessCache(),
		probed:    make(chan struct{}),
		probeWake: make(chan struct{}, 1),
		probeStop: make(chan struct{}),
	}
	go view.probeLoop()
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
	return accessDenied(r.identity.User, q)
}

// accessDenied is the Kubernetes 403 the API server answers user's request
// q with when their RBAC does not allow it.
func accessDenied(user string, q AccessCheck) error {
	resource := q.Resource
	if q.Subresource != "" {
		resource += "/" + q.Subresource
	}
	scope := "at the cluster scope"
	if q.Namespace != "" {
		scope = fmt.Sprintf("in the namespace %q", q.Namespace)
	}
	msg := fmt.Sprintf("User %q cannot %s resource %q in API group %q %s", user, q.Verb, resource, q.Group, scope)
	return apierrors.NewForbidden(schema.GroupResource{Group: q.Group, Resource: resource}, q.Name, fmt.Errorf("%s", msg))
}
