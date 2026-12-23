package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// withNextMigration appends a test-only schema step after the released
// ones for the duration of the test, so the backup taken before a
// migration can be exercised from the current schema.
func withNextMigration(t *testing.T, step func(tx *sql.Tx) error) {
	t.Helper()
	released := migrations
	migrations = append(slices.Clip(released), step)
	t.Cleanup(func() { migrations = released })
}

// addTestColumn is a harmless test-only migration.
func addTestColumn(tx *sql.Tx) error {
	_, err := tx.Exec(`ALTER TABLE users ADD COLUMN test_only TEXT NOT NULL DEFAULT ''`)
	return err
}

// currentDatabase is a database at the current schema with one user.
func currentDatabase(t *testing.T, user string) string {
	t.Helper()
	s, path := openTemp(t)
	mustUser(t, s, user, RoleUser)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func backupPath(path string, from, to int) string {
	return fmt.Sprintf("%s.pre-v%d-from-v%d.bak", path, to, from)
}

// readBackup opens a backup read-only and returns its schema version and
// usernames.
func readBackup(t *testing.T, file string) (int, []string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+file+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(`SELECT username FROM users ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	return version, names
}

func backups(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "*.bak*"))
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range matches {
		matches[i] = filepath.Base(m)
	}
	return matches
}

// A database that is about to be migrated is copied next to itself first,
// owner-only, at its old schema, so an older release can be restored.
func TestMigrationBacksUpTheOldSchema(t *testing.T) {
	path := currentDatabase(t, "alice")
	from := len(migrations)
	withNextMigration(t, addTestColumn)

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := schemaVersion(t, s); v != from+1 {
		t.Fatalf("user_version = %d, want %d", v, from+1)
	}
	file := backupPath(path, from, from+1)
	info, err := os.Stat(file)
	if err != nil {
		t.Fatalf("no backup: %v (files: %v)", err, backups(t, filepath.Dir(path)))
	}
	if mode := info.Mode().Perm(); mode != dbFileMode {
		t.Errorf("backup mode = %o, want %o", mode, dbFileMode)
	}
	if version, users := readBackup(t, file); version != from || !slices.Equal(users, []string{"alice"}) {
		t.Fatalf("backup has schema v%d and users %v, want v%d and [alice]", version, users, from)
	}
	if got := backups(t, filepath.Dir(path)); !slices.Equal(got, []string{filepath.Base(file)}) {
		t.Fatalf("files left next to the database: %v", got)
	}
}

// New databases and databases already at the current schema are not
// copied.
func TestNoBackupWithoutMigration(t *testing.T) {
	path := currentDatabase(t, "alice")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if got := backups(t, filepath.Dir(path)); len(got) != 0 {
		t.Fatalf("unexpected backups: %v", got)
	}
}

// v0.4 databases carry no user_version: they are copied too (from v0).
func TestV1DatabaseIsBackedUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v1.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(v1DDL + `INSERT INTO users (username, password_hash, role) VALUES ('admin', 'h', 'admin');`); err != nil {
		t.Fatal(err)
	}
	old.Close()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if version, users := readBackup(t, backupPath(path, 0, len(migrations))); version != 0 || !slices.Equal(users, []string{"admin"}) {
		t.Fatalf("backup has schema v%d and users %v", version, users)
	}
}

// After a rollback to the older release (or a failed first step) the
// database is at the old schema again, with what the older release wrote
// since: the next upgrade copies that, replacing the earlier copy.
func TestBackupIsRefreshedAtTheOldSchema(t *testing.T) {
	path := currentDatabase(t, "alice")
	from := len(migrations)
	fail := true
	withNextMigration(t, func(tx *sql.Tx) error {
		if fail {
			return errors.New("interrupted")
		}
		return addTestColumn(tx)
	})
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("Open = %v, want the migration error", err)
	}
	if _, users := readBackup(t, backupPath(path, from, from+1)); !slices.Equal(users, []string{"alice"}) {
		t.Fatalf("backup users = %v, want [alice]", users)
	}

	// The older release runs on and adds a user.
	fail = false
	released := migrations
	migrations = migrations[:from]
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	mustUser(t, s, "bob", RoleUser)
	s.Close()
	migrations = released

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, users := readBackup(t, backupPath(path, from, from+1)); !slices.Equal(users, []string{"alice", "bob"}) {
		t.Fatalf("backup users = %v, want [alice bob]", users)
	}
}

// A migration that fails at a later step leaves the database at an
// intermediate schema; the retry copies that under another name and the
// copy of the original schema stays.
func TestFailedLaterStepKeepsTheOriginalCopy(t *testing.T) {
	path := currentDatabase(t, "alice")
	from := len(migrations)
	fail := true
	withNextMigration(t, addTestColumn)
	withNextMigration(t, func(tx *sql.Tx) error {
		if fail {
			return errors.New("interrupted")
		}
		return nil
	})
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("Open = %v, want the migration error", err)
	}
	fail = false
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	got := backups(t, filepath.Dir(path))
	want := []string{filepath.Base(backupPath(path, from, from+2)), filepath.Base(backupPath(path, from+1, from+2))}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("backups = %v, want %v", got, want)
	}
	if version, _ := readBackup(t, backupPath(path, from, from+2)); version != from {
		t.Fatalf("the original copy has schema v%d, want v%d", version, from)
	}
}

// When the copy cannot be written the database is left alone and the
// start stops with a message naming the way out;
// KUBEBENCH_SKIP_MIGRATION_BACKUP migrates without a copy.
func TestBackupFailureStopsTheMigration(t *testing.T) {
	path := currentDatabase(t, "alice")
	from := len(migrations)
	withNextMigration(t, addTestColumn)
	// A directory where the copy goes makes writing it fail, even as root.
	blocker := backupPath(path, from, from+1) + ".tmp"
	if err := os.MkdirAll(filepath.Join(blocker, "x"), 0o700); err != nil {
		t.Fatal(err)
	}

	_, err := Open(path)
	if err == nil || !strings.Contains(err.Error(), "KUBEBENCH_SKIP_MIGRATION_BACKUP") ||
		!strings.Contains(err.Error(), "disk space") {
		t.Fatalf("Open = %v, want a backup error naming the way out", err)
	}
	released := migrations
	migrations = migrations[:from]
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if v := schemaVersion(t, s); v != from {
		t.Fatalf("the database was migrated to v%d without a backup", v)
	}
	s.Close()
	migrations = released

	s, err = OpenWith(path, Options{SkipMigrationBackup: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := schemaVersion(t, s); v != from+1 {
		t.Fatalf("user_version = %d, want %d", v, from+1)
	}
	if _, err := os.Stat(backupPath(path, from, from+1)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup written although skipped: %v", err)
	}
}

// Only the two newest backups of a database are kept.
func TestOnlyTheTwoNewestBackupsAreKept(t *testing.T) {
	path := currentDatabase(t, "alice")
	from := len(migrations)
	dir := filepath.Dir(path)
	for _, name := range []string{
		filepath.Base(backupPath(path, 3, 5)),
		filepath.Base(backupPath(path, 7, 8)),
		filepath.Base(backupPath(path, 8, 9)),
		"other.db.pre-v2-from-v1.bak", // another database's
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	withNextMigration(t, addTestColumn)
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	want := []string{
		filepath.Base(backupPath(path, 8, 9)),
		filepath.Base(backupPath(path, from, from+1)),
		"other.db.pre-v2-from-v1.bak",
	}
	got := backups(t, dir)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("backups = %v, want %v", got, want)
	}
}
