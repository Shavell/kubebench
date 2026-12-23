// Package plugin is the contract between KubeBench and its built-in backend
// plugins (docs/design-v0.5.md §5).
//
// A plugin is a Go package under internal/plugins/<id> that calls Register
// from init(). The API server mounts its routes under /api/plugins/<id>/
// behind the same gates as core routes: session, password-change, role and
// read-only checks, auditing, the admin's enable/disable choice and the
// plugin's own Detect result for the caller's active cluster.
package plugin

import (
	"context"
	"net/http"
	"net/url"
	"regexp"

	"kubebench/internal/kube"
	"kubebench/internal/reason"
	"kubebench/internal/store"
	"kubebench/internal/watch"
)

// Access is the permission a plugin route requires (§3.2).
type Access int

const (
	// AccessRead needs a session, an active cluster and any role on it.
	AccessRead Access = iota + 1
	// AccessWrite also needs the operator or admin role and a cluster
	// that is not read-only. Requests are audited.
	AccessWrite
	// AccessExec has the same gate as AccessWrite. Requests are audited.
	AccessExec
	// AccessAdmin needs a global admin. Mutating requests are audited.
	AccessAdmin
	// AccessContribute needs AccessRead plus the operator or admin role,
	// whether or not the cluster is read-only: for KubeBench-side data
	// about a cluster that its other users see (shared notes), never for
	// changes to the cluster itself. Mutating requests are audited.
	AccessContribute
)

// DryRunnable may be combined with AccessWrite or AccessExec
// (AccessWrite|DryRunnable) for a route whose handler honours the
// dryRun=true query parameter. Such requests are checked as AccessRead and
// are not audited, so whenever IsDryRun(r) holds the handler must really
// perform a dry run (e.g. metav1.DryRunAll).
const DryRunnable Access = 1 << 8

// LongRunning may be combined with any level (AccessWrite|LongRunning) for
// a route whose handler bounds its own duration, such as a Helm install
// that waits for hooks. Other routes of levels read, write, exec and
// contribute end at the request timeout (KUBEBENCH_REQUEST_TIMEOUT): their
// context's deadline passes and a cluster call then fails with
// context.DeadlineExceeded, which WriteK8sError reports as 504.
const LongRunning Access = 1 << 9

// ParseBoolFlag accepts only the literal query values "true" and "false".
// The second result reports whether the spelling is valid.
func ParseBoolFlag(raw string) (value, valid bool) {
	return raw == "true", raw == "true" || raw == "false"
}

// QueryBoolFlag reads an optional boolean flag. A malformed query may
// hide a flag, so never use the partial values returned by ParseQuery.
func QueryBoolFlag(r *http.Request, key string) (value, valid bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return false, false
	}
	values, present := q[key]
	if !present {
		return false, true
	}
	if len(values) != 1 {
		return false, false
	}
	return ParseBoolFlag(values[0])
}

// IsDryRun reports whether the request asks for a dry run. The router
// rejects invalid flags before dispatching DryRunnable requests.
func IsDryRun(r *http.Request) bool {
	dryRun, _ := QueryBoolFlag(r, "dryRun")
	return dryRun
}

// Global may be combined with AccessAdmin only (AccessAdmin|Global), for a
// route about KubeBench's server-wide state that never works on a
// cluster, such as Helm's chart repositories. It needs a global admin and
// the plugin enabled, but no active cluster: the router skips the
// expected-cluster pin, the cluster's read-only flag, impersonation and
// Detect, the handler gets a Context without Runtime and Role, and the
// audit row names no cluster.
const Global Access = 1 << 10

// Level is the access level without the DryRunnable, LongRunning and
// Global flags.
func (a Access) Level() Access { return a &^ (DryRunnable | LongRunning | Global) }

// IsDryRunnable reports whether the DryRunnable flag is set.
func (a Access) IsDryRunnable() bool { return a&DryRunnable != 0 }

// IsGlobal reports whether the Global flag is set.
func (a Access) IsGlobal() bool { return a&Global != 0 }

// IsLongRunning reports whether the LongRunning flag is set.
func (a Access) IsLongRunning() bool { return a&LongRunning != 0 }

// Manifest describes a plugin in the Extensions view (GET /api/plugins).
type Manifest struct {
	ID, Name, Version, Description, Category string
}

// Status is a plugin's availability on one cluster. Reason is the English
// explanation of an unavailable plugin; ReasonCode and ReasonParams, set
// by Unavailable, let the UI translate it (§3.3).
type Status struct {
	Available    bool          `json:"available"`
	Reason       string        `json:"reason,omitempty"`
	ReasonCode   string        `json:"reasonCode,omitempty"`
	ReasonParams reason.Params `json:"reasonParams,omitempty"`
}

// Unavailable is the status of a plugin that cannot work on the cluster,
// explained by code with params.
func Unavailable(code reason.Code, params reason.Params) Status {
	return Status{Reason: code.Text(params), ReasonCode: code.String(), ReasonParams: params}
}

// UnavailableFrom is the status explained by err: its reason when it has
// one, else its message alone.
func UnavailableFrom(err error) Status {
	if code, params, ok := reason.Of(err); ok {
		return Status{Reason: err.Error(), ReasonCode: code.String(), ReasonParams: params}
	}
	return Status{Reason: err.Error()}
}

// Context is what a plugin handler gets for one request.
type Context struct {
	// Runtime is the caller's active cluster; nil on Global routes.
	Runtime *kube.Runtime
	User    *store.User
	// Role is the caller's effective role on Runtime's cluster:
	// store.RoleAdmin, store.ClusterRoleOperator or store.ClusterRoleViewer.
	Role string
	// Store is KubeBench's database, for plugins whose data lives in
	// tables of their own (added by a store migration), e.g. notes. Other
	// plugins keep their state in KV.
	Store *store.Store
	// KV is the plugin's persistent key/value space (SQLite plugin_kv).
	// Per-cluster data should prefix keys with "cluster/<clusterID>/".
	KV KV
	// Audit appends an extra audit row, e.g. for an action whose target is
	// only known after the request body was read. The router already
	// records every write, exec and admin mutation.
	Audit func(action, target, detail string)
	// SetAudit refines the router's row for this request (write, exec and
	// admin mutations) once the handler knows what the body names, e.g.
	// target "release/web/shop" and detail {"chart":"podinfo"}. Empty
	// values keep the defaults derived from the URL; for requests that are
	// not audited it does nothing. Never pass secrets: request bodies are
	// not recorded for a reason (§3.4).
	SetAudit func(target, detail string)
	// Publish tells the live-update streams (§7.10) that KubeBench data of
	// an internal topic ("kubebench:<name>", watch.IsInternalTopic)
	// changed, for the subscribers of audience only: the users of a
	// cluster for data they all see, or one user for personal data. Call
	// it after the change is stored. Nil in tests that do not set it.
	Publish func(topic string, audience watch.Audience)
}

// KV is a plugin-scoped persistent key/value store.
type KV interface {
	Get(key string) (value string, ok bool, err error)
	Set(key, value string) error
	Delete(key string) error
	// List returns every entry whose key starts with prefix.
	List(prefix string) (map[string]string, error)
}

// HandlerFunc serves one plugin request.
type HandlerFunc func(w http.ResponseWriter, r *http.Request, c *Context)

// Router registers a plugin's routes.
type Router interface {
	// Handle registers e.g. ("GET", "/applications/{ns}/{name}", AccessRead, h),
	// mounted at /api/plugins/<id>/applications/{ns}/{name}. Paths use
	// net/http ServeMux wildcards and must not be "/" itself.
	Handle(method, path string, access Access, h HandlerFunc)
}

// Plugin is a built-in backend plugin.
type Plugin interface {
	Manifest() Manifest
	Routes(r Router)
	// Detect reports whether the plugin can work on rt's cluster, e.g.
	// whether the CRDs it needs are served. Results are cached per cluster
	// for a minute; unavailable plugins answer 503 plugin_unavailable.
	Detect(ctx context.Context, rt *kube.Runtime) Status
}

var idPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ValidID reports whether id can name a plugin (built-in, external or
// frontend-only): lower-case letters, digits and dashes, at most 40.
func ValidID(id string) bool { return idPattern.MatchString(id) }
