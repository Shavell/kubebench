package api

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"kubebench/internal/store"
)

// migratedDB is the content of a database with every migration applied,
// made once per run: migrating a new database costs about 10 ms, and
// 160 ms under the race detector, which every test environment would
// pay.
var migratedDB = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "kubebench-api-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "kubebench.db")
	st, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	if err := st.Close(); err != nil { // checkpoints the WAL into the file
		return nil, err
	}
	return os.ReadFile(path)
})

// copyMigratedDB writes migratedDB to path, for store.Open to start from.
func copyMigratedDB(t *testing.T, path string) {
	t.Helper()
	content, err := migratedDB()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
}
