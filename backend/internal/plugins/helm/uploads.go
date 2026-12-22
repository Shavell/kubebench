package helm

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"

	"kubebench/internal/fsutil"
	"kubebench/internal/reason"
)

const (
	// maxUploadBytes bounds an uploaded chart archive (§7.4).
	maxUploadBytes = 20 << 20
	// uploadTTL is how long an uploaded chart can be installed from.
	uploadTTL = 24 * time.Hour
	// uploadSweep is how often expired uploads are removed.
	uploadSweep = time.Hour
)

// uploadQuota bounds the uploads kept until they expire, in total and per
// user, so that uploads cannot fill the disk KubeBench's database is on.
type uploadQuota struct {
	files, userFiles int
	bytes, userBytes int64
}

// defaultUploadQuota lets a few users keep several large charts at a time:
// at most 200 MiB of uploads in all, half of it from one user.
var defaultUploadQuota = uploadQuota{files: 20, bytes: 200 << 20, userFiles: 10, userBytes: 100 << 20}

// An upload is stored as <id>.tgz with its owner's user id in <id>.owner.
const (
	archiveExt = ".tgz"
	ownerExt   = ".owner"
)

var uploadIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Upload is POST /charts/upload's answer: the id to install from and the
// chart the archive holds.
type Upload struct {
	UploadID  string    `json:"uploadId"`
	Chart     ChartInfo `json:"chart"`
	ExpiresAt string    `json:"expiresAt"`
}

// saveUpload validates archive as a chart and stores it under a new random
// id for owner (a user id), within the upload quota. archive is at most
// maxUploadBytes (the handler limits the body).
func (e *environment) saveUpload(archive []byte, owner int64, now time.Time) (*Upload, error) {
	ch, err := loader.LoadArchive(bytes.NewReader(archive))
	if err != nil {
		return nil, badRequest(reasonNotArchive, reason.Params{"detail": err.Error()})
	}
	if err := ch.Validate(); err != nil {
		return nil, badRequest(reasonUploadInvalid, reason.Params{"detail": err.Error()})
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	id := hex.EncodeToString(raw[:])
	path, err := e.uploadPath(id)
	if err != nil {
		return nil, err
	}
	e.uploadMu.Lock()
	defer e.uploadMu.Unlock()
	if err := e.checkUploadQuota(owner, int64(len(archive)), now); err != nil {
		return nil, err
	}
	ownerPath := strings.TrimSuffix(path, archiveExt) + ownerExt
	if err := fsutil.WriteFileAtomic(ownerPath, []byte(strconv.FormatInt(owner, 10)), 0o600); err != nil {
		return nil, err
	}
	if err := fsutil.WriteFileAtomic(path, archive, 0o600); err != nil {
		_ = os.Remove(ownerPath)
		return nil, err
	}
	return &Upload{UploadID: id, Chart: chartInfo(ch), ExpiresAt: timestamp(now.Add(uploadTTL))}, nil
}

// checkUploadQuota refuses an upload of size bytes by owner that would
// exceed the quota. It counts the unexpired uploads on disk, so the count
// holds across restarts; the caller holds uploadMu.
func (e *environment) checkUploadQuota(owner, size int64, now time.Time) error {
	entries, err := os.ReadDir(e.uploads)
	if err != nil {
		return err
	}
	var files, userFiles int
	var bytes, userBytes int64
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, archiveExt) {
			continue
		}
		info, err := entry.Info()
		if err != nil || now.Sub(info.ModTime()) > uploadTTL {
			continue
		}
		files++
		bytes += info.Size()
		if e.uploadOwner(strings.TrimSuffix(name, archiveExt)) == owner {
			userFiles++
			userBytes += info.Size()
		}
	}
	q := e.quota
	if userFiles+1 > q.userFiles || userBytes+size > q.userBytes {
		return conflict(reasonUploadQuotaUser, reason.Params{"files": q.userFiles, "size": q.userBytes >> 20})
	}
	if files+1 > q.files || bytes+size > q.bytes {
		return conflict(reasonUploadQuotaTotal, reason.Params{"files": q.files, "size": q.bytes >> 20})
	}
	return nil
}

// uploadOwner is the user id that uploaded id; -1 when not recorded.
func (e *environment) uploadOwner(id string) int64 {
	data, err := os.ReadFile(filepath.Join(e.uploads, id+ownerExt))
	if err != nil {
		return -1
	}
	owner, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return -1
	}
	return owner
}

// loadUpload loads an uploaded chart that has not expired yet.
func (e *environment) loadUpload(id string) (*chart.Chart, error) {
	path, err := e.uploadPath(id)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && time.Since(info.ModTime()) > uploadTTL) {
		return nil, notFound(reasonUploadNotFound, reason.Params{"id": id})
	}
	if err != nil {
		return nil, err
	}
	return loader.Load(path)
}

// uploadPath is the archive file of upload id inside the uploads directory.
// id comes from the request: it must be an id saveUpload hands out (32
// lowercase hex digits), so it has no separator or dot and the joined path
// cannot leave the directory. The containment check repeats that guarantee
// at the place the path is built.
func (e *environment) uploadPath(id string) (string, error) {
	if !uploadIDPattern.MatchString(id) {
		return "", badRequest(reasonUploadID, nil)
	}
	path := filepath.Join(e.uploads, id+archiveExt)
	if rel, err := filepath.Rel(e.uploads, path); err != nil || rel != filepath.Base(path) {
		return "", badRequest(reasonUploadID, nil)
	}
	return path, nil
}

// sweepUploads removes uploads older than uploadTTL every uploadSweep until
// ctx ends.
func (e *environment) sweepUploads(ctx context.Context) {
	ticker := time.NewTicker(uploadSweep)
	defer ticker.Stop()
	for {
		e.removeExpiredUploads(time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// removeExpiredUploads removes the archives and owner records older than
// uploadTTL, and temporary files that an interrupted upload left behind.
func (e *environment) removeExpiredUploads(now time.Time) {
	e.uploadMu.Lock()
	defer e.uploadMu.Unlock()
	entries, err := os.ReadDir(e.uploads)
	if err != nil {
		log.Printf("[helm] uploads: %v", err)
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		// Uploads are written under uploadMu, so a temporary file seen
		// here belongs to no running upload.
		temporary := strings.HasPrefix(name, ".") && strings.Contains(name, ".tmp-")
		if !temporary && !strings.HasSuffix(name, archiveExt) && !strings.HasSuffix(name, ownerExt) {
			continue
		}
		info, err := entry.Info()
		if err != nil || (!temporary && now.Sub(info.ModTime()) <= uploadTTL) {
			continue
		}
		if err := os.Remove(filepath.Join(e.uploads, entry.Name())); err != nil {
			log.Printf("[helm] uploads: %v", err)
		}
	}
}

// readLimited reads r, failing when it holds more than limit bytes.
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, badRequest(reasonArchiveSize, reason.Params{"size": limit >> 20})
	}
	return data, nil
}
