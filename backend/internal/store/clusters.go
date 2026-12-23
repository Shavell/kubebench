package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"kubebench/internal/reason"
)

// Cluster is one inventory entry. The struct is comparable, which lets the
// runtime cache detect changed records.
type Cluster struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Source string `json:"source"` // SourceKubeconfig | SourceInCluster | SourceAddress
	// Origin is how the cluster was added (an Origin constant); "" stores
	// the default of its Source (OriginUnknown for a kubeconfig).
	Origin      string `json:"origin"`
	Kubeconfig  string `json:"-"` // full YAML content, never serialized
	Context     string `json:"context,omitempty"`
	Address     string `json:"address,omitempty"`
	ReadOnly    bool   `json:"readOnly"`
	Environment string `json:"environment"` // "" | development | staging | production
	// Credentials are per-cluster cloud credentials (cloudauth.Credentials
	// as JSON, "" for none), never serialized.
	Credentials string `json:"-"`
	// AllowedNamespaces are the namespaces the UI offers when the
	// credential cannot list namespaces (§7.16), comma-separated ("" =
	// detect them); see Namespaces. A UI list, not a security boundary.
	// A string keeps the struct comparable.
	AllowedNamespaces string `json:"-"`
	// Impersonation: whether and how requests of KubeBench users are sent
	// to the cluster as those users (§7.20); the zero value is off.
	Impersonation Impersonation `json:"-"`
}

// UserCluster is a cluster visible to a user with the user's effective
// role on it (RoleAdmin for global admins, else the assignment role).
type UserCluster struct {
	Cluster
	Role string
}

// Assignment grants a user a role on a cluster.
type Assignment struct {
	UserID      int64
	ClusterID   int64
	ClusterName string
	Role        string // ClusterRoleViewer | ClusterRoleOperator
}

const clusterColumns = `c.id, c.name, c.source, c.kubeconfig, c.context, c.address, c.read_only, c.environment, c.credentials, c.allowed_namespaces, c.origin, c.impersonation`

func scanCluster(row interface{ Scan(...any) error }, extra ...any) (*Cluster, error) {
	var c Cluster
	var kubeconfig, context, address sql.NullString
	var impersonation string
	dest := append([]any{&c.ID, &c.Name, &c.Source, &kubeconfig, &context, &address, &c.ReadOnly, &c.Environment, &c.Credentials, &c.AllowedNamespaces, &c.Origin, &impersonation}, extra...)
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	c.Kubeconfig, c.Context, c.Address = kubeconfig.String, context.String, address.String
	var err error
	if c.Impersonation, err = decodeImpersonation(impersonation); err != nil {
		return nil, fmt.Errorf("impersonation settings of cluster %q: %w", c.Name, err)
	}
	return &c, nil
}

func (s *Store) AddCluster(c Cluster) (int64, error) {
	if c.Origin == "" {
		c.Origin = defaultOrigin(c.Source)
	}
	impersonation, err := encodeImpersonation(c.Impersonation)
	if err != nil {
		return 0, err
	}
	res, err := s.db.Exec(
		`INSERT INTO clusters (name, source, kubeconfig, context, address, read_only, environment, credentials, allowed_namespaces,
		                       origin, impersonation)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.Name, c.Source, c.Kubeconfig, c.Context, c.Address, boolInt(c.ReadOnly), c.Environment, c.Credentials,
		c.AllowedNamespaces, c.Origin, impersonation,
	)
	if err != nil {
		return 0, conflictErr(err, reasonClusterExists, reason.Params{"name": c.Name})
	}
	return res.LastInsertId()
}

// defaultOrigin is the origin of a cluster added without one.
func defaultOrigin(source string) string {
	switch source {
	case SourceInCluster:
		return OriginInCluster
	case SourceAddress:
		return OriginAddress
	}
	return OriginUnknown
}

// ServerOwned reports whether the cluster's kubeconfig is one of the
// server's own files (added by path or seeded from KUBECONFIG), which the
// server trusts like its own configuration.
func (c Cluster) ServerOwned() bool {
	return c.Source == SourceKubeconfig && (c.Origin == OriginPath || c.Origin == OriginEnvironment)
}

// AdoptEnvironmentKubeconfig marks kubeconfig clusters of unknown origin
// whose stored content is exactly content (the server's KUBECONFIG, merged
// as at seeding) as seeded from it, and returns how many it marked. Rows
// stored before the origin was recorded get it back this way when the
// server still reads the same files.
func (s *Store) AdoptEnvironmentKubeconfig(content string) (int64, error) {
	res, err := s.db.Exec(`UPDATE clusters SET origin = ? WHERE source = ? AND origin = ? AND kubeconfig = ?`,
		OriginEnvironment, SourceKubeconfig, OriginUnknown, content)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) GetCluster(id int64) (*Cluster, error) {
	return scanCluster(s.db.QueryRow(`SELECT `+clusterColumns+` FROM clusters c WHERE c.id = ?`, id))
}

func (s *Store) ClusterByName(name string) (*Cluster, error) {
	return scanCluster(s.db.QueryRow(`SELECT `+clusterColumns+` FROM clusters c WHERE c.name = ?`, name))
}

// ClusterNames is the set of the inventory's cluster names.
func (s *Store) ClusterNames() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT name FROM clusters`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names[name] = true
	}
	return names, rows.Err()
}

// ListClusters returns every cluster for admins and the assigned ones
// otherwise, each with the user's effective role.
func (s *Store) ListClusters(user *User) ([]UserCluster, error) {
	query := `SELECT ` + clusterColumns + `, 'admin' FROM clusters c ORDER BY c.id`
	var args []any
	if !user.IsAdmin() {
		query = `SELECT ` + clusterColumns + `, uc.role FROM clusters c
		         JOIN user_clusters uc ON uc.cluster_id = c.id
		         WHERE uc.user_id = ? ORDER BY c.id`
		args = append(args, user.ID)
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UserCluster{}
	for rows.Next() {
		var role string
		c, err := scanCluster(rows, &role)
		if err != nil {
			return nil, err
		}
		out = append(out, UserCluster{Cluster: *c, Role: role})
	}
	return out, rows.Err()
}

// ClusterRole is the user's effective role on a cluster, "" without access.
func (s *Store) ClusterRole(user *User, clusterID int64) (string, error) {
	if user.IsAdmin() {
		return RoleAdmin, nil
	}
	var role string
	err := s.db.QueryRow(
		`SELECT role FROM user_clusters WHERE user_id = ? AND cluster_id = ?`, user.ID, clusterID,
	).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return role, err
}

// ClusterUpdate holds the fields of a partial cluster update; nil fields
// are left unchanged.
type ClusterUpdate struct {
	Name        *string
	ReadOnly    *bool
	Environment *string
	Credentials *string // "" removes them
	// AllowedNamespaces replaces the list; an empty list clears it.
	AllowedNamespaces *[]string
	// Impersonation replaces the impersonation settings (§7.20).
	Impersonation *Impersonation
	// ExpectedImpersonation guards a partial edit merged with earlier settings.
	ExpectedImpersonation *Impersonation
}

// ErrImpersonationChanged reports a concurrent edit during a partial update.
var ErrImpersonationChanged = errors.New("the impersonation settings changed")

// UpdateCluster applies u to cluster id; see UpdateClusterAndMappings.
func (s *Store) UpdateCluster(id int64, u ClusterUpdate) error {
	_, err := s.UpdateClusterAndMappings(id, u)
	return err
}

// Reason of a rename that would merge group mappings.
var reasonRenameMappingConflict = reason.Define("clusters.rename_mapping_conflict",
	"group mappings for cluster \"{{name}}\" already exist for the groups {{groups}}: change or delete them before renaming the cluster to that name")

// UpdateClusterAndMappings applies u to cluster id. Group mappings name
// their cluster, so a rename moves the mappings of the old name to the new
// one in the same transaction and reports how many moved: the groups keep
// their access. Mappings defined ahead for the new name then apply to the
// cluster; one that repeats a moved mapping's group and source is a
// conflict (ErrConflict, naming the groups) and nothing changes.
func (s *Store) UpdateClusterAndMappings(id int64, u ClusterUpdate) (int64, error) {
	var sets []string
	var args []any
	if u.Name != nil {
		sets, args = append(sets, "name = ?"), append(args, *u.Name)
	}
	if u.ReadOnly != nil {
		sets, args = append(sets, "read_only = ?"), append(args, boolInt(*u.ReadOnly))
	}
	if u.Environment != nil {
		sets, args = append(sets, "environment = ?"), append(args, *u.Environment)
	}
	if u.Credentials != nil {
		sets, args = append(sets, "credentials = ?"), append(args, *u.Credentials)
	}
	if u.AllowedNamespaces != nil {
		sets, args = append(sets, "allowed_namespaces = ?"), append(args, JoinNamespaces(*u.AllowedNamespaces))
	}
	if u.Impersonation != nil {
		stored, err := encodeImpersonation(*u.Impersonation)
		if err != nil {
			return 0, err
		}
		sets, args = append(sets, "impersonation = ?"), append(args, stored)
	}
	if len(sets) == 0 {
		_, err := s.GetCluster(id)
		return 0, err
	}
	query := `UPDATE clusters SET ` + strings.Join(sets, ", ") + ` WHERE id = ?`
	args = append(args, id)
	if u.ExpectedImpersonation != nil {
		expected, err := encodeImpersonation(*u.ExpectedImpersonation)
		if err != nil {
			return 0, err
		}
		query += ` AND impersonation = ?`
		args = append(args, expected)
	}
	var moved int64
	err := s.withTx(func(tx *sql.Tx) error {
		var oldName string
		if err := tx.QueryRow(`SELECT name FROM clusters WHERE id = ?`, id).Scan(&oldName); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		res, err := tx.Exec(query, args...)
		if err != nil {
			if u.Name != nil {
				return conflictErr(err, reasonClusterExists, reason.Params{"name": *u.Name})
			}
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			if u.ExpectedImpersonation != nil {
				return ErrImpersonationChanged
			}
			return ErrNotFound
		}
		if u.Name == nil || *u.Name == oldName {
			return nil
		}
		moved, err = moveMappings(tx, oldName, *u.Name)
		return err
	})
	if err != nil {
		return 0, err
	}
	return moved, nil
}

// moveMappings points the group mappings of cluster name from at to.
func moveMappings(tx *sql.Tx, from, to string) (int64, error) {
	rows, err := tx.Query(`
SELECT DISTINCT o.group_name FROM auth_group_mappings o
  JOIN auth_group_mappings n
    ON n.cluster = ? AND n.source = o.source AND n.group_name = o.group_name COLLATE NOCASE
 WHERE o.cluster = ?
 ORDER BY o.group_name COLLATE NOCASE`, to, from)
	if err != nil {
		return 0, err
	}
	var clashes []string
	for rows.Next() {
		var group string
		if err := rows.Scan(&group); err != nil {
			rows.Close()
			return 0, err
		}
		clashes = append(clashes, group)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(clashes) > 0 {
		return 0, reason.Wrap(ErrConflict, reasonRenameMappingConflict,
			reason.Params{"name": to, "groups": strings.Join(clashes, ", ")})
	}
	res, err := tx.Exec(`UPDATE auth_group_mappings SET cluster = ?, updated_at = ? WHERE cluster = ?`, to, now(), from)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteCluster removes a cluster; see DeleteClusterAndMappings.
func (s *Store) DeleteCluster(id int64) error {
	_, err := s.DeleteClusterAndMappings(id)
	return err
}

// DeleteClusterAndMappings removes a cluster, its assignments and the
// group mappings that name it, clears it as anyone's active cluster and
// reports how many mappings it deleted. Mappings name their cluster, so
// leaving them would grant a cluster added later under the same name to
// the deleted one's groups.
func (s *Store) DeleteClusterAndMappings(id int64) (int64, error) {
	var deleted int64
	err := s.withTx(func(tx *sql.Tx) error {
		var name string
		if err := tx.QueryRow(`SELECT name FROM clusters WHERE id = ?`, id).Scan(&name); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if _, err := tx.Exec(`UPDATE users SET active_cluster_id = NULL WHERE active_cluster_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM clusters WHERE id = ?`, id); err != nil {
			return err
		}
		res, err := tx.Exec(`DELETE FROM auth_group_mappings WHERE cluster = ?`, name)
		if err != nil {
			return err
		}
		deleted, err = res.RowsAffected()
		return err
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

// Assignments lists every assignment, ordered by user then cluster.
func (s *Store) Assignments() ([]Assignment, error) {
	rows, err := s.db.Query(`SELECT uc.user_id, uc.cluster_id, c.name, uc.role
	                         FROM user_clusters uc JOIN clusters c ON c.id = uc.cluster_id
	                         ORDER BY uc.user_id, c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Assignment{}
	for rows.Next() {
		var a Assignment
		if err := rows.Scan(&a.UserID, &a.ClusterID, &a.ClusterName, &a.Role); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// SetAssignments replaces all of a user's assignments. Unknown users or
// clusters yield ErrNotFound; invalid roles are rejected.
func (s *Store) SetAssignments(userID int64, assignments []Assignment) error {
	for _, a := range assignments {
		if !ValidClusterRole(a.Role) {
			return fmt.Errorf("invalid cluster role %q", a.Role)
		}
	}
	return s.withTx(func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM users WHERE id = ?`, userID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return fmt.Errorf("user %d: %w", userID, ErrNotFound)
		}
		if _, err := tx.Exec(`DELETE FROM user_clusters WHERE user_id = ?`, userID); err != nil {
			return err
		}
		for _, a := range assignments {
			_, err := tx.Exec(
				`INSERT INTO user_clusters (user_id, cluster_id, role) VALUES (?, ?, ?)
				 ON CONFLICT (user_id, cluster_id) DO UPDATE SET role = excluded.role`,
				userID, a.ClusterID, a.Role,
			)
			if isForeignKeyViolation(err) {
				return fmt.Errorf("cluster %d: %w", a.ClusterID, ErrNotFound)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// Namespaces returns the cluster's allowed namespaces as a list (nil when
// none are set).
func (c Cluster) Namespaces() []string {
	if c.AllowedNamespaces == "" {
		return nil
	}
	return strings.Split(c.AllowedNamespaces, ",")
}

// JoinNamespaces is the stored form of an allowed-namespaces list. Names
// are validated by the caller (a namespace name has no comma).
func JoinNamespaces(names []string) string { return strings.Join(names, ",") }
