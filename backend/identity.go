package main

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"kubebench/internal/config"
	"kubebench/internal/store"
)

// seedGroupMappings stores the group mappings of KUBEBENCH_AUTH_GROUP_MAPPINGS
// on the first start that has them (§3.6); from then on admins manage the
// mappings in Settings > Authentication. The seeding is audited. An
// invalid mapping is a configuration error. A later change of the
// variable, removing it included, changes nothing: the start then logs a
// warning (warnMappingsDrift).
func seedGroupMappings(cfg *config.Config, st *store.Store) error {
	mappings := configuredMappings(cfg)
	if len(mappings) > 0 {
		seeded, err := st.SeedGroupMappings(mappings)
		if err != nil {
			return &configError{key: "KUBEBENCH_AUTH_GROUP_MAPPINGS", msg: err.Error()}
		}
		if seeded {
			log.Printf("[auth] seeded %d group mappings from KUBEBENCH_AUTH_GROUP_MAPPINGS", len(mappings))
			return st.InsertAudit(store.AuditEntry{
				Username: "kubebench",
				Action:   "auth.mappings.seed",
				Target:   "mapping",
				Detail:   fmt.Sprintf(`{"count":%d}`, len(mappings)),
			})
		}
	}
	warnMappingsDrift(st, mappings)
	return nil
}

// configuredMappings are the mappings of KUBEBENCH_AUTH_GROUP_MAPPINGS.
func configuredMappings(cfg *config.Config) []store.GroupMapping {
	mappings := make([]store.GroupMapping, 0, len(cfg.Auth.Mappings))
	for _, m := range cfg.Auth.Mappings {
		mappings = append(mappings, store.GroupMapping{Group: m.Group, Source: m.Source, Role: m.Role, Cluster: m.Cluster})
	}
	return mappings
}

// maxDriftListed bounds the mappings a drift warning lists.
const maxDriftListed = 20

// warnMappingsDrift logs a warning when the configured mappings are not
// those that were seeded, naming the configured mappings that are not
// stored (never the whole store).
func warnMappingsDrift(st *store.Store, configured []store.GroupMapping) {
	d, err := st.GroupMappingsDrift(configured)
	if err != nil {
		log.Printf("[auth] cannot compare KUBEBENCH_AUTH_GROUP_MAPPINGS with the stored group mappings: %v", err)
		return
	}
	if d == nil {
		return
	}
	what := "changed after it was seeded on " + d.SeededAt.Format(time.DateOnly)
	if !d.Changed {
		what = "names mappings that are not stored (it was seeded on " + d.SeededAt.Format(time.DateOnly) + ")"
	}
	counts := fmt.Sprintf("%d configured, %d stored", d.Configured, d.Stored)
	if len(d.Missing) > 0 {
		listed := make([]string, 0, min(len(d.Missing), maxDriftListed))
		for _, m := range d.Missing[:min(len(d.Missing), maxDriftListed)] {
			data, _ := json.Marshal(config.MappingSeed{Group: m.Group, Source: m.Source, Role: m.Role, Cluster: m.Cluster})
			listed = append(listed, string(data))
		}
		counts += "; not stored: " + strings.Join(listed, ", ")
		if more := len(d.Missing) - len(listed); more > 0 {
			counts += fmt.Sprintf(" and %d more", more)
		}
	}
	log.Printf("[auth] WARNING: KUBEBENCH_AUTH_GROUP_MAPPINGS %s; the change is ignored; manage the group mappings in Settings > Authentication (%s)", what, counts)
}

// logIdentityConfig reports the external sign-in setup at startup, never
// its secrets.
func logIdentityConfig(cfg *config.Config) {
	if o := cfg.Auth.OIDC; o != nil {
		log.Printf("[auth] OIDC sign-in with %s (client %s)", o.Issuer, o.ClientID)
		if cfg.PublicURL == "" {
			log.Printf("[auth] KUBEBENCH_PUBLIC_URL is not set: the OIDC redirect URL is derived from each request's host")
		}
	}
	if l := cfg.Auth.LDAP; l != nil {
		log.Printf("[auth] %s sign-in with %s (%s, users under %s)", l.Name, l.URL, l.Type, l.UserBaseDN)
		switch {
		case !l.TLS():
			log.Printf("[auth] WARNING: %s is not encrypted: directory passwords cross the network in plain text; use ldaps:// or KUBEBENCH_LDAP_START_TLS=true", l.URL)
		case l.InsecureSkipVerify:
			log.Printf("[auth] WARNING: KUBEBENCH_LDAP_INSECURE_SKIP_VERIFY is on: the directory's certificate is not verified and anyone on the network path can read the passwords; set KUBEBENCH_LDAP_CA_FILE instead")
		}
	}
	if cfg.Auth.External() {
		log.Printf("[auth] local accounts keep working; the last local admin cannot be removed (break-glass)")
	}
}
