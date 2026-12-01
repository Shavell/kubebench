package store

import "encoding/json"

// Impersonation are a cluster's impersonation settings (§7.20). When
// Enabled, every request a user makes on the cluster carries Kubernetes
// impersonation of that user; background work keeps the stored
// credential. Only comparable fields, so Cluster stays comparable.
type Impersonation struct {
	Enabled bool `json:"enabled"`
	// UserPrefix is put before the names of local users
	// (DefaultImpersonationUserPrefix when the settings are created).
	UserPrefix string `json:"userPrefix"`
	// ExternalUserPrefix is put before the names of OIDC and LDAP users
	// ("" = their name as the identity provider gives it).
	ExternalUserPrefix string `json:"externalUserPrefix"`
	// GroupPrefix is put before the groups of OIDC and LDAP users.
	GroupPrefix string `json:"groupPrefix"`
	// RoleGroup also sends the user's KubeBench role on the cluster as
	// the group kubebench:role:<role>.
	RoleGroup bool `json:"roleGroup"`
	// SourceExtra also sends where the account comes from (local, oidc,
	// ldap) as the extra field kubebench.io/source.
	SourceExtra bool `json:"sourceExtra"`
}

// DefaultImpersonationUserPrefix keeps local KubeBench users apart from
// the cluster's own users of the same name.
const DefaultImpersonationUserPrefix = "kubebench:"

// encodeImpersonation is the stored form of settings: "" when they are the
// zero value (impersonation never configured).
func encodeImpersonation(settings Impersonation) (string, error) {
	if settings == (Impersonation{}) {
		return "", nil
	}
	data, err := json.Marshal(settings)
	return string(data), err
}

func decodeImpersonation(stored string) (Impersonation, error) {
	var settings Impersonation
	if stored == "" {
		return settings, nil
	}
	err := json.Unmarshal([]byte(stored), &settings)
	return settings, err
}
