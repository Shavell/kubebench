package helm

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

// entries lists the names in dir.
func entries(t *testing.T, dir string) []string {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range list {
		names = append(names, e.Name())
	}
	return names
}

// A downloaded chart is loaded from a temporary directory that is removed
// on every path; nothing accumulates in the repository cache.
func TestChartDownloadsLeaveNothingBehind(t *testing.T) {
	h := newHarness(t)
	cr := newChartRepo(t, testChart("demo", "0.1.0"))
	ok[Repo](t, h.do(http.MethodPost, "/repos", RepoInput{Name: "local", URL: cr.URL, Username: repoUser, Password: repoPassword}))
	env := h.p.env

	ok[ChartValues](t, h.do(http.MethodGet, "/charts/values?repo=local&chart=demo&version=0.1.0", nil))
	ok[InstallResult](t, h.do(http.MethodPost, "/install", InstallRequest{
		Name: "web", Namespace: "shop", Chart: ChartRef{Repo: "local", Name: "demo", Version: "0.1.0"},
	}))
	// A failed download and an archive that is not a chart.
	fails(t, h.do(http.MethodGet, "/charts/values?repo=local&chart=demo&version=9.9.9", nil), http.StatusBadRequest, plugin.CodeBadRequest)
	cr.mu.Lock()
	cr.archives["demo-0.1.0.tgz"] = []byte("not a chart")
	cr.mu.Unlock()
	fails(t, h.do(http.MethodGet, "/charts/values?repo=local&chart=demo&version=0.1.0", nil), http.StatusBadRequest, plugin.CodeBadRequest)

	if left := entries(t, env.tmp); len(left) != 0 {
		t.Errorf("temporary download directories left: %v", left)
	}
	for _, name := range entries(t, env.settings.RepositoryCache) {
		if strings.HasSuffix(name, ".tgz") {
			t.Errorf("chart archive kept in the repository cache: %s", name)
		}
	}
}

// A restart removes chart archives left in the cache by earlier versions
// and stale temporary downloads, and keeps the repository indexes.
func TestStartRemovesLeftoverDownloads(t *testing.T) {
	dir := t.TempDir()
	env, err := newEnvironment(dir)
	if err != nil {
		t.Fatal(err)
	}
	cache := env.settings.RepositoryCache
	for _, name := range []string{"demo-0.1.0.tgz", "demo-0.1.0.tgz.prov", "local-index.yaml", "local-charts.txt"} {
		if err := os.WriteFile(filepath.Join(cache, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stale := filepath.Join(env.tmp, "chart-123")
	if err := os.MkdirAll(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "demo-0.1.0.tgz"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := newEnvironment(dir); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(entries(t, cache), ","); got != "local-charts.txt,local-index.yaml" {
		t.Errorf("cache after a restart = %s, want only the index files", got)
	}
	if left := entries(t, env.tmp); len(left) != 0 {
		t.Errorf("temporary downloads after a restart: %v", left)
	}
}

// Repository downloads larger than maxDownloadBytes are refused.
func TestHTTPDownloadSizeLimit(t *testing.T) {
	saved := maxDownloadBytes
	t.Cleanup(func() { maxDownloadBytes = saved })
	maxDownloadBytes = 64 << 10

	h := newHarness(t)
	cr := newChartRepo(t, testChart("demo", "0.1.0"))
	ok[Repo](t, h.do(http.MethodPost, "/repos", RepoInput{Name: "local", URL: cr.URL, Username: repoUser, Password: repoPassword}))
	cr.mu.Lock()
	cr.archives["demo-0.1.0.tgz"] = bytes.Repeat([]byte{0}, int(maxDownloadBytes)+1)
	cr.mu.Unlock()
	msg := fails(t, h.do(http.MethodGet, "/charts/values?repo=local&chart=demo&version=0.1.0", nil), http.StatusBadRequest, plugin.CodeBadRequest)
	contains(t, "error", msg, "maximum allowed size")
}

// roundTripFunc is an http.RoundTripper made of a function.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The OCI registry client's responses are capped as well: Helm's OCI getter
// ignores the getters' size limit.
func TestRegistryResponseSizeLimit(t *testing.T) {
	const limit = 1 << 10
	serve := func(body []byte, length int64) http.RoundTripper {
		return roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: length, Request: r}, nil
		})
	}
	get := func(rt http.RoundTripper) ([]byte, error) {
		req, _ := http.NewRequest(http.MethodGet, "https://registry.example/v2/x/blobs/sha256:0", nil)
		resp, err := (&limitedTransport{next: rt, limit: limit}).RoundTrip(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		return io.ReadAll(resp.Body)
	}

	if data, err := get(serve(make([]byte, limit), limit)); err != nil || len(data) != limit {
		t.Fatalf("a response at the limit: %d bytes, %v", len(data), err)
	}
	if _, err := get(serve(make([]byte, limit+1), limit+1)); !errors.Is(err, errDownloadTooLarge) {
		t.Fatalf("a declared length over the limit: %v", err)
	}
	if _, err := get(serve(make([]byte, limit+1), -1)); !errors.Is(err, errDownloadTooLarge) {
		t.Fatalf("an undeclared length over the limit: %v", err)
	}

	client := registryHTTPClient()
	if lt, ok := client.Transport.(*limitedTransport); !ok || lt.limit != maxDownloadBytes {
		t.Fatalf("the registry client's transport is %T, want a limitedTransport of maxDownloadBytes", client.Transport)
	}
}

// Downloads run a few at a time; a download that cannot start in time is
// refused with 429.
func TestConcurrentDownloadsAreBounded(t *testing.T) {
	saved := downloadWait
	t.Cleanup(func() { downloadWait = saved })
	downloadWait = 10 * time.Millisecond

	env, err := newEnvironment(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for range cap(env.downloads) {
		env.downloads <- struct{}{}
	}
	_, err = env.loadChart(ChartRef{Ref: "oci://registry.example/charts/demo", Version: "1.0.0"})
	var re *requestError
	if !errors.As(err, &re) || re.status != http.StatusTooManyRequests || re.code != plugin.CodeRateLimited {
		t.Fatalf("download with every slot taken: %v, want 429 rate_limited", err)
	}
	if rc, _, _ := reason.Of(err); rc != reasonDownloadsBusy {
		t.Fatalf("reason = %s, want %s", rc, reasonDownloadsBusy)
	}
	// Uploads are no downloads and need no slot.
	up, err := env.saveUpload(chartArchive(t, testChart("demo", "1.0.0")), 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.loadChart(ChartRef{UploadID: up.UploadID}); err != nil {
		t.Fatalf("an upload with every download slot taken: %v", err)
	}
}

// Chart, index and registry downloads give up after downloadTimeout, also
// on routes that the request timeout does not limit.
func TestDownloadTimeout(t *testing.T) {
	saved := downloadTimeout
	t.Cleanup(func() { downloadTimeout = saved })
	downloadTimeout = 200 * time.Millisecond

	release := make(chan struct{})
	hung := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(hung.Close)
	t.Cleanup(func() { close(release) })

	h := newHarness(t)
	start := time.Now()
	rec := h.do(http.MethodPost, "/repos", RepoInput{Name: "hung", URL: hung.URL})
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("adding a repository that never answers took %v, want about %v", d, downloadTimeout)
	}
	if rec.Code == http.StatusOK {
		t.Fatalf("adding a repository that never answers succeeded: %s", rec.Body)
	}

	if client := registryHTTPClient(); client.Timeout != downloadTimeout {
		t.Fatalf("the registry client's timeout is %v, want %v", client.Timeout, downloadTimeout)
	}
}
