package store

import (
	"cmp"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"kubebench/internal/reason"
)

// GroupMapping grants the members of an identity provider group the
// global admin role or a role on one cluster (§3.6).
type GroupMapping struct {
	ID    int64
	Group string
	// Source limits the mapping to the groups of one provider
	// (UserSourceOIDC or UserSourceLDAP); "" applies to every provider.
	Source string
	// Role is RoleAdmin (global) or ClusterRoleOperator/ClusterRoleViewer
	// on Cluster.
	Role    string
	Cluster string // cluster name; "" for RoleAdmin
}

// maxGroupLen bounds a mapping's group (LDAP DNs can be long).
const maxGroupLen = 512

// settingMappingsSeeded records that the configured mappings were seeded,
// so that mappings an admin deleted later stay deleted.
const settingMappingsSeeded = "auth.mappings.seeded"

// settingMappingsSeededHash is the fingerprint (MappingsFingerprint) of
// the configured mappings that were seeded, so that a later change of the
// configuration, which is ignored, can be reported. Databases seeded
// before v0.13 have none.
const settingMappingsSeededHash = "auth.mappings.seededHash"

// Normalize trims the group and cluster names.
func (m GroupMapping) Normalize() GroupMapping {
	m.Group, m.Cluster = strings.TrimSpace(m.Group), strings.TrimSpace(m.Cluster)
	return m
}

// Reasons of invalid group mappings (§3.3).
var (
	reasonMappingGroup      = reason.Define("mappings.group_required", "the group is required")
	reasonMappingGroupLong  = reason.Define("mappings.group_too_long", "the group is at most {{max}} characters")
	reasonMappingSource     = reason.Define("mappings.invalid_source", "invalid source \"{{source}}\": use oidc, ldap or nothing for every provider")
	reasonMappingAdmin      = reason.Define("mappings.admin_cluster", "an admin mapping applies to every cluster: leave the cluster empty")
	reasonMappingRole       = reason.Define("mappings.invalid_role", "invalid role \"{{role}}\": use admin, operator or viewer")
	reasonMappingCluster    = reason.Define("mappings.cluster_required", "an operator or viewer mapping needs a cluster")
	reasonMappingDuplicated = reason.Define("mappings.exists", "group \"{{group}}\" already has a mapping for this cluster")
)

// Validate checks a normalized mapping's fields; the error carries its
// reason code.
func (m GroupMapping) Validate() error {
	switch {
	case m.Group == "":
		return reason.New(reasonMappingGroup, nil)
	case len(m.Group) > maxGroupLen:
		return reason.New(reasonMappingGroupLong, reason.Params{"max": maxGroupLen})
	case m.Source != "" && !ValidExternalSource(m.Source):
		return reason.New(reasonMappingSource, reason.Params{"source": m.Source})
	case m.Role == RoleAdmin && m.Cluster != "":
		return reason.New(reasonMappingAdmin, nil)
	case m.Role != RoleAdmin && !ValidClusterRole(m.Role):
		return reason.New(reasonMappingRole, reason.Params{"role": m.Role})
	case m.Role != RoleAdmin && m.Cluster == "":
		return reason.New(reasonMappingCluster, nil)
	}
	return nil
}

const mappingColumns = `id, group_name, source, role, cluster`

func scanMapping(row interface{ Scan(...any) error }) (*GroupMapping, error) {
	var m GroupMapping
	if err := row.Scan(&m.ID, &m.Group, &m.Source, &m.Role, &m.Cluster); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &m, nil
}

// ListGroupMappings returns every mapping, ordered by group.
func (s *Store) ListGroupMappings() ([]GroupMapping, error) {
	rows, err := s.db.Query(`SELECT ` + mappingColumns + ` FROM auth_group_mappings
	                         ORDER BY group_name COLLATE NOCASE, source, role, cluster`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GroupMapping{}
	for rows.Next() {
		m, err := scanMapping(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, rows.Err()
}

func (s *Store) GetGroupMapping(id int64) (*GroupMapping, error) {
	return scanMapping(s.db.QueryRow(`SELECT `+mappingColumns+` FROM auth_group_mappings WHERE id = ?`, id))
}

// CreateGroupMapping stores a mapping; one that repeats the group (in any
// case), source and cluster of another fails with ErrConflict.
func (s *Store) CreateGroupMapping(m GroupMapping) (int64, error) {
	m = m.Normalize()
	if err := m.Validate(); err != nil {
		return 0, err
	}
	return insertMapping(s.db, m)
}

type execer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func insertMapping(db execer, m GroupMapping) (int64, error) {
	t := now()
	res, err := db.Exec(
		`INSERT INTO auth_group_mappings (group_name, source, role, cluster, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		m.Group, m.Source, m.Role, m.Cluster, t, t,
	)
	if err != nil {
		return 0, conflictErr(err, reasonMappingDuplicated, reason.Params{"group": m.Group})
	}
	return res.LastInsertId()
}

// UpdateGroupMapping replaces the fields of mapping m.ID.
func (s *Store) UpdateGroupMapping(m GroupMapping) error {
	m = m.Normalize()
	if err := m.Validate(); err != nil {
		return err
	}
	err := affectedOne(s.db.Exec(
		`UPDATE auth_group_mappings SET group_name = ?, source = ?, role = ?, cluster = ?, updated_at = ?
		 WHERE id = ?`,
		m.Group, m.Source, m.Role, m.Cluster, now(), m.ID,
	))
	return conflictErr(err, reasonMappingDuplicated, reason.Params{"group": m.Group})
}

func (s *Store) DeleteGroupMapping(id int64) error {
	return affectedOne(s.db.Exec(`DELETE FROM auth_group_mappings WHERE id = ?`, id))
}

// SeedGroupMappings stores the configured mappings once per database and
// reports whether it did: after the first time it does nothing, so that
// later edits by admins win. Mappings that already exist are skipped.
func (s *Store) SeedGroupMappings(mappings []GroupMapping) (bool, error) {
	for i, m := range mappings {
		mappings[i] = m.Normalize()
		if err := mappings[i].Validate(); err != nil {
			return false, fmt.Errorf("mapping of group %q: %w", m.Group, err)
		}
	}
	seeded := false
	err := s.withTx(func(tx *sql.Tx) error {
		var done int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM app_settings WHERE key = ?`, settingMappingsSeeded).Scan(&done); err != nil {
			return err
		}
		if done > 0 {
			return nil
		}
		for _, m := range mappings {
			if _, err := insertMapping(tx, m); err != nil && !errors.Is(err, ErrConflict) {
				return err
			}
		}
		t := now()
		if _, err := tx.Exec(`INSERT INTO app_settings (key, value, updated_at) VALUES (?, 'true', ?), (?, ?, ?)
		                      ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
			settingMappingsSeeded, t, settingMappingsSeededHash, MappingsFingerprint(mappings), t); err != nil {
			return err
		}
		seeded = true
		return nil
	})
	return seeded, err
}

// mappingKey identifies a mapping as the store's uniqueness does: the
// group ignoring case, the source, the role and the cluster.
func mappingKey(m GroupMapping) [4]string {
	m = m.Normalize()
	return [4]string{strings.ToLower(m.Group), m.Source, m.Role, m.Cluster}
}

// MappingsFingerprint identifies a set of configured mappings, whatever
// their order, spacing, group case or repetitions.
func MappingsFingerprint(mappings []GroupMapping) string {
	keys := make([][4]string, 0, len(mappings))
	for _, m := range mappings {
		keys = append(keys, mappingKey(m))
	}
	slices.SortFunc(keys, func(a, b [4]string) int { return slices.Compare(a[:], b[:]) })
	data, _ := json.Marshal(slices.Compact(keys))
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// MappingsDrift tells how the configured mappings differ from those that
// were seeded, which they no longer change (§3.6).
type MappingsDrift struct {
	// SeededAt is when the configured mappings were seeded.
	SeededAt time.Time
	// Changed is true when the configured set is not the seeded one;
	// false for databases seeded before the fingerprint was kept, whose
	// drift is only that configured mappings are missing.
	Changed bool
	// Configured and Stored count the configured and stored mappings.
	Configured, Stored int
	// Missing are the configured mappings the store lacks, normalized and
	// ordered by group.
	Missing []GroupMapping
}

// GroupMappingsDrift compares the configured mappings with what was seeded
// from them: nil before the first seeding and while they are unchanged.
// Mappings added, changed or deleted by admins are not a drift.
func (s *Store) GroupMappingsDrift(configured []GroupMapping) (*MappingsDrift, error) {
	var seededAt time.Time
	err := s.db.QueryRow(`SELECT updated_at FROM app_settings WHERE key = ?`, settingMappingsSeeded).Scan(&seededAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	hash, known, err := s.AppSetting(settingMappingsSeededHash)
	if err != nil {
		return nil, err
	}
	stored, err := s.ListGroupMappings()
	if err != nil {
		return nil, err
	}
	have := map[[4]string]bool{}
	for _, m := range stored {
		have[mappingKey(m)] = true
	}
	d := &MappingsDrift{SeededAt: seededAt, Configured: len(configured), Stored: len(stored)}
	d.Changed = known && hash != MappingsFingerprint(configured)
	for _, m := range configured {
		if k := mappingKey(m); !have[k] {
			have[k] = true // once
			n := m.Normalize()
			n.ID = 0
			d.Missing = append(d.Missing, n)
		}
	}
	slices.SortFunc(d.Missing, func(a, b GroupMapping) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Group), strings.ToLower(b.Group)),
			cmp.Compare(a.Source, b.Source), cmp.Compare(a.Role, b.Role), cmp.Compare(a.Cluster, b.Cluster))
	})
	if !d.Changed && (known || len(d.Missing) == 0) {
		return nil, nil
	}
	return d, nil
}
