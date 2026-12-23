package helm

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/getter"
	"helm.sh/helm/v3/pkg/registry"
)

var (
	// maxDownloadBytes bounds a downloaded chart, repository index or
	// registry response.
	maxDownloadBytes int64 = 50 << 20
	// downloadWait is how long a chart download waits for a slot.
	downloadWait = 30 * time.Second
	// downloadTimeout bounds one HTTP request of a chart, repository index
	// or registry download, body included. Helm's downloads take no
	// context, so the request timeout cannot end them.
	downloadTimeout = 2 * time.Minute
)

// maxDownloads is how many chart downloads may run at a time, which with
// maxDownloadBytes bounds the disk and memory they take.
const maxDownloads = 4

// environment is the Helm client state KubeBench keeps under
// $KUBEBENCH_DATA_DIR/helm, shared by every cluster:
//
//	repositories.yaml   chart repositories (credentials included, mode 0600)
//	cache/              repository indexes
//	tmp/                charts being downloaded, removed once loaded
//	registry/config.json OCI registry credentials
//	uploads/<id>.tgz    uploaded charts, removed after uploadTTL
//	uploads/<id>.owner  the user id that uploaded <id>.tgz (upload quota)
//
// It never reads the server account's own Helm configuration (~/.config/
// helm, HELM_* variables) and never runs Helm plugins: the getters are the
// built-in http(s) and oci ones only.
type environment struct {
	settings *cli.EnvSettings
	getters  getter.Providers
	registry *registry.Client
	uploads  string
	quota    uploadQuota
	// tmp holds one directory per running chart download.
	tmp string
	// downloads has a slot per chart download that may run at a time.
	downloads chan struct{}

	// uploadMu serializes writing and removing uploads, so the quota
	// check sees every upload that counts.
	uploadMu sync.Mutex

	// repoMu serializes changes to repositories.yaml and the index cache.
	repoMu  sync.Mutex
	indexes indexCache
}

func newEnvironment(dir string) (*environment, error) {
	settings := &cli.EnvSettings{
		RepositoryConfig: filepath.Join(dir, "repositories.yaml"),
		RepositoryCache:  filepath.Join(dir, "cache"),
		RegistryConfig:   filepath.Join(dir, "registry", "config.json"),
	}
	uploads := filepath.Join(dir, "uploads")
	tmp := filepath.Join(dir, "tmp")
	// Downloads of an earlier run that did not finish.
	if err := os.RemoveAll(tmp); err != nil {
		return nil, fmt.Errorf("clean %s: %w", tmp, err)
	}
	for _, d := range []string{settings.RepositoryCache, filepath.Dir(settings.RegistryConfig), uploads, tmp} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, fmt.Errorf("create %s: %w", d, err)
		}
	}
	removeCachedCharts(settings.RepositoryCache)
	reg, err := registry.NewClient(
		registry.ClientOptCredentialsFile(settings.RegistryConfig),
		registry.ClientOptHTTPClient(registryHTTPClient()),
		registry.ClientOptWriter(io.Discard),
		registry.ClientOptEnableCache(true),
	)
	if err != nil {
		return nil, fmt.Errorf("OCI registry client: %w", err)
	}
	return &environment{
		settings:  settings,
		getters:   getter.Getters(getter.WithMaxResponseBodySize(uint64(maxDownloadBytes)), getter.WithTimeout(downloadTimeout)),
		registry:  reg,
		uploads:   uploads,
		quota:     defaultUploadQuota,
		tmp:       tmp,
		downloads: make(chan struct{}, maxDownloads),
	}, nil
}

// removeCachedCharts removes chart archives that versions before 0.12 kept
// in the repository cache after every download; the indexes stay.
func removeCachedCharts(cache string) {
	entries, err := os.ReadDir(cache)
	if err != nil {
		log.Printf("[helm] cache: %v", err)
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !(strings.HasSuffix(name, ".tgz") || strings.HasSuffix(name, ".tgz.prov")) {
			continue
		}
		if err := os.Remove(filepath.Join(cache, name)); err != nil {
			log.Printf("[helm] cache: %v", err)
		}
	}
}

// registryHTTPClient is the OCI registry client's HTTP client: HTTPS only.
// Helm's default transport falls back to plain HTTP once any registry
// answers HTTPS with HTTP, and then stays on HTTP for every later request
// of the client, which KubeBench shares between all users and clusters.
// Its responses are capped at maxDownloadBytes, as Helm's OCI getter
// ignores the getters' size limit, and each request ends after
// downloadTimeout.
func registryHTTPClient() *http.Client {
	return &http.Client{
		Transport: &limitedTransport{next: registry.NewTransport(false), limit: maxDownloadBytes},
		Timeout:   downloadTimeout,
	}
}

var errDownloadTooLarge = errors.New("the download is too large")

// limitedTransport fails responses whose body is larger than limit bytes:
// at once when they declare their length, otherwise once that much is read.
type limitedTransport struct {
	next  http.RoundTripper
	limit int64
}

func (t *limitedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp.ContentLength > t.limit {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%w: %s answers with %d bytes, more than %d MiB", errDownloadTooLarge, req.URL.Host, resp.ContentLength, t.limit>>20)
	}
	resp.Body = &limitedBody{ReadCloser: resp.Body, left: t.limit, limit: t.limit, host: req.URL.Host}
	return resp, nil
}

type limitedBody struct {
	io.ReadCloser
	left, limit int64
	host        string
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.left < 0 {
		return 0, b.tooLarge()
	}
	if int64(len(p)) > b.left+1 {
		p = p[:b.left+1]
	}
	n, err := b.ReadCloser.Read(p)
	b.left -= int64(n)
	if b.left < 0 {
		return n + int(b.left), b.tooLarge()
	}
	return n, err
}

func (b *limitedBody) tooLarge() error {
	return fmt.Errorf("%w: %s sends more than %d MiB", errDownloadTooLarge, b.host, b.limit>>20)
}
