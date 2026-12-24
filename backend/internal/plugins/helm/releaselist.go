package helm

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"

	"kubebench/internal/kube"
)

// The release list (GET /releases) reads what Helm's own list reads, the
// release Secrets, but not all of them in full: Helm's list decodes every
// revision of every release, while the list shows only the latest. It
// lists the metadata of the Secrets labelled owner=helm, page by page,
// picks the highest revision of each release from the name and version
// labels, and reads and decodes only that Secret (the one before when it
// cannot be decoded, as Helm's list skips such a revision). Decoded
// summaries are kept by Secret UID and resourceVersion, so an unchanged
// release is not read again.

var (
	// releasePageSize is the page size of the release Secret list, as
	// client-go's pager uses; a variable for tests.
	releasePageSize int64 = 500
	// releaseSecretsLabel selects the Secrets Helm keeps releases in.
	releaseSecretsLabel = "owner=helm"
	secretsResource     = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}
)

// decodeWorkers bounds how many release Secrets one list reads and decodes
// at a time.
const decodeWorkers = 8

// releaseReadTimeout bounds every read of releases (list, detail, values,
// notes, manifest), also when the server's request timeout is off.
const releaseReadTimeout = 2 * time.Minute

// readContext is the context of a read route: the request's, so that the
// work ends when the client goes away, bounded by releaseReadTimeout.
// Mutations never get it: cutting one short would leave its release
// pending.
func readContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, releaseReadTimeout)
}

// releaseSource reads release Secrets for the list.
type releaseSource struct {
	// listMeta lists one page of the metadata of the Secrets in namespace
	// ("" = all) that opts select.
	listMeta func(ctx context.Context, namespace string, opts metav1.ListOptions) (*metav1.PartialObjectMetadataList, error)
	// secrets reads single Secrets.
	secrets corev1client.SecretsGetter
}

// newReleaseSource builds the list's clients for rt's cluster like Helm's
// own (restGetter: pinned to the API server, as rt's user), over one HTTP
// client.
func newReleaseSource(ctx context.Context, rt *kube.Runtime) (*releaseSource, error) {
	cfg, err := (&restGetter{config: rt.Config, ctx: ctx}).ToRESTConfig()
	if err != nil {
		return nil, err
	}
	httpClient, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, err
	}
	core, err := corev1client.NewForConfigAndClient(cfg, httpClient)
	if err != nil {
		return nil, err
	}
	meta, err := metadata.NewForConfigAndClient(metadata.ConfigFor(cfg), httpClient)
	if err != nil {
		return nil, err
	}
	return &releaseSource{
		listMeta: func(ctx context.Context, namespace string, opts metav1.ListOptions) (*metav1.PartialObjectMetadataList, error) {
			return meta.Resource(secretsResource).Namespace(namespace).List(ctx, opts)
		},
		secrets: core,
	}, nil
}

// listReleases lists the latest revision of every release in namespace
// ("" = all namespaces), uninstalled ones kept with --keep-history
// included, sorted by namespace and name. Releases kept by a storage
// driver other than Secrets, and credentials that may list release
// Secrets but not get them, get Helm's own list.
func (p *Plugin) listReleases(ctx context.Context, rt *kube.Runtime, namespace string) ([]Release, error) {
	cfg, err := p.actions(ctx, rt, namespace)
	if err != nil {
		return nil, err
	}
	if cfg.Releases == nil || cfg.Releases.Driver == nil || cfg.Releases.Name() != driver.SecretsDriverName {
		return listAllRevisions(cfg, namespace == "")
	}
	src, err := p.secretSource(ctx, rt)
	if err != nil {
		return nil, err
	}
	out, err := p.listLatestSecrets(ctx, rt, src, namespace)
	if errors.Is(err, errSecretGetRefused) {
		return listAllRevisions(cfg, namespace == "")
	}
	return out, err
}

// errSecretGetRefused: the credential may not get a release Secret.
var errSecretGetRefused = errors.New("reading a release Secret was refused")

// secretRevision is a release Secret (one revision) as its metadata describes it.
type secretRevision struct {
	namespace, name string // of the Secret
	release         string // the release's name (label "name")
	version         int    // the revision (label "version")
	uid             types.UID
	resourceVersion string
}

// parseSecretRevision reads a release Secret's labels; ok is false when
// they name no release revision.
func parseSecretRevision(m *metav1.PartialObjectMetadata) (secretRevision, bool) {
	name := m.Labels["name"]
	version, err := strconv.Atoi(m.Labels["version"])
	if name == "" || err != nil || version <= 0 {
		return secretRevision{}, false
	}
	return secretRevision{
		namespace: m.Namespace, name: m.Name, release: name, version: version,
		uid: m.UID, resourceVersion: m.ResourceVersion,
	}, true
}

// listSecretRevisions lists the release Secrets in namespace ("" = all):
// most recent data (no resourceVersion), in pages of releasePageSize. A
// continue token that expired while paging restarts the list once.
func listSecretRevisions(ctx context.Context, src *releaseSource, namespace string) ([]secretRevision, error) {
	var out []secretRevision
	opts := metav1.ListOptions{LabelSelector: releaseSecretsLabel, Limit: releasePageSize}
	restarted := false
	for {
		page, err := src.listMeta(ctx, namespace, opts)
		if err != nil {
			if opts.Continue != "" && apierrors.IsResourceExpired(err) && !restarted {
				restarted = true
				out = out[:0]
				opts.Continue = ""
				continue
			}
			return nil, err
		}
		for i := range page.Items {
			if s, ok := parseSecretRevision(&page.Items[i]); ok {
				out = append(out, s)
			}
		}
		if page.Continue == "" {
			return out, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		opts.Continue = page.Continue
	}
}

// listLatestSecrets is listReleases from the release Secrets.
func (p *Plugin) listLatestSecrets(ctx context.Context, rt *kube.Runtime, src *releaseSource, namespace string) ([]Release, error) {
	secrets, err := listSecretRevisions(ctx, src, namespace)
	if err != nil {
		return nil, err
	}
	// The revisions of each release, newest first.
	byRelease := map[[2]string][]secretRevision{}
	for _, s := range secrets {
		key := [2]string{s.namespace, s.release}
		byRelease[key] = append(byRelease[key], s)
	}
	groups := make([][]secretRevision, 0, len(byRelease))
	for _, revisions := range byRelease {
		sort.Slice(revisions, func(i, j int) bool { return revisions[i].version > revisions[j].version })
		groups = append(groups, revisions)
	}

	scope := summaryScope(rt)
	found := make([]*Release, len(groups))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(decodeWorkers)
	for i, revisions := range groups {
		if gctx.Err() != nil {
			break
		}
		g.Go(func() error {
			r, err := p.latestRevision(gctx, src, scope, revisions)
			found[i] = r
			return err
		})
	}
	err = g.Wait()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	p.summaries.prune(time.Now())

	out := make([]Release, 0, len(found))
	for _, r := range found {
		// Every state, as Helm's list --all shows.
		if r != nil && action.ListAll&action.ListAll.FromName(r.Status) != 0 {
			out = append(out, *r)
		}
	}
	sortReleases(out)
	return out, nil
}

// latestRevision is the summary of the newest revision among revisions
// (newest first) that can be decoded; nil when none can, or all are gone.
func (p *Plugin) latestRevision(ctx context.Context, src *releaseSource, scope string, revisions []secretRevision) (*Release, error) {
	for _, s := range revisions {
		if cached, ok := p.summaries.get(scope, s.uid, s.resourceVersion); ok {
			if cached == nil {
				continue // known to be undecodable
			}
			return cached, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		secret, err := src.secrets.Secrets(s.namespace).Get(ctx, s.name, metav1.GetOptions{})
		switch {
		case apierrors.IsNotFound(err):
			continue // removed since the list
		case apierrors.IsForbidden(err):
			return nil, errSecretGetRefused
		case err != nil:
			return nil, err
		}
		rel, err := decodeRelease(secret.Data["release"])
		if err != nil {
			p.summaries.put(scope, secret.UID, secret.ResourceVersion, nil)
			continue
		}
		summary := summarize(rel)
		p.summaries.put(scope, secret.UID, secret.ResourceVersion, &summary)
		return &summary, nil
	}
	return nil, nil
}

// gzipMagic starts a gzip stream.
var gzipMagic = []byte{0x1f, 0x8b, 0x08}

// maxReleaseJSON bounds a release's decompressed JSON, so a small Secret
// that expands enormously cannot exhaust the server's memory. A release
// Secret is at most 1 MiB; its manifests and values rarely decompress to
// more than a few MiB.
var maxReleaseJSON int64 = 64 << 20

// errReleaseTooLarge reports a release whose JSON exceeds maxReleaseJSON.
var errReleaseTooLarge = errors.New("release too large to decode")

// decodeRelease decodes a release Secret's "release" value as Helm's
// Secrets driver stores it: base64 of the release's JSON, gzipped unless
// it was stored before Helm compressed releases.
func decodeRelease(data []byte) (*release.Release, error) {
	b, err := base64.StdEncoding.DecodeString(string(data))
	if err != nil {
		return nil, err
	}
	if len(b) > 3 && bytes.Equal(b[:3], gzipMagic) {
		r, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		defer r.Close()
		if b, err = io.ReadAll(io.LimitReader(r, maxReleaseJSON+1)); err != nil {
			return nil, err
		}
		if int64(len(b)) > maxReleaseJSON {
			return nil, errReleaseTooLarge
		}
	}
	var rel release.Release
	if err := json.Unmarshal(b, &rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

// listAllRevisions is Helm's own list: every revision decoded, the latest
// of each release kept.
func listAllRevisions(cfg *action.Configuration, allNamespaces bool) ([]Release, error) {
	list := action.NewList(cfg)
	list.All = true
	list.AllNamespaces = allNamespaces
	list.SetStateMask()
	releases, err := list.Run()
	if err != nil {
		return nil, err
	}
	out := make([]Release, 0, len(releases))
	for _, r := range releases {
		out = append(out, summarize(r))
	}
	sortReleases(out)
	return out, nil
}

func sortReleases(out []Release) {
	sort.Slice(out, func(i, j int) bool {
		if out[i].Namespace != out[j].Namespace {
			return out[i].Namespace < out[j].Namespace
		}
		return out[i].Name < out[j].Name
	})
}

const (
	// summaryTTL is how long a summary no list used stays cached.
	summaryTTL = 15 * time.Minute
	// maxSummaries bounds the cache; the least recently used go first.
	maxSummaries = 20000
)

// summaryCache keeps the summaries of decoded release Secrets by Secret
// UID and resourceVersion, apart for each cluster and identity (a user's
// view reads with that user's access, §7.20). A nil summary marks a
// Secret that cannot be decoded.
type summaryCache struct {
	mu      sync.Mutex
	entries map[summaryKey]*cachedSummary
}

type summaryKey struct {
	scope string
	uid   types.UID
}

type cachedSummary struct {
	resourceVersion string
	release         *Release
	used            time.Time
}

func newSummaryCache() *summaryCache {
	return &summaryCache{entries: map[summaryKey]*cachedSummary{}}
}

// summaryScope names whose reads a runtime's summaries are.
func summaryScope(rt *kube.Runtime) string {
	return strconv.FormatInt(rt.Cluster.ID, 10) + "\x00" + rt.IdentityKey()
}

// get answers whether the Secret's summary at resourceVersion is cached,
// and the summary (nil: undecodable). A Secret without a UID or
// resourceVersion is never cached.
func (c *summaryCache) get(scope string, uid types.UID, resourceVersion string) (*Release, bool) {
	if uid == "" || resourceVersion == "" {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[summaryKey{scope, uid}]
	if !ok || e.resourceVersion != resourceVersion {
		return nil, false
	}
	e.used = time.Now()
	if e.release == nil {
		return nil, true
	}
	r := *e.release
	return &r, true
}

func (c *summaryCache) put(scope string, uid types.UID, resourceVersion string, r *Release) {
	if uid == "" || resourceVersion == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[summaryKey{scope, uid}] = &cachedSummary{resourceVersion: resourceVersion, release: r, used: time.Now()}
}

// prune drops the summaries no list used for summaryTTL, then the least
// recently used beyond maxSummaries.
func (c *summaryCache) prune(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, e := range c.entries {
		if now.Sub(e.used) > summaryTTL {
			delete(c.entries, k)
		}
	}
	if len(c.entries) <= maxSummaries {
		return
	}
	keys := make([]summaryKey, 0, len(c.entries))
	for k := range c.entries {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return c.entries[keys[i]].used.Before(c.entries[keys[j]].used) })
	for _, k := range keys[:len(keys)-maxSummaries] {
		delete(c.entries, k)
	}
}
