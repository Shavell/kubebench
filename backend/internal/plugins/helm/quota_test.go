package helm

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kubebench/internal/plugin"
	"kubebench/internal/reason"
	"kubebench/internal/store"
)

// smallQuota makes the upload quota small enough to reach in a test.
func smallQuota(env *environment) {
	env.quota = uploadQuota{files: 4, bytes: 1 << 20, userFiles: 2, userBytes: 1 << 20}
}

func wantQuotaError(t *testing.T, err error, want reason.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("upload accepted, want %s", want)
	}
	if rc, _, _ := reason.Of(err); rc != want {
		t.Fatalf("upload error = %v, want %s", err, want)
	}
	if re, ok := err.(*requestError); !ok || re.status != http.StatusConflict {
		t.Fatalf("upload error = %#v, want a 409", err)
	}
}

// Uploads are bounded per user and in total, counted from the uploads
// directory, so a restart forgets nothing.
func TestUploadQuota(t *testing.T) {
	dir := t.TempDir()
	env, err := newEnvironment(dir)
	if err != nil {
		t.Fatal(err)
	}
	smallQuota(env)
	archive := chartArchive(t, testChart("demo", "1.0.0"))
	now := time.Now()

	for range 2 {
		if _, err := env.saveUpload(archive, 1, now); err != nil {
			t.Fatal(err)
		}
	}
	_, err = env.saveUpload(archive, 1, now)
	wantQuotaError(t, err, reasonUploadQuotaUser)

	// Another user still has room, until all uploads together reach the
	// total.
	for range 2 {
		if _, err := env.saveUpload(archive, 2, now); err != nil {
			t.Fatal(err)
		}
	}
	_, err = env.saveUpload(archive, 3, now)
	wantQuotaError(t, err, reasonUploadQuotaTotal)

	// A restart counts the same uploads.
	again, err := newEnvironment(dir)
	if err != nil {
		t.Fatal(err)
	}
	smallQuota(again)
	_, err = again.saveUpload(archive, 1, now)
	wantQuotaError(t, err, reasonUploadQuotaUser)
	_, err = again.saveUpload(archive, 3, now)
	wantQuotaError(t, err, reasonUploadQuotaTotal)

	// Expired uploads no longer count, even before the sweep removes them.
	old := now.Add(-uploadTTL - time.Minute)
	entries, err := os.ReadDir(filepath.Join(dir, "uploads"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if err := os.Chtimes(filepath.Join(dir, "uploads", e.Name()), old, old); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := again.saveUpload(archive, 1, now); err != nil {
		t.Fatalf("upload after the others expired: %v", err)
	}

	// The sweep removes expired archives with their owner records.
	again.removeExpiredUploads(now)
	entries, err = os.ReadDir(filepath.Join(dir, "uploads"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("uploads after the sweep: %v, want one archive and its owner", names)
	}
}

func TestUploadQuotaBytes(t *testing.T) {
	env, err := newEnvironment(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	archive := chartArchive(t, testChart("demo", "1.0.0"))
	size := int64(len(archive))
	env.quota = uploadQuota{files: 100, bytes: 3 * size, userFiles: 100, userBytes: 2 * size}
	now := time.Now()
	for range 2 {
		if _, err := env.saveUpload(archive, 1, now); err != nil {
			t.Fatal(err)
		}
	}
	_, err = env.saveUpload(archive, 1, now)
	wantQuotaError(t, err, reasonUploadQuotaUser)
	if _, err := env.saveUpload(archive, 2, now); err != nil {
		t.Fatal(err)
	}
	_, err = env.saveUpload(archive, 2, now)
	wantQuotaError(t, err, reasonUploadQuotaTotal)
}

// POST /charts/upload answers a full quota with 409 conflict, and the
// database next to the uploads keeps working: sessions and audit rows are
// still written.
func TestUploadQuotaKeepsTheDatabaseWorking(t *testing.T) {
	h := newHarness(t)
	smallQuota(h.p.env)
	db, err := store.Open(filepath.Join(t.TempDir(), "kubebench.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	id, err := db.CreateUser("alice", "a-long-password-1", store.RoleUser, false)
	if err != nil {
		t.Fatal(err)
	}
	h.user = &store.User{ID: id, Username: "alice", Role: store.RoleUser}

	archive := chartArchive(t, testChart("demo", "1.0.0"))
	for range 2 {
		ok[Upload](t, h.send(multipartRequest(t, "chart", "chart.tgz", archive)))
	}
	msg := fails(t, h.send(multipartRequest(t, "chart", "chart.tgz", archive)), http.StatusConflict, plugin.CodeConflict)
	if msg == "" {
		t.Fatal("the quota error has no message")
	}

	if _, err := db.CreateSession(id, time.Hour); err != nil {
		t.Fatalf("CreateSession with the upload quota reached: %v", err)
	}
	if err := db.InsertAudit(store.AuditEntry{Username: "alice", Action: "POST /charts/upload", Status: http.StatusConflict}); err != nil {
		t.Fatalf("InsertAudit with the upload quota reached: %v", err)
	}
}
