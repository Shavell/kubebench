package kube

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"k8s.io/client-go/rest"

	"kubebench/internal/reason"
	"kubebench/internal/store"
)

// The Kubernetes identity a user is impersonated as (§7.20): how a
// KubeBench user maps to it, and the prefixes of the settings.

// RoleGroupPrefix starts the group that carries a user's KubeBench role on
// the cluster (Impersonation.RoleGroup): kubebench:role:viewer, …:operator
// or …:admin. Groups starting with it (any case) are KubeBench's own: an
// identity provider's group of that name is left out, whether or not
// RoleGroup is set, since the cluster's RBAC grants KubeBench's roles to
// them.
const RoleGroupPrefix = "kubebench:role:"

// SourceExtraKey is the extra field that says where the account comes from
// (Impersonation.SourceExtra).
const SourceExtraKey = "kubebench.io/source"

// reservedPrefix starts the users and groups of the cluster itself
// (system:masters, system:serviceaccount:…, system:node:…). KubeBench never
// impersonates them: an identity provider's group named system:masters
// would otherwise make its members cluster administrators.
const reservedPrefix = "system:"

// Bounds of the identity.
const (
	// MaxImpersonationPrefix bounds the prefixes of the settings.
	MaxImpersonationPrefix = 64
	// maxImpersonatedGroups bounds the groups one request carries; more
	// are left out (RBAC only grants, so a missing group only takes
	// permissions away).
	maxImpersonatedGroups = 256
	// maxGroupName bounds one group name; longer ones are left out.
	maxGroupName = 256
)

var (
	reasonImpersonationReserved = reason.Define("impersonation.reserved_user",
		"KubeBench does not impersonate the Kubernetes user \"{{user}}\": names starting with system: belong to the cluster itself")
	reasonImpersonationUnprintable = reason.Define("impersonation.unprintable_user",
		"KubeBench does not impersonate the Kubernetes user \"{{user}}\": names must not contain white space or control characters")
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

// ValidateGroupPrefix checks the group prefix of the impersonation
// settings: ValidatePrefix, and not RoleGroupPrefix, which would make every
// group of an identity provider one of KubeBench's role groups.
func ValidateGroupPrefix(field, value string) error {
	if err := ValidatePrefix(field, value); err != nil {
		return err
	}
	if strings.HasPrefix(strings.ToLower(value), RoleGroupPrefix) {
		return reason.New(ReasonImpersonationPrefix, reason.Params{"field": field, "value": value,
			"detail": "kubebench:role: is reserved for the groups of KubeBench's roles"})
	}
	return nil
}

// reservedGroup reports a group KubeBench never takes from an identity
// provider: the cluster's own (system:) and KubeBench's role groups.
func reservedGroup(g string) bool {
	g = strings.ToLower(g)
	return strings.HasPrefix(g, reservedPrefix) || strings.HasPrefix(g, RoleGroupPrefix)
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
// printable) are left out, and so are the external groups that would start
// with RoleGroupPrefix; a user name that would start with system: is
// refused. The API server adds system:authenticated itself.
func IdentityFor(settings store.Impersonation, s Subject) (*Identity, error) {
	prefix := settings.UserPrefix
	external := s.Source != "" && s.Source != store.UserSourceLocal
	if external {
		prefix = settings.ExternalUserPrefix
	}
	id := &Identity{User: prefix + s.Username}
	if s.Username == "" || strings.HasPrefix(strings.ToLower(id.User), reservedPrefix) {
		return nil, reason.New(reasonImpersonationReserved, reason.Params{"user": id.User})
	}
	if !printableName(id.User) {
		return nil, reason.New(reasonImpersonationUnprintable, reason.Params{"user": id.User})
	}
	groups := map[string]bool{}
	if external {
		for _, g := range s.Groups {
			if g := settings.GroupPrefix + g; !reservedGroup(g) {
				groups[g] = true
			}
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
