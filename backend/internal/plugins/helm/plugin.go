// Package helm is the built-in Helm plugin (docs/design.md §7.4):
// releases (list, detail, values and manifest per revision, install,
// upgrade, rollback, uninstall), chart repositories, chart search and
// chart uploads for offline installs, through the Helm v3 SDK.
//
// Releases live in the cluster (Secrets, like the helm CLI keeps them);
// repositories, caches and uploads under $KUBEBENCH_DATA_DIR/helm, shared
// by every cluster. Routes are served under /api/plugins/helm/.
package helm

import (
	"context"
	"net/http"

	"helm.sh/helm/v3/pkg/action"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

func init() { plugin.Register(New()) }

// Plugin implements plugin.Plugin and plugin.Starter.
type Plugin struct {
	// env is set by Start, before the server accepts requests.
	env *environment
	// actions builds the Helm action configuration for a namespace of a
	// cluster ("" = all namespaces) whose reads end with ctx (reads only:
	// mutations pass context.Background()); tests replace it with
	// in-memory release storage.
	actions func(ctx context.Context, rt *kube.Runtime, namespace string) (*action.Configuration, error)
	// secretSource builds the clients the release list reads release
	// Secrets with; tests replace it with fakes.
	secretSource func(ctx context.Context, rt *kube.Runtime) (*releaseSource, error)
	// summaries caches the release list's decoded summaries.
	summaries *summaryCache
}

// New returns the plugin; it serves once Start has prepared its data
// directory.
func New() *Plugin {
	p := &Plugin{secretSource: newReleaseSource, summaries: newSummaryCache()}
	p.actions = func(ctx context.Context, rt *kube.Runtime, namespace string) (*action.Configuration, error) {
		return p.env.newActionConfig(ctx, rt, namespace)
	}
	return p
}

func (p *Plugin) Manifest() plugin.Manifest {
	return plugin.Manifest{
		ID:          "helm",
		Name:        "Helm",
		Version:     "0.5.0",
		Description: "Helm releases, repositories and charts",
		Category:    "tools",
	}
}

// Start prepares $KUBEBENCH_DATA_DIR/helm and removes expired uploads
// until ctx ends.
func (p *Plugin) Start(ctx context.Context, host plugin.Host) error {
	env, err := newEnvironment(host.DataDir)
	if err != nil {
		return err
	}
	p.env = env
	go env.sweepUploads(ctx)
	return nil
}

// Detect needs the release Secrets: Helm keeps every release in Secrets
// labelled owner=helm, so listing them in all namespaces covers both
// reading releases and RBAC. A namespace-scoped credential that may list
// them in some namespaces (the capability probe's HelmNamespaces, §7.16)
// counts as well: its releases are listed per namespace. The router runs
// Detect after the runtime's capability probe and caches it for a minute.
func (p *Plugin) Detect(ctx context.Context, rt *kube.Runtime) plugin.Status {
	_, err := rt.CS.CoreV1().Secrets("").List(ctx, metav1.ListOptions{LabelSelector: "owner=helm", Limit: 1})
	if err != nil {
		if len(rt.Caps().HelmNamespaces) > 0 {
			return plugin.Status{Available: true}
		}
		return plugin.Unavailable(reasonUnavailable, reason.Params{"detail": err.Error()})
	}
	return plugin.Status{Available: true}
}

var errNotStarted = reason.New(reasonNotStarted, nil)

// Routes registers §7.4's endpoints. Install and upgrade need write even
// for a dry run: Helm's server-side dry run runs template lookups with
// KubeBench's own credential. Release values often carry credentials, so
// reading them, and the notes rendered from them, needs exec, like
// revealing a Secret; manifests are served
// at read level with Secret values redacted. Fetching from an OCI
// registry (any host the caller names) needs write, while added
// repositories are the admin's allow-list. Repositories are shared by
// every cluster: admins add and remove them and update their indexes,
// whatever cluster is active (plugin.Global).
//
// Install, upgrade, rollback and uninstall are long-running: they bound
// themselves (actionTimeout for hooks and deletions, downloadWait and
// downloadTimeout for the chart), as cutting one short at the request
// timeout would leave its release pending. Every other route ends at the
// request timeout.
func (p *Plugin) Routes(r plugin.Router) {
	handle := func(method, path string, access plugin.Access, h plugin.HandlerFunc) {
		r.Handle(method, path, access, func(w http.ResponseWriter, req *http.Request, c *plugin.Context) {
			if p.env == nil {
				plugin.WriteError(w, http.StatusServiceUnavailable, plugin.CodeInternal, errNotStarted)
				return
			}
			h(w, req, c)
		})
	}
	handle(http.MethodGet, "/releases", plugin.AccessRead, p.handleListReleases)
	handle(http.MethodGet, "/releases/{ns}/{name}", plugin.AccessRead, p.handleGetRelease)
	handle(http.MethodGet, "/releases/{ns}/{name}/values", plugin.AccessExec, p.handleReleaseValues)
	handle(http.MethodGet, "/releases/{ns}/{name}/notes", plugin.AccessExec, p.handleReleaseNotes)
	handle(http.MethodGet, "/releases/{ns}/{name}/manifest", plugin.AccessRead, p.handleReleaseManifest)
	handle(http.MethodPost, "/releases/{ns}/{name}/rollback", plugin.AccessWrite|plugin.LongRunning, p.handleRollback)
	handle(http.MethodDelete, "/releases/{ns}/{name}", plugin.AccessWrite|plugin.LongRunning, p.handleUninstall)
	handle(http.MethodPost, "/releases/{ns}/{name}/upgrade", plugin.AccessWrite|plugin.LongRunning, p.handleUpgrade)
	handle(http.MethodPost, "/install", plugin.AccessWrite|plugin.LongRunning, p.handleInstall)

	handle(http.MethodGet, "/repos", plugin.AccessRead, p.handleListRepos)
	handle(http.MethodPost, "/repos", plugin.AccessAdmin|plugin.Global, p.handleAddRepo)
	handle(http.MethodDelete, "/repos/{name}", plugin.AccessAdmin|plugin.Global, p.handleRemoveRepo)
	handle(http.MethodPost, "/repos/update", plugin.AccessAdmin|plugin.Global, p.handleUpdateRepos)

	handle(http.MethodGet, "/charts/search", plugin.AccessRead, p.handleSearchCharts)
	handle(http.MethodGet, "/charts/values", plugin.AccessRead, p.handleChartValues)
	// A POST, so that the origin check covers it: a cross-site navigation
	// must not make an operator's session fetch from a host of its choosing.
	handle(http.MethodPost, "/charts/oci/values", plugin.AccessWrite, p.handleOCIChartValues)
	handle(http.MethodPost, "/charts/upload", plugin.AccessWrite, p.handleUploadChart)
}
