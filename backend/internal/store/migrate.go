package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// migrations upgrade the schema one version at a time: step i produces
// schema version i+1, recorded in PRAGMA user_version inside the same
// transaction. Never edit a released step; append a new one.
var migrations = []func(tx *sql.Tx) error{
	migrateV1,
	migrateV2,
	migrateV3,
	migrateV4,
	migrateV5,
	migrateV6,
	migrateV7,
	migrateV8,
	migrateV9,
	migrateV10,
	migrateV11,
}

// migrate brings the database at path to the latest schema. A database
// with data is first copied next to itself (backupBeforeMigration): an
// older release cannot open the migrated schema, so the copy is the way
// back to it.
func (s *Store) migrate(path string, opts Options) error {
	latest := len(migrations)
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version > latest {
		return fmt.Errorf("database schema v%d is newer than this KubeBench supports (v%d); upgrade KubeBench",
			version, latest)
	}
	if version < latest {
		hasData, err := s.hasData(version)
		if err != nil {
			return err
		}
		switch {
		case !hasData:
		case opts.SkipMigrationBackup:
			log.Printf("[store] migrating %s from schema v%d to v%d without a backup (KUBEBENCH_SKIP_MIGRATION_BACKUP)",
				path, version, latest)
		default:
			if err := s.backupBeforeMigration(path, version, latest); err != nil {
				return fmt.Errorf("back up the database before migrating it from schema v%d to v%d: %w; "+
					"free disk space or make the directory writable, or set KUBEBENCH_SKIP_MIGRATION_BACKUP=true "+
					"to migrate without a backup", version, latest, err)
			}
		}
	}
	for v := version; v < latest; v++ {
		err := s.withTx(func(tx *sql.Tx) error {
			if err := migrations[v](tx); err != nil {
				return err
			}
			_, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, v+1))
			return err
		})
		if err != nil {
			return fmt.Errorf("migrate schema to v%d: %w", v+1, err)
		}
	}
	return nil
}

// hasData reports whether a database at schema version holds anything
// worth a backup: every versioned database does, and so does a v0.4 one,
// which has its tables but no user_version.
func (s *Store) hasData(version int) (bool, error) {
	if version > 0 {
		return true, nil
	}
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'users'`).Scan(&n)
	return n > 0, err
}

// keptBackups is how many pre-migration backups of a database are kept.
const keptBackups = 2

// backupName is the file a database at path is copied to before it is
// migrated from schema version from to version to.
func backupName(path string, from, to int) string {
	return fmt.Sprintf("%s.pre-v%d-from-v%d.bak", path, to, from)
}

// backupBeforeMigration copies the database at path, still at schema
// version from, to backupName with VACUUM INTO (a consistent snapshot,
// the WAL included), owner-only like the database. The copy is written
// under a temporary name, checked and renamed, so a backup never holds a
// partial copy. A backup of the same name is replaced only by a complete
// new copy: each migration step commits on its own, so a database still
// at schema version from holds what the older release last wrote (after
// a rollback, or a failed first step), and a migration that failed at a
// later step is retried from a newer version, under another name, which
// leaves the copy of the original schema in place. Afterwards only the
// newest keptBackups backups of the database stay.
func (s *Store) backupBeforeMigration(path string, from, to int) error {
	dest := backupName(path, from, to)
	tmp := dest + ".tmp"
	// VACUUM INTO writes into an empty file, which keeps the mode it is
	// created with here.
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, dbFileMode)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, dbFileMode); err != nil {
		return err
	}
	if err := s.copyTo(tmp, from); err != nil {
		removeDatabaseFiles(tmp)
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		removeDatabaseFiles(tmp)
		return err
	}
	log.Printf("[store] backed up %s (schema v%d) to %s before migrating it to v%d", path, from, dest, to)
	pruneBackups(path)
	return nil
}

// copyTo writes the database to the empty file dest and checks that the
// copy opens read-only at schema version want.
func (s *Store) copyTo(dest string, want int) error {
	if _, err := s.db.Exec(`VACUUM INTO ?`, dest); err != nil {
		return err
	}
	f, err := os.OpenFile(dest, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	abs, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	// A file: URI (file:///C:/... on Windows) lets SQLite apply mode=ro.
	uri := &url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(abs), "/")}
	copied, err := sql.Open("sqlite", uri.String()+"?mode=ro")
	if err != nil {
		return err
	}
	defer copied.Close()
	var version int
	if err := copied.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return fmt.Errorf("check the copy: %w", err)
	}
	if version != want {
		return fmt.Errorf("check the copy: schema v%d, want v%d", version, want)
	}
	return nil
}

// removeDatabaseFiles removes a database file with its -wal and -shm files.
func removeDatabaseFiles(file string) {
	for _, f := range []string{file, file + "-wal", file + "-shm"} {
		if err := os.Remove(f); err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("[store] cannot remove %s: %v", f, err)
		}
	}
}

var backupSuffix = regexp.MustCompile(`^\.pre-v(\d+)-from-v(\d+)\.bak$`)

// pruneBackups removes all but the newest keptBackups backups of the
// database at path, newest by the schema versions in their names.
func pruneBackups(path string) {
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		log.Printf("[store] cannot list old backups: %v", err)
		return
	}
	type backup struct {
		name     string
		to, from int
	}
	var found []backup
	base := filepath.Base(path)
	for _, e := range entries {
		name := e.Name()
		rest, ok := strings.CutPrefix(name, base)
		if !ok || !e.Type().IsRegular() {
			continue
		}
		m := backupSuffix.FindStringSubmatch(rest)
		if m == nil {
			continue
		}
		to, _ := strconv.Atoi(m[1])
		from, _ := strconv.Atoi(m[2])
		found = append(found, backup{name, to, from})
	}
	slices.SortFunc(found, func(a, b backup) int {
		if a.to != b.to {
			return b.to - a.to
		}
		return b.from - a.from
	})
	for _, old := range found[min(len(found), keptBackups):] {
		file := filepath.Join(filepath.Dir(path), old.name)
		if err := os.Remove(file); err != nil {
			log.Printf("[store] cannot remove the old backup %s: %v", file, err)
		} else {
			log.Printf("[store] removed the old backup %s", file)
		}
	}
}

// migrateV1 is the v0.4 schema. Its statements are idempotent because v0.4
// databases carry these tables without a user_version.
func migrateV1(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  role TEXT NOT NULL DEFAULT 'user',
  active_cluster_id INTEGER,
  created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS sessions (
  token TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  expires_at TIMESTAMP NOT NULL
);
CREATE TABLE IF NOT EXISTS clusters (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL UNIQUE,
  source TEXT NOT NULL,
  kubeconfig TEXT,
  context TEXT,
  address TEXT,
  created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE IF NOT EXISTS user_clusters (
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  cluster_id INTEGER NOT NULL REFERENCES clusters(id) ON DELETE CASCADE,
  PRIMARY KEY (user_id, cluster_id)
);`)
	return err
}

// migrateV2 adds v0.5 roles, cluster safety flags, the audit log and
// plugin state (docs/design-v0.5.md §3, §4.6, §5).
func migrateV2(tx *sql.Tx) error {
	_, err := tx.Exec(`
-- New assignments default to the least privilege; v0.4 assignments granted
-- full access, so they become operators.
ALTER TABLE user_clusters ADD COLUMN role TEXT NOT NULL DEFAULT 'viewer'
  CHECK (role IN ('viewer', 'operator'));
UPDATE user_clusters SET role = 'operator';

ALTER TABLE clusters ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0;
ALTER TABLE clusters ADD COLUMN environment TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0;

-- v0.4 ran without foreign_keys: drop orphans before enforcement applies.
DELETE FROM sessions WHERE user_id NOT IN (SELECT id FROM users);
DELETE FROM user_clusters
 WHERE user_id NOT IN (SELECT id FROM users) OR cluster_id NOT IN (SELECT id FROM clusters);
UPDATE users SET active_cluster_id = NULL
 WHERE active_cluster_id IS NOT NULL AND active_cluster_id NOT IN (SELECT id FROM clusters);

CREATE INDEX idx_sessions_user ON sessions(user_id);
CREATE INDEX idx_sessions_expires ON sessions(expires_at);
CREATE INDEX idx_user_clusters_cluster ON user_clusters(cluster_id);

CREATE TABLE audit_log (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ts TIMESTAMP NOT NULL,
  username TEXT NOT NULL,
  cluster TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL,
  target TEXT NOT NULL DEFAULT '',
  status INTEGER NOT NULL,
  detail TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_audit_ts ON audit_log(ts);

CREATE TABLE plugin_settings (
  id TEXT PRIMARY KEY,
  enabled INTEGER NOT NULL,
  updated_at TIMESTAMP NOT NULL
);
CREATE TABLE plugin_kv (
  plugin_id TEXT NOT NULL,
  key TEXT NOT NULL,
  value TEXT NOT NULL,
  updated_at TIMESTAMP NOT NULL,
  PRIMARY KEY (plugin_id, key)
);`)
	if err != nil {
		return err
	}
	return reencodeSessionExpiry(tx)
}

// migrateV3 adds server-wide settings (the update check mode) and the
// release whose What's new each user has seen (docs/design-v0.5.md §7.11).
func migrateV3(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE app_settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL,
  updated_at TIMESTAMP NOT NULL
);
ALTER TABLE users ADD COLUMN last_seen_version TEXT NOT NULL DEFAULT '';`)
	return err
}

// migrateV4 adds per-cluster cloud credentials (docs/design-v0.5.md
// §7.12), stored like the kubeconfig: JSON, never returned by the API.
func migrateV4(tx *sql.Tx) error {
	_, err := tx.Exec(`ALTER TABLE clusters ADD COLUMN credentials TEXT NOT NULL DEFAULT '';`)
	return err
}

// migrateV5 adds notes (docs/design-v0.5.md §7.13). The foreign keys
// carry the lifecycle: a deleted cluster takes its notes along, a deleted
// user their personal notes (owner_id), while shared notes stay with an
// unknown author (created_by/updated_by set to NULL).
func migrateV5(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE notes (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  visibility TEXT NOT NULL CHECK (visibility IN ('personal', 'shared')),
  owner_id INTEGER REFERENCES users(id) ON DELETE CASCADE,
  cluster_id INTEGER REFERENCES clusters(id) ON DELETE CASCADE,
  obj_api_version TEXT NOT NULL DEFAULT '',
  obj_group TEXT NOT NULL DEFAULT '',
  obj_kind TEXT NOT NULL DEFAULT '',
  obj_namespace TEXT NOT NULL DEFAULT '',
  obj_name TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL,
  body TEXT NOT NULL DEFAULT '',
  pinned INTEGER NOT NULL DEFAULT 0,
  version INTEGER NOT NULL DEFAULT 1,
  created_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
  created_at TIMESTAMP NOT NULL,
  updated_by INTEGER REFERENCES users(id) ON DELETE SET NULL,
  updated_at TIMESTAMP NOT NULL,
  -- Personal notes have an owner, shared notes none; shared notes and
  -- notes on an object belong to a cluster.
  CHECK ((visibility = 'personal') = (owner_id IS NOT NULL)),
  CHECK (visibility = 'personal' OR cluster_id IS NOT NULL),
  CHECK (obj_kind = '' OR cluster_id IS NOT NULL)
);
CREATE INDEX idx_notes_object ON notes(cluster_id, obj_kind, obj_namespace, obj_name);
CREATE INDEX idx_notes_owner ON notes(owner_id);
CREATE INDEX idx_notes_created_by ON notes(created_by);
CREATE INDEX idx_notes_updated_by ON notes(updated_by);

CREATE TABLE note_tags (
  note_id INTEGER NOT NULL REFERENCES notes(id) ON DELETE CASCADE,
  tag TEXT NOT NULL,
  PRIMARY KEY (note_id, tag)
);
CREATE INDEX idx_note_tags_tag ON note_tags(tag);`)
	return err
}

// migrateV6 stores session tokens as SHA-256 digests (sessions.token_hash)
// instead of the tokens themselves. Existing sessions are hashed in place,
// so the upgrade signs nobody out.
func migrateV6(tx *sql.Tx) error {
	if _, err := tx.Exec(`ALTER TABLE sessions RENAME COLUMN token TO token_hash;`); err != nil {
		return err
	}
	return hashSessionTokens(tx)
}

// migrateV7 adds external identities (docs/design-v0.5.md §3.6, v0.7):
// where a user comes from (local, oidc, ldap) and their identity at that
// source, the ID token an OIDC session ends at the identity provider with,
// and the group mappings that grant external users their roles.
func migrateV7(tx *sql.Tx) error {
	_, err := tx.Exec(`
ALTER TABLE users ADD COLUMN source TEXT NOT NULL DEFAULT 'local'
  CHECK (source IN ('local', 'oidc', 'ldap'));
-- The subject at the source (OIDC "sub", the directory entry's ID);
-- NULL for local users.
ALTER TABLE users ADD COLUMN external_id TEXT;
ALTER TABLE users ADD COLUMN display_name TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN email TEXT NOT NULL DEFAULT '';
-- The groups of the last sign-in (JSON array), shown to admins.
ALTER TABLE users ADD COLUMN external_groups TEXT NOT NULL DEFAULT '[]';
ALTER TABLE users ADD COLUMN last_sign_in TIMESTAMP;
CREATE UNIQUE INDEX idx_users_external ON users(source, external_id) WHERE external_id IS NOT NULL;

ALTER TABLE sessions ADD COLUMN id_token TEXT NOT NULL DEFAULT '';

CREATE TABLE auth_group_mappings (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  group_name TEXT NOT NULL CHECK (group_name != ''),
  -- '' applies to the groups of every provider.
  source TEXT NOT NULL DEFAULT '' CHECK (source IN ('', 'oidc', 'ldap')),
  role TEXT NOT NULL CHECK (role IN ('admin', 'operator', 'viewer')),
  -- The cluster (by name) of an operator or viewer grant; '' for admin.
  cluster TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMP NOT NULL,
  updated_at TIMESTAMP NOT NULL,
  CHECK ((role = 'admin') = (cluster = ''))
);
CREATE UNIQUE INDEX idx_auth_group_mappings
  ON auth_group_mappings(group_name COLLATE NOCASE, source, cluster);`)
	return err
}

// migrateV8 adds a cluster's allowed namespaces (docs/design-v0.5.md
// §7.16): the namespaces the UI offers when the cluster's credential
// cannot list namespaces, comma-separated (empty when none is set). They only
// shape the UI; they grant and deny nothing.
func migrateV8(tx *sql.Tx) error {
	_, err := tx.Exec(`ALTER TABLE clusters ADD COLUMN allowed_namespaces TEXT NOT NULL DEFAULT '';`)
	return err
}

// migrateV9 records how a cluster was added (clusters.origin, see the
// Origin constants): a pasted kubeconfig is what an admin's browser sent,
// one read from a path (or seeded from KUBECONFIG) is one of the server's
// own files. Earlier versions did not record it, so their kubeconfig rows
// become 'unknown', which is treated like a pasted kubeconfig; in-cluster
// and address entries say what they are.
func migrateV9(tx *sql.Tx) error {
	_, err := tx.Exec(`
ALTER TABLE clusters ADD COLUMN origin TEXT NOT NULL DEFAULT 'unknown'
  CHECK (origin IN ('unknown', 'pasted', 'path', 'environment', 'incluster', 'address'));
UPDATE clusters SET origin = 'incluster' WHERE source = 'incluster';
UPDATE clusters SET origin = 'address' WHERE source = 'address';`)
	return err
}

// migrateV10 adds Kubernetes impersonation (docs/design-v0.5.md §7.20,
// v0.9): a cluster's impersonation settings (JSON, empty when off) and,
// in the audit log, whom a request was sent to the cluster as.
func migrateV10(tx *sql.Tx) error {
	_, err := tx.Exec(`
ALTER TABLE clusters ADD COLUMN impersonation TEXT NOT NULL DEFAULT '';
-- The Kubernetes user and groups an impersonated request was sent as;
-- empty for requests made with the stored credential.
ALTER TABLE audit_log ADD COLUMN impersonated_user TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_log ADD COLUMN impersonated_groups TEXT NOT NULL DEFAULT '';`)
	return err
}

// migrateV11 binds group mappings to their cluster by ID (§3.6, v0.14):
// a mapping follows its cluster through renames, goes with it when it is
// deleted, and never applies to another cluster that later takes its
// name. Existing mappings are bound to the cluster their name resolves to
// now; a name without a cluster stays on the mapping, which is pending
// and grants nothing until an admin binds it. The table is rebuilt to
// replace its constraints; IDs and the next ID are kept. It also indexes
// the audit log's user and cluster filters, newest first.
func migrateV11(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE auth_group_mappings_v11 (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  group_name TEXT NOT NULL CHECK (group_name != ''),
  -- '' applies to the groups of every provider.
  source TEXT NOT NULL DEFAULT '' CHECK (source IN ('', 'oidc', 'ldap')),
  role TEXT NOT NULL CHECK (role IN ('admin', 'operator', 'viewer')),
  -- The cluster of an operator or viewer grant; NULL for admin and for a
  -- pending mapping.
  cluster_id INTEGER REFERENCES clusters(id) ON DELETE CASCADE,
  -- The cluster name a pending mapping was given; '' otherwise.
  pending_cluster TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMP NOT NULL,
  updated_at TIMESTAMP NOT NULL,
  CHECK (CASE WHEN role = 'admin' THEN cluster_id IS NULL AND pending_cluster = ''
              ELSE (cluster_id IS NULL) = (pending_cluster != '') END)
);
INSERT INTO auth_group_mappings_v11 (id, group_name, source, role, cluster_id, pending_cluster, created_at, updated_at)
SELECT m.id, m.group_name, m.source, m.role, c.id,
       CASE WHEN m.role = 'admin' OR c.id IS NOT NULL THEN '' ELSE m.cluster END,
       m.created_at, m.updated_at
  FROM auth_group_mappings m LEFT JOIN clusters c ON m.role != 'admin' AND c.name = m.cluster;
-- Keep the next ID: IDs of deleted mappings are not reused.
DELETE FROM sqlite_sequence WHERE name = 'auth_group_mappings_v11';
INSERT INTO sqlite_sequence (name, seq)
  SELECT 'auth_group_mappings_v11', seq FROM sqlite_sequence WHERE name = 'auth_group_mappings';
DROP TABLE auth_group_mappings;
ALTER TABLE auth_group_mappings_v11 RENAME TO auth_group_mappings;
-- One mapping per group (ignoring case) and source on a cluster; among
-- the unbound ones, per pending name, and one admin mapping.
CREATE UNIQUE INDEX idx_auth_group_mappings_bound
  ON auth_group_mappings(group_name COLLATE NOCASE, source, cluster_id) WHERE cluster_id IS NOT NULL;
CREATE UNIQUE INDEX idx_auth_group_mappings_unbound
  ON auth_group_mappings(group_name COLLATE NOCASE, source, pending_cluster) WHERE cluster_id IS NULL;
CREATE INDEX idx_auth_group_mappings_cluster ON auth_group_mappings(cluster_id);

CREATE INDEX IF NOT EXISTS idx_audit_user_id ON audit_log(username, id);
CREATE INDEX IF NOT EXISTS idx_audit_cluster_id ON audit_log(cluster, id);`)
	return err
}

// reencodeSessionExpiry rewrites v0.4 session expiries (stored in Go's
// time.String format) in the canonical format so expired sessions can be
// pruned with a plain comparison. Unparseable rows are dropped; their users
// simply sign in again.
func reencodeSessionExpiry(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT token, expires_at FROM sessions`)
	if err != nil {
		return err
	}
	expiry := map[string]any{}
	for rows.Next() {
		var token string
		var value any
		if err := rows.Scan(&token, &value); err != nil {
			rows.Close()
			return err
		}
		expiry[token] = value
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for token, value := range expiry {
		if t, ok := value.(time.Time); ok {
			_, err = tx.Exec(`UPDATE sessions SET expires_at = ? WHERE token = ?`, t.UTC(), token)
		} else {
			_, err = tx.Exec(`DELETE FROM sessions WHERE token = ?`, token)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
