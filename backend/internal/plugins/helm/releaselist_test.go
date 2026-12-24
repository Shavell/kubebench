package helm

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chartutil"
	kubefake "helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	helmtime "helm.sh/helm/v3/pkg/time"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/kube"
	"kubebench/internal/store"
)

// secretCluster keeps releases in the Secrets of a fake cluster, as Helm
// does, and serves them to the plugin's release list like an API server:
// metadata pages that honour limit and continue, and single Secrets.
type secretCluster struct {
	t  *testing.T
	cs *fake.Clientset

	mu sync.Mutex
	// pages are the metadata list requests seen, in order.
	pages []metaRequest
	// gets are the Secrets read in full, as namespace/name.
	gets []string
	rv   int
}

type metaRequest struct {
	namespace string
	opts      metav1.ListOptions
}

func newSecretCluster(t *testing.T) *secretCluster {
	t.Helper()
	c := &secretCluster{t: t, cs: fake.NewClientset()}
	c.cs.PrependReactor("get", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.gets = append(c.gets, a.GetNamespace()+"/"+a.(k8stesting.GetAction).GetName())
		return false, nil, nil
	})
	return c
}

// use makes h's plugin read releases from c, through the release Secret
// list and, for its fallback and every other route, Helm's Secrets driver.
func (c *secretCluster) use(h *harness) {
	h.rt = kube.NewRuntimeForTest(store.Cluster{ID: 1, Name: "test"}, c.cs, nil)
	h.p.actions = func(_ context.Context, _ *kube.Runtime, namespace string) (*action.Configuration, error) {
		return &action.Configuration{
			Releases:     storage.Init(driver.NewSecrets(c.cs.CoreV1().Secrets(namespace))),
			KubeClient:   &kubefake.PrintingKubeClient{Out: io.Discard},
			Capabilities: chartutil.DefaultCapabilities,
			Log:          func(string, ...any) {},
		}, nil
	}
	h.p.secretSource = func(context.Context, *kube.Runtime) (*releaseSource, error) {
		return &releaseSource{listMeta: c.listMeta, secrets: c.cs.CoreV1()}, nil
	}
}

// listMeta serves a page of Secret metadata: the continue token is the
// offset of the next item.
func (c *secretCluster) listMeta(ctx context.Context, namespace string, opts metav1.ListOptions) (*metav1.PartialObjectMetadataList, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.pages = append(c.pages, metaRequest{namespace: namespace, opts: opts})
	c.mu.Unlock()
	selector, err := labels.Parse(opts.LabelSelector)
	if err != nil {
		return nil, err
	}
	list, err := c.cs.CoreV1().Secrets(namespace).List(ctx, metav1.ListOptions{LabelSelector: opts.LabelSelector})
	if err != nil {
		return nil, err
	}
	items := slices.Clone(list.Items)
	slices.SortFunc(items, func(a, b corev1.Secret) int {
		return cmpStrings(a.Namespace+"/"+a.Name, b.Namespace+"/"+b.Name)
	})
	start := 0
	if opts.Continue != "" {
		if start, err = strconv.Atoi(opts.Continue); err != nil {
			return nil, err
		}
	}
	out := &metav1.PartialObjectMetadataList{}
	for i := start; i < len(items); i++ {
		if opts.Limit > 0 && int64(len(out.Items)) == opts.Limit {
			out.Continue = strconv.Itoa(i)
			break
		}
		if !selector.Matches(labels.Set(items[i].Labels)) {
			c.t.Errorf("the fake list returned %s, which %q does not select", items[i].Name, opts.LabelSelector)
		}
		out.Items = append(out.Items, metav1.PartialObjectMetadata{ObjectMeta: items[i].ObjectMeta})
	}
	return out, nil
}

func cmpStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// store keeps rel as Helm's Secrets driver does, with a UID and a fresh
// resourceVersion as an API server gives it.
func (c *secretCluster) store(rel *release.Release) {
	c.t.Helper()
	key := fmt.Sprintf("sh.helm.release.v1.%s.v%d", rel.Name, rel.Version)
	secrets := driver.NewSecrets(c.cs.CoreV1().Secrets(rel.Namespace))
	if err := secrets.Create(key, rel); err != nil {
		if !errors.Is(err, driver.ErrReleaseExists) {
			c.t.Fatal(err)
		}
		if err := secrets.Update(key, rel); err != nil {
			c.t.Fatal(err)
		}
	}
	c.stamp(rel.Namespace, key)
}

// stamp gives Secret namespace/name a UID (once) and a new resourceVersion.
func (c *secretCluster) stamp(namespace, name string) {
	c.t.Helper()
	ctx := context.Background()
	s, err := c.cs.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		c.t.Fatal(err)
	}
	if s.UID == "" {
		s.UID = types.UID("uid-" + namespace + "-" + name)
	}
	c.rv++
	s.ResourceVersion = strconv.Itoa(c.rv)
	if _, err := c.cs.CoreV1().Secrets(namespace).Update(ctx, s, metav1.UpdateOptions{}); err != nil {
		c.t.Fatal(err)
	}
	c.takeGets()
}

// put stores a Secret as it is.
func (c *secretCluster) put(s *corev1.Secret) {
	c.t.Helper()
	if _, err := c.cs.CoreV1().Secrets(s.Namespace).Create(context.Background(), s, metav1.CreateOptions{}); err != nil {
		c.t.Fatal(err)
	}
	c.stamp(s.Namespace, s.Name)
}

// takeGets returns and forgets the Secrets read in full so far.
func (c *secretCluster) takeGets() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.gets
	c.gets = nil
	return out
}

func (c *secretCluster) takePages() []metaRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.pages
	c.pages = nil
	return out
}

var deployedAt = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// rev is revision version of release name in namespace, with status.
func rev(namespace, name string, version int, status release.Status, chartVersion string) *release.Release {
	at := deployedAt.Add(time.Duration(version) * time.Hour)
	return &release.Release{
		Name: name, Namespace: namespace, Version: version, Chart: testChart(name, chartVersion),
		Info: &release.Info{
			Status: status, Description: "revision " + strconv.Itoa(version),
			FirstDeployed: helmtime.Time{Time: deployedAt}, LastDeployed: helmtime.Time{Time: at},
		},
	}
}

// helmList is what Helm's own list (action.List, every revision decoded)
// answers for cfg's namespace.
func helmList(t *testing.T, h *harness, namespace string) []Release {
	t.Helper()
	cfg, err := h.p.actions(context.Background(), h.rt, namespace)
	if err != nil {
		t.Fatal(err)
	}
	out, err := listAllRevisions(cfg, namespace == "")
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The list reads the metadata of the release Secrets page by page, then
// only the latest Secret of each release, and answers what Helm's own
// list answers: the latest revision of each release, whatever its status.
func TestReleaseListReadsTheLatestSecretOnly(t *testing.T) {
	h := newHarness(t)
	c := newSecretCluster(t)
	c.use(h)
	defer func(size int64) { releasePageSize = size }(releasePageSize)
	releasePageSize = 3

	// web: four revisions, the latest a failed upgrade.
	c.store(rev("shop", "web", 1, release.StatusSuperseded, "0.1.0"))
	c.store(rev("shop", "web", 2, release.StatusSuperseded, "0.2.0"))
	c.store(rev("shop", "web", 3, release.StatusDeployed, "0.3.0"))
	c.store(rev("shop", "web", 4, release.StatusFailed, "0.4.0"))
	// db: the latest revision superseded (an interrupted upgrade left it so).
	c.store(rev("shop", "db", 1, release.StatusSuperseded, "0.1.0"))
	// api: uninstalled with its history kept.
	c.store(rev("blog", "api", 1, release.StatusSuperseded, "0.1.0"))
	c.store(rev("blog", "api", 2, release.StatusUninstalled, "0.2.0"))
	// cache: a pending upgrade; ten revisions, more than a page.
	for v := 1; v <= 10; v++ {
		status := release.StatusSuperseded
		if v == 10 {
			status = release.StatusPendingUpgrade
		}
		c.store(rev("blog", "cache", v, status, "0.1."+strconv.Itoa(v)))
	}
	// Not a release Secret.
	c.put(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: "token", Labels: map[string]string{"name": "web", "version": "9"}}})

	got := ok[[]Release](t, h.do(http.MethodGet, "/releases", nil))
	want := helmList(t, h, "")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("list =\n%+v\nwant (Helm's list)\n%+v", got, want)
	}
	byName := map[string]Release{}
	for _, r := range got {
		byName[r.Namespace+"/"+r.Name] = r
	}
	for key, w := range map[string]struct {
		revision      int
		status, chart string
	}{
		"shop/web":   {4, "failed", "0.4.0"},
		"shop/db":    {1, "superseded", "0.1.0"},
		"blog/api":   {2, "uninstalled", "0.2.0"},
		"blog/cache": {10, "pending-upgrade", "0.1.10"},
	} {
		r := byName[key]
		if r.Revision != w.revision || r.Status != w.status || r.ChartVersion != w.chart {
			t.Errorf("%s = %+v, want revision %d %s chart %s", key, r, w.revision, w.status, w.chart)
		}
	}
	if r := byName["shop/web"]; r.Updated != "2026-12-01T14:00:00Z" || r.Description != "revision 4" {
		t.Errorf("shop/web carries %q %q, want the decoded revision's last deployment and description", r.Updated, r.Description)
	}
	if len(got) != 4 {
		t.Fatalf("%d releases listed: %+v", len(got), got)
	}

	pages := c.takePages()
	if len(pages) < 2 {
		t.Fatalf("%d metadata pages read, want several of %d", len(pages), releasePageSize)
	}
	for i, p := range pages {
		if p.namespace != "" || p.opts.LabelSelector != "owner=helm" || p.opts.ResourceVersion != "" || p.opts.Limit != releasePageSize {
			t.Errorf("page %d: %+v", i, p)
		}
		if (i == 0) != (p.opts.Continue == "") {
			t.Errorf("page %d: continue %q", i, p.opts.Continue)
		}
	}
	gets := c.takeGets()
	slices.Sort(gets)
	wantGets := []string{"blog/sh.helm.release.v1.api.v2", "blog/sh.helm.release.v1.cache.v10", "shop/sh.helm.release.v1.db.v1", "shop/sh.helm.release.v1.web.v4"}
	if !slices.Equal(gets, wantGets) {
		t.Fatalf("read in full: %v, want the latest Secret of each release: %v", gets, wantGets)
	}

	// A namespace's list reads that namespace only.
	got = ok[[]Release](t, h.do(http.MethodGet, "/releases?ns=blog", nil))
	if want := helmList(t, h, "blog"); !reflect.DeepEqual(got, want) || len(got) != 2 {
		t.Fatalf("blog list = %+v, want %+v", got, want)
	}
	for _, p := range c.takePages() {
		if p.namespace != "blog" {
			t.Errorf("the blog list read namespace %q", p.namespace)
		}
	}
}

// Secrets labelled owner=helm whose name or version label is not a
// release's are left out; a latest revision that cannot be decoded is
// skipped for the one before it, as Helm's list skips it.
func TestReleaseListSkipsMalformedSecrets(t *testing.T) {
	h := newHarness(t)
	c := newSecretCluster(t)
	c.use(h)

	c.store(rev("shop", "web", 1, release.StatusSuperseded, "0.1.0"))
	c.store(rev("shop", "web", 2, release.StatusDeployed, "0.2.0"))
	broken := func(name string, lbls map[string]string, data string) {
		lbls["owner"] = "helm"
		c.put(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Namespace: "shop", Name: name, Labels: lbls}, Data: map[string][]byte{"release": []byte(data)}})
	}
	// The latest revision of web, unreadable.
	broken("sh.helm.release.v1.web.v3", map[string]string{"name": "web", "version": "3", "status": "deployed"}, "not a release")
	// A release with only an unreadable revision.
	broken("sh.helm.release.v1.lost.v1", map[string]string{"name": "lost", "version": "1", "status": "deployed"}, "H4sI")
	// Labels that name no revision.
	broken("odd-1", map[string]string{"name": "web", "version": "x"}, "")
	broken("odd-2", map[string]string{"name": "web", "version": "-4"}, "")
	broken("odd-3", map[string]string{"name": "web", "version": "99999999999999999999"}, "")
	broken("odd-4", map[string]string{"version": "7"}, "")

	got := ok[[]Release](t, h.do(http.MethodGet, "/releases", nil))
	if want := helmList(t, h, ""); !reflect.DeepEqual(got, want) {
		t.Fatalf("list = %+v, want (Helm's list) %+v", got, want)
	}
	if len(got) != 1 || got[0].Name != "web" || got[0].Revision != 2 || got[0].Status != "deployed" {
		t.Fatalf("list = %+v, want web at revision 2", got)
	}
	gets := c.takeGets()
	for _, g := range gets {
		if slices.Contains([]string{"shop/odd-1", "shop/odd-2", "shop/odd-3", "shop/odd-4"}, g) {
			t.Errorf("read %s, whose labels name no revision", g)
		}
	}
}

// Decoded summaries are kept per Secret UID and resourceVersion and per
// cluster and identity: an unchanged release is not read again, a changed
// one is, and another identity reads for itself.
func TestReleaseListCachesSummaries(t *testing.T) {
	h := newHarness(t)
	c := newSecretCluster(t)
	c.use(h)
	c.store(rev("shop", "web", 1, release.StatusDeployed, "0.1.0"))
	c.store(rev("shop", "db", 1, release.StatusDeployed, "0.1.0"))

	ok[[]Release](t, h.do(http.MethodGet, "/releases", nil))
	if gets := c.takeGets(); len(gets) != 2 {
		t.Fatalf("first list read %v", gets)
	}
	ok[[]Release](t, h.do(http.MethodGet, "/releases", nil))
	if gets := c.takeGets(); len(gets) != 0 {
		t.Fatalf("an unchanged list read %v again", gets)
	}

	// An upgrade supersedes revision 1 (a new resourceVersion) and adds 2.
	c.store(rev("shop", "web", 1, release.StatusSuperseded, "0.1.0"))
	c.store(rev("shop", "web", 2, release.StatusDeployed, "0.2.0"))
	got := ok[[]Release](t, h.do(http.MethodGet, "/releases", nil))
	if gets := c.takeGets(); !slices.Equal(gets, []string{"shop/sh.helm.release.v1.web.v2"}) {
		t.Fatalf("after an upgrade the list read %v", gets)
	}
	if got[1].Name != "web" || got[1].Revision != 2 {
		t.Fatalf("list = %+v", got)
	}
	// A status change in place (same Secret, new resourceVersion).
	c.store(rev("shop", "web", 2, release.StatusFailed, "0.2.0"))
	got = ok[[]Release](t, h.do(http.MethodGet, "/releases", nil))
	if gets := c.takeGets(); len(gets) != 1 || got[1].Status != "failed" {
		t.Fatalf("after a status change: read %v, list %+v", gets, got)
	}

	// Another cluster's runtime does not see these summaries.
	h.rt = kube.NewRuntimeForTest(store.Cluster{ID: 2, Name: "other"}, c.cs, nil)
	ok[[]Release](t, h.do(http.MethodGet, "/releases", nil))
	if gets := c.takeGets(); len(gets) != 2 {
		t.Fatalf("another cluster's list read %v", gets)
	}
}

// A credential that may list release Secrets but not read them one by one
// gets the list Helm itself reads (every revision, in full).
func TestReleaseListWithListOnlyAccess(t *testing.T) {
	h := newHarness(t)
	c := newSecretCluster(t)
	c.use(h)
	c.store(rev("shop", "web", 1, release.StatusSuperseded, "0.1.0"))
	c.store(rev("shop", "web", 2, release.StatusDeployed, "0.2.0"))
	c.store(rev("blog", "api", 1, release.StatusDeployed, "0.1.0"))
	c.cs.PrependReactor("get", "secrets", func(a k8stesting.Action) (bool, runtime.Object, error) {
		c.mu.Lock()
		c.gets = append(c.gets, a.GetNamespace()+"/"+a.(k8stesting.GetAction).GetName())
		c.mu.Unlock()
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, a.(k8stesting.GetAction).GetName(), errors.New("get is not allowed"))
	})

	got := ok[[]Release](t, h.do(http.MethodGet, "/releases", nil))
	if len(got) != 2 || got[1].Name != "web" || got[1].Revision != 2 {
		t.Fatalf("list = %+v", got)
	}
	if want := helmList(t, h, ""); !reflect.DeepEqual(got, want) {
		t.Fatalf("list = %+v, want %+v", got, want)
	}
	if len(c.takeGets()) == 0 {
		t.Fatal("the list never tried to read a Secret")
	}
}

// When the request ends, the list stops: no further pages, no further
// Secrets read.
func TestReleaseListStopsWhenCancelled(t *testing.T) {
	h := newHarness(t)
	c := newSecretCluster(t)
	c.use(h)
	const releases = 40
	for i := range releases {
		c.store(rev("shop", fmt.Sprintf("app-%02d", i), 1, release.StatusDeployed, "0.1.0"))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.cs.PrependReactor("get", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		cancel()
		return false, nil, nil
	})
	_, err := h.p.listReleases(ctx, h.rt, "")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled list: %v", err)
	}
	if gets := c.takeGets(); len(gets) == 0 || len(gets) > decodeWorkers {
		t.Fatalf("a cancelled list read %d Secrets, want at most %d of %d", len(gets), decodeWorkers, releases)
	}

	// Cancelled while paging.
	defer func(size int64) { releasePageSize = size }(releasePageSize)
	releasePageSize = 5
	ctx, cancel = context.WithCancel(context.Background())
	source := h.p.secretSource
	h.p.secretSource = func(ctx context.Context, rt *kube.Runtime) (*releaseSource, error) {
		src, err := source(ctx, rt)
		if err != nil {
			return nil, err
		}
		list := src.listMeta
		src.listMeta = func(ctx context.Context, namespace string, opts metav1.ListOptions) (*metav1.PartialObjectMetadataList, error) {
			out, err := list(ctx, namespace, opts)
			cancel()
			return out, err
		}
		return src, nil
	}
	c.takePages()
	if _, err := h.p.listReleases(ctx, h.rt, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("list cancelled while paging: %v", err)
	}
	if pages := c.takePages(); len(pages) != 1 {
		t.Fatalf("a list cancelled after its first page read %d pages", len(pages))
	}
}

// Helm's own reads (release detail, values, manifests, and the list's
// fallback) take the request's context through the REST getter: a request
// in flight ends with it.
func TestRESTGetterEndsRequestsWithTheContext(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	defer close(release)
	apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer apiServer.Close()

	ctx, cancel := context.WithCancel(context.Background())
	getter := &restGetter{config: &rest.Config{Host: apiServer.URL}, ctx: ctx}
	cfg, err := getter.ToRESTConfig()
	if err != nil {
		t.Fatal(err)
	}
	client, err := rest.HTTPClientFor(cfg)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		// A background context, as Helm's storage driver uses.
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, apiServer.URL+"/api/v1/namespaces/shop/secrets", nil)
		res, err := client.Do(req)
		if err == nil {
			_ = res.Body.Close()
		}
		done <- err
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("request after cancel: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the request outlived its context")
	}
	// Later requests fail at once.
	if _, err := client.Get(apiServer.URL + "/api"); !errors.Is(err, context.Canceled) {
		t.Fatalf("request with an ended context: %v", err)
	}
}

// A release whose decompressed JSON exceeds maxReleaseJSON is refused
// without being read to its end.
func TestDecodeReleaseBoundsDecompression(t *testing.T) {
	old := maxReleaseJSON
	maxReleaseJSON = 1 << 10
	t.Cleanup(func() { maxReleaseJSON = old })
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write([]byte(`{"name":"big","info":{"notes":"` + strings.Repeat("x", 4<<10) + `"}}`))
	_ = zw.Close()
	if _, err := decodeRelease([]byte(base64.StdEncoding.EncodeToString(buf.Bytes()))); err == nil {
		t.Fatal("decoded a release larger than the bound")
	}
	buf.Reset()
	zw = gzip.NewWriter(&buf)
	_, _ = zw.Write([]byte(`{"name":"small"}`))
	_ = zw.Close()
	if rel, err := decodeRelease([]byte(base64.StdEncoding.EncodeToString(buf.Bytes()))); err != nil || rel.Name != "small" {
		t.Fatalf("small release: %v, %v", rel, err)
	}
}
