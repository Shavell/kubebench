package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestWriteFileAtomicReplaces(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file.yaml")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(path, []byte("new content"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new content" {
		t.Errorf("content = %q, want %q", got, "new content")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("mode = %o, want 600", perm)
		}
	}
	assertOnly(t, dir, "file.yaml")
}

func TestWriteFileAtomicCreates(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new.yaml")
	if err := WriteFileAtomic(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "x" {
		t.Fatalf("content = %q, %v", got, err)
	}
}

// A failure at any step before the rename keeps the old content and leaves
// no temporary file behind.
func TestWriteFileAtomicKeepsOldContentOnFailure(t *testing.T) {
	boom := errors.New("injected failure")
	steps := map[string]func(){
		"write": func() {
			write = func(f *os.File, b []byte) error {
				_, _ = f.Write(b[:len(b)/2])
				return boom
			}
		},
		"sync":   func() { syncFile = func(*os.File) error { return boom } },
		"rename": func() { rename = func(string, string) error { return boom } },
	}
	for name, inject := range steps {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(resetHooks)
			dir := t.TempDir()
			path := filepath.Join(dir, "repositories.yaml")
			if err := os.WriteFile(path, []byte("old content"), 0o600); err != nil {
				t.Fatal(err)
			}
			inject()
			if err := WriteFileAtomic(path, []byte("a much longer new content"), 0o600); !errors.Is(err, boom) {
				t.Fatalf("error = %v, want the injected failure", err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != "old content" {
				t.Errorf("content = %q, want the old content", got)
			}
			assertOnly(t, dir, "repositories.yaml")
		})
	}
}

// The directory sync after the rename is best effort: the file is already
// replaced, so its failure does not fail the write.
func TestWriteFileAtomicIgnoresDirectorySyncFailure(t *testing.T) {
	t.Cleanup(resetHooks)
	syncDir = func(string) error { return errors.New("injected failure") }
	path := filepath.Join(t.TempDir(), "file")
	if err := WriteFileAtomic(path, []byte("new"), 0o600); err != nil {
		t.Fatalf("WriteFileAtomic = %v, want success", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "new" {
		t.Errorf("content = %q, want new", got)
	}
}

func assertOnly(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if len(got) != len(names) {
		t.Fatalf("directory holds %v, want %v", got, names)
	}
	for i := range names {
		if got[i] != names[i] {
			t.Fatalf("directory holds %v, want %v", got, names)
		}
	}
}
