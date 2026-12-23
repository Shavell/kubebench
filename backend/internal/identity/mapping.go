package identity

import (
	"slices"
	"strings"

	"kubebench/internal/store"
)

// Grants is what a user's groups grant through the group mappings.
type Grants struct {
	Admin bool
	// Clusters maps cluster IDs to store.ClusterRoleViewer or
	// store.ClusterRoleOperator; when several mappings name a cluster, the
	// strongest role wins. Only mappings bound to a cluster count.
	Clusters map[int64]string
	// Names are the names of the clusters in Clusters, as the mappings
	// were read.
	Names map[int64]string
	// Pending maps the names of pending mappings that applied (§3.6) to the
	// strongest role they name. They grant nothing.
	Pending map[string]string
	// Matched are the IDs of the mappings that applied, in mapping order,
	// pending ones included.
	Matched []int64
}

// Any reports whether the grants give any access: the admin role, or a
// role on a cluster. Pending mappings give nothing.
func (g Grants) Any() bool { return g.Admin || len(g.Clusters) > 0 }

// Role is the global store role the grants give.
func (g Grants) Role() string {
	if g.Admin {
		return store.RoleAdmin
	}
	return store.RoleUser
}

// Resolve applies the mappings to the groups a provider of source reported.
// Groups match case-insensitively and exactly (LDAP DNs and IdP group
// names alike); a mapping with an empty source applies to every provider.
func Resolve(source string, groups []string, mappings []store.GroupMapping) Grants {
	g := Grants{Clusters: map[int64]string{}, Names: map[int64]string{}, Pending: map[string]string{}}
	for _, m := range mappings {
		if m.Source != "" && m.Source != source {
			continue
		}
		if !slices.ContainsFunc(groups, func(group string) bool { return strings.EqualFold(group, m.Group) }) {
			continue
		}
		g.Matched = append(g.Matched, m.ID)
		switch {
		case m.Role == store.RoleAdmin:
			g.Admin = true
		case m.Pending():
			if g.Pending[m.Cluster] != store.ClusterRoleOperator {
				g.Pending[m.Cluster] = m.Role
			}
		default:
			if g.Clusters[m.ClusterID] != store.ClusterRoleOperator {
				g.Clusters[m.ClusterID] = m.Role
			}
			g.Names[m.ClusterID] = m.Cluster
		}
	}
	return g
}
