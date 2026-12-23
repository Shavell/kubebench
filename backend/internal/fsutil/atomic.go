// Package fsutil writes files so that a crash or a full disk never leaves
// a half-written file in place of the old one.
package fsutil

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
)

// Steps of WriteFileAtomic that tests replace to inject failures.
var (
	write    = func(f *os.File, b []byte) error { _, err := f.Write(b); return err }
	syncFile = func(f *os.File) error { return f.Sync() }
	rename   = os.Rename
	syncDir  = syncDirectory
)

func resetHooks() {
	write = func(f *os.File, b []byte) error { _, err := f.Write(b); return err }
	syncFile = func(f *os.File) error { return f.Sync() }
	rename = os.Rename
	syncDir = syncDirectory
}

// WriteFileAtomic replaces the file at path with data and mode perm: it
// writes a temporary file in the same directory, flushes it to disk and
// renames it over path. Any failure before the rename leaves the old file
// as it was and removes the temporary file. The directory is flushed after
// the rename so the new name survives a crash; a failure there is logged
// but does not fail the write, as the file has already been replaced.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) (err error) {
	dir, base := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	f, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if err = write(f, data); err != nil {
		return err
	}
	if err = syncFile(f); err != nil {
		return err
	}
	if err = f.Chmod(perm); err != nil && runtime.GOOS != "windows" {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = rename(tmp, path); err != nil {
		return err
	}
	if serr := syncDir(dir); serr != nil {
		log.Printf("[fsutil] %s was written, but flushing its directory failed: %v", path, serr)
	}
	return nil
}

// syncDirectory flushes a directory's entries to disk. Windows cannot open
// a directory for that and makes renames durable itself.
func syncDirectory(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	if err := d.Sync(); err != nil {
		_ = d.Close()
		return fmt.Errorf("sync %s: %w", dir, err)
	}
	return d.Close()
}
