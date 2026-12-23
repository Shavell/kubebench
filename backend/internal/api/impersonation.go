package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
	"kubebench/internal/store"
)

// Kubernetes impersonation per user (docs/design-v0.5.md §7.20): the
// router hands handlers the caller's view of the cluster runtime, whose
// clients impersonate the caller, when the cluster's settings enable it.

// viewTimeout bounds building a user's view (the impersonation check).
const viewTimeout = 10 * time.Second

// maxAuditGroups bounds the impersonated groups recorded in one audit row.
const maxAuditGroups = 512

var reasonImpersonationChanged = reason.Define("impersonation.changed",
	"the impersonation settings of cluster {{cluster}}, or your role on it, changed")

// userRuntime is the runtime that sends user's requests to rt's cluster:
// rt itself without impersonation, else the user's view (kube.ForUser).
// The identity is returned whenever it could be mapped, also when the view
// is refused, so the audit log can record whom KubeBench tried to act as.
// A refusal is never answered with the stored credential instead.
func (s *Server) userRuntime(user *store.User, role string, rt *kube.Runtime) (*kube.Runtime, *kube.Identity, error) {
	if !rt.Cluster.Impersonation.Enabled {
		return rt, nil, nil
	}
	subject, err := s.impersonationSubject(user, role)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), viewTimeout)
	defer cancel()
	view, id, err := rt.ForUser(ctx, subject)
	if err != nil {
		return nil, id, impersonationError(err)
	}
	return view, id, nil
}

// impersonationSubject uses only local data so streams can repeat the
// mapping without building a view or asking the cluster for access reviews.
func (s *Server) impersonationSubject(user *store.User, role string) (kube.Subject, error) {
	subject := kube.Subject{Username: user.Username, Source: user.Source, Role: role}
	if user.IsExternal() {
		groups, err := s.store.UserGroups(user.ID)
		if err != nil {
			return kube.Subject{}, err
		}
		subject.Groups = groups
	}
	return subject, nil
}

// impersonationError is the answer to a request whose view was refused:
// 503 capability_unavailable with the reason (the stored credential may
// not impersonate, or the check failed), 403 for a reserved user name.
func impersonationError(err error) error {
	if code, _, ok := reason.Of(err); ok && code.String() == "impersonation.reserved_user" {
		return refuse(http.StatusForbidden, plugin.CodeForbidden, err)
	}
	if plugin.IsDeadline(err) {
		return err
	}
	return refuse(http.StatusServiceUnavailable, plugin.CodeCapabilityUnavailable, err)
}

// auditIdentity fills the impersonation columns of an audit row of c.
func (c *call) auditIdentity(e *store.AuditEntry) {
	if c.identity == nil {
		return
	}
	e.ImpersonatedUser = c.identity.User
	e.ImpersonatedGroups = truncate(strings.Join(c.identity.Groups, ","), maxAuditGroups)
}

// impersonationView is the caller's impersonated identity in /api/info
// (src/data/types.ts SessionImpersonation).
type impersonationView struct {
	User   string              `json:"user"`
	Groups []string            `json:"groups"`
	Extra  map[string][]string `json:"extra,omitempty"`
}

func describeIdentity(id *kube.Identity) *impersonationView {
	if id == nil {
		return nil
	}
	groups := id.Groups
	if groups == nil {
		groups = []string{}
	}
	return &impersonationView{User: id.User, Groups: groups, Extra: id.Extra}
}

// impersonationSettings is the body field of POST and PATCH
// /api/clusters (src/data/types.ts ClusterImpersonation). Absent prefixes
// keep their current value; a new cluster's local user prefix defaults to
// store.DefaultImpersonationUserPrefix.
type impersonationSettings struct {
	Enabled            *bool   `json:"enabled"`
	UserPrefix         *string `json:"userPrefix"`
	ExternalUserPrefix *string `json:"externalUserPrefix"`
	GroupPrefix        *string `json:"groupPrefix"`
	RoleGroup          *bool   `json:"roleGroup"`
	SourceExtra        *bool   `json:"sourceExtra"`
}

// apply returns current changed by the fields present in body, validated.
func (body *impersonationSettings) apply(current store.Impersonation) (store.Impersonation, error) {
	out := current
	if out == (store.Impersonation{}) {
		out.UserPrefix = store.DefaultImpersonationUserPrefix
	}
	set := func(dst *string, src *string, field string) error {
		if src == nil {
			return nil
		}
		validate := kube.ValidatePrefix
		if field == "groupPrefix" {
			validate = kube.ValidateGroupPrefix
		}
		if err := validate(field, *src); err != nil {
			return refuse(http.StatusBadRequest, plugin.CodeBadRequest, err)
		}
		*dst = *src
		return nil
	}
	if err := set(&out.UserPrefix, body.UserPrefix, "userPrefix"); err != nil {
		return current, err
	}
	if err := set(&out.ExternalUserPrefix, body.ExternalUserPrefix, "externalUserPrefix"); err != nil {
		return current, err
	}
	if err := set(&out.GroupPrefix, body.GroupPrefix, "groupPrefix"); err != nil {
		return current, err
	}
	if body.Enabled != nil {
		out.Enabled = *body.Enabled
	}
	if body.RoleGroup != nil {
		out.RoleGroup = *body.RoleGroup
	}
	if body.SourceExtra != nil {
		out.SourceExtra = *body.SourceExtra
	}
	return out, nil
}

// decodeImpersonation reads the optional impersonation field of a cluster
// body: nil when absent.
func decodeImpersonation(raw json.RawMessage) (*impersonationSettings, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var body impersonationSettings
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields() // as the request body around it
	if err := dec.Decode(&body); err != nil {
		return nil, badRequest(reasonImpersonationBody, reason.Params{"detail": err.Error()})
	}
	return &body, nil
}

var reasonImpersonationBody = reason.Define("impersonation.invalid_settings", "invalid impersonation settings: {{detail}}")

// accessReviewBody is POST /api/access/review: up to maxAccessChecks
// questions about the caller's Kubernetes access.
type accessReviewBody struct {
	Checks []kube.AccessCheck `json:"checks"`
}

// accessReviewResult answers it (src/data/types.ts AccessReview).
// Enforced is false when the cluster does not impersonate: the cluster
// then sees KubeBench's credential, whose limits KubeBench does not
// mirror in the UI (§7.16), and every answer is allowed.
type accessReviewResult struct {
	Enforced bool           `json:"enforced"`
	User     string         `json:"user,omitempty"`
	Results  []accessAnswer `json:"results"`
}

type accessAnswer struct {
	Allowed bool `json:"allowed"`
}

// maxAccessChecks bounds one access review request.
const maxAccessChecks = 64

var reasonTooManyChecks = reason.Define("access.too_many_checks", "an access review takes 1 to {{max}} checks")

// handleAccessReview answers whether the caller's impersonated identity
// may do what each check describes (SelfSubjectAccessReview as that user,
// cached per user), so the UI can disable what the cluster would refuse.
func (s *Server) handleAccessReview(w http.ResponseWriter, r *http.Request, c *call) {
	var body accessReviewBody
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	if err := validCheckCount(len(body.Checks)); err != nil {
		writeErr(w, err)
		return
	}
	out := accessReviewResult{Results: make([]accessAnswer, len(body.Checks))}
	if id := c.rt.Identity(); id != nil {
		out.Enforced, out.User = true, id.User
	}
	for i, q := range body.Checks {
		if err := validCheck(q); err != nil {
			writeErr(w, err)
			return
		}
		allowed, err := c.rt.Allowed(r.Context(), q)
		if err != nil {
			plugin.WriteK8sError(w, err)
			return
		}
		out.Results[i].Allowed = allowed
	}
	plugin.WriteJSON(w, out)
}

// validCheckCount refuses an access review of n checks unless 1 ≤ n ≤
// maxAccessChecks.
func validCheckCount(n int) error {
	if n == 0 || n > maxAccessChecks {
		return badRequest(reasonTooManyChecks, reason.Params{"max": maxAccessChecks})
	}
	return nil
}

// validCheck refuses a check without a verb or a resource.
func validCheck(q kube.AccessCheck) error {
	if q.Verb == "" || q.Resource == "" {
		return badRequest(reason.FieldRequired, reason.Params{"field": "checks[].verb, checks[].resource"})
	}
	return nil
}
