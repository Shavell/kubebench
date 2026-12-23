// Package api serves the HTTP API the frontend consumes
// (docs/design-v0.5.md §3-§4): authentication, users, the cluster
// inventory, the audit log, plugins and the Kubernetes endpoints of each
// user's active cluster. Every route is registered through Server.handle
// with the access level it requires; see router.go.
package api

import (
	"net/http"
	"runtime"
	"slices"
	"strings"
	"time"

	"kubebench/internal/config"
	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
	"kubebench/internal/store"
	"kubebench/internal/svcproxy"
	"kubebench/internal/updates"
	"kubebench/internal/watch"
)

// BuildInfo identifies the running binary (§1).
type BuildInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
}

// Server holds the API's dependencies. Create it with New.
type Server struct {
	cfg     *config.Config
	store   *store.Store
	manager *kube.Manager
	build   BuildInfo
	plugins []plugin.Plugin // built-in backend plugins, ordered by id

	mux *http.ServeMux
	// routeTable lists every route register added to mux, in order.
	routeTable []routeInfo
	limiter    *loginLimiter
	// passwordChecks bounds the local sign-ins checking a password at
	// once: each costs a bcrypt comparison, and a flood must not take
	// every CPU from the other users.
	passwordChecks chan struct{}
	detect         *detectCache
	streams        streamSettings // log streams and terminals
	// streamLimits counts each user's open log streams and terminals.
	streamLimits *streamLimiter
	// updates checks for new releases (§7.11).
	updates *updates.Checker
	// life ends the streams and terminals when the server stops.
	life *lifecycle
	// grants are the service browser's open sessions (§7.14).
	grants *svcproxy.Grants
	// board carries the changes of KubeBench's own data to the live-update
	// streams of every cluster (§7.10 internal topics).
	board *watch.Board
	// ident is the external-identity setup (§3.6).
	ident identityState
}

// New wires every route. plugins are the built-in backend plugins to mount
// (plugin.All() in production); their ids must be valid and unique.
func New(cfg *config.Config, st *store.Store, manager *kube.Manager, build BuildInfo, plugins []plugin.Plugin) *Server {
	s := &Server{
		cfg:     cfg,
		store:   st,
		manager: manager,
		build:   build,
		plugins: slices.Clone(plugins),
		mux:     http.NewServeMux(),
		limiter: newLoginLimiter(time.Now, cfg.LoginMaxFailuresPerIP),

		passwordChecks: make(chan struct{}, 2*runtime.GOMAXPROCS(0)),
		detect:         newDetectCache(time.Now),
		streams:        defaultStreamSettings(),

		streamLimits: newStreamLimiter(),
		updates:      updates.New(updates.Options{URL: cfg.UpdateURL, Version: build.Version}),
		life:         newLifecycle(),
		grants:       svcproxy.NewGrants(time.Now),
		board:        watch.NewBoard(),
	}
	slices.SortFunc(s.plugins, func(a, b plugin.Plugin) int {
		return strings.Compare(a.Manifest().ID, b.Manifest().ID)
	})
	s.initIdentity()
	s.routes()
	return s
}

// Handler is the complete HTTP handler: the API, external plugin files
// and, when spa is non-nil, the single-page app for every other GET.
// Cross-origin mutations are rejected for all of them.
func (s *Server) Handler(spa http.Handler) http.Handler {
	return s.securityHeaders(s.checkOrigin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The separate proxy origin (§7.14) serves the service browser's
		// proxy and nothing else.
		if s.onProxyOrigin(r) && !isProxyPath(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		if spa != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			if _, pattern := s.mux.Handler(r); pattern == "" {
				spa.ServeHTTP(w, r)
				return
			}
		}
		s.mux.ServeHTTP(w, r)
	})))
}

// handleUnknownAPI answers /api/ paths no route matches, in JSON: 405 with
// an Allow header when the path exists for other methods, else 404.
func (s *Server) handleUnknownAPI(w http.ResponseWriter, r *http.Request) {
	var allowed []string
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		probe := r.Clone(r.Context())
		probe.Method = method
		if _, pattern := s.mux.Handler(probe); pattern != "" && pattern != "/api/" {
			allowed = append(allowed, method)
		}
	}
	if len(allowed) == 0 {
		writeErr(w, fail(http.StatusNotFound, plugin.CodeNotFound, reasonNoEndpoint, reason.Params{"path": r.URL.Path}))
		return
	}
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	writeErr(w, fail(http.StatusMethodNotAllowed, plugin.CodeBadRequest, reasonMethodNotAllowed, reason.Params{"method": r.Method, "path": r.URL.Path}))
}

// securityHeaders sets the headers of KubeBench's own pages and API
// answers: they may not be framed by another site, are never sniffed as
// another content type, send the referrer to KubeBench only, and over TLS
// ask browsers to keep using HTTPS. They are set before next runs, so a
// handler that sets one of them itself wins. The service proxy's pages
// (framed by KubeBench, §7.14) and the passthrough's cluster answers set
// their own.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isProxyPath(r.URL.Path) && !strings.HasPrefix(r.URL.Path, passthroughPrefix) {
			h := w.Header()
			h.Set("X-Frame-Options", "DENY")
			h.Set("Content-Security-Policy", "frame-ancestors 'none'")
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "same-origin")
			if s.requestOverTLS(r) {
				h.Set("Strict-Transport-Security", "max-age=31536000")
			}
		}
		next.ServeHTTP(w, r)
	})
}
