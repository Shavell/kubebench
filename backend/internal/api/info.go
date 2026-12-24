package api

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"kubebench/internal/kube"
	"kubebench/internal/logsafe"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
	"kubebench/internal/store"
)

// probeWait bounds how long /api/info waits for a fresh runtime's
// capability probe, so capabilities are not reported false merely because
// the probe is still running (§4.1).
const probeWait = 3 * time.Second

type clusterSummary struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Environment string `json:"environment"`
	ReadOnly    bool   `json:"readOnly"`
	// Platform is null until the cluster's runtime is built (§7.12).
	Platform *platformView `json:"platform"`
}

type features struct {
	PathKubeconfig  bool `json:"pathKubeconfig"`
	ExternalPlugins bool `json:"externalPlugins"`
	// AmbientCloudIdentity: pasted EKS, GKE and AKS kubeconfigs may sign
	// in with the server's own cloud identity (§7.12).
	AmbientCloudIdentity bool `json:"ambientCloudIdentity"`
}

type infoView struct {
	Version            string            `json:"version"`
	Commit             string            `json:"commit"`
	User               string            `json:"user"`
	Role               string            `json:"role"`
	MustChangePassword bool              `json:"mustChangePassword"`
	AuthSource         string            `json:"authSource"`
	Context            string            `json:"context"`
	Server             string            `json:"server"`
	Cluster            *clusterSummary   `json:"cluster"`
	Permissions        permissions       `json:"permissions"`
	Capabilities       kube.Capabilities `json:"capabilities"`
	Features           features          `json:"features"`
	ClusterError       string            `json:"clusterError"`
	// ClusterErrorReason and ClusterErrorParams let the UI translate
	// ClusterError (§3.3).
	ClusterErrorReason string        `json:"clusterErrorReason,omitempty"`
	ClusterErrorParams reason.Params `json:"clusterErrorParams,omitempty"`
	// Impersonation is whom the caller's requests to the cluster are sent
	// as (§7.20); null when the cluster does not impersonate.
	Impersonation *impersonationView `json:"impersonation"`
}

// setClusterError records why no cluster can be used.
func (v *infoView) setClusterError(err error) {
	why := reason.From(err)
	v.ClusterError, v.ClusterErrorReason, v.ClusterErrorParams = why.Error(), why.Code.String(), why.Params
}

// handleInfo describes the session for the app's boot (§4.1). It
// activates a cluster when none is usable (see selectCluster).
func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request, c *call) {
	info := infoView{
		Version:            s.build.Version,
		Commit:             s.build.Commit,
		User:               c.user.Username,
		Role:               c.user.Role,
		MustChangePassword: c.user.MustChangePassword,
		AuthSource:         c.user.Source,
		Permissions:        permissionsFor(c.user, "", nil),
		Features: features{
			PathKubeconfig:       s.cfg.AllowPathKubeconfig,
			ExternalPlugins:      isDir(s.cfg.PluginsDir),
			AmbientCloudIdentity: s.cfg.AllowAmbientCloudIdentity,
		},
	}
	cluster, role, err := s.selectCluster(c.user)
	if err != nil {
		info.setClusterError(err)
		plugin.WriteJSON(w, info)
		return
	}
	describe := func(cluster *store.Cluster, role string) {
		info.Context = cluster.Name
		info.Cluster = &clusterSummary{ID: cluster.ID, Name: cluster.Name, Environment: cluster.Environment, ReadOnly: cluster.ReadOnly}
		info.Permissions = permissionsFor(c.user, role, cluster)
	}
	describe(cluster, role)
	// A retry reads the same (now active) cluster again; see runtimeFor.
	cluster, rt, err := s.runtimeFor(cluster, func() (*store.Cluster, error) {
		fresh, freshRole, err := s.activeCluster(c.user)
		if err == nil {
			role = freshRole
		}
		return fresh, err
	})
	if refusal, ok := rereadFailed(err); ok {
		info.Context, info.Cluster, info.Permissions = "", nil, permissionsFor(c.user, "", nil)
		info.setClusterError(refusal)
		plugin.WriteJSON(w, info)
		return
	}
	describe(cluster, role)
	if err != nil {
		if !isAPIError(err) {
			err = reason.New(reasonClusterDown, reason.Params{"cluster": cluster.Name, "detail": err.Error()})
		}
		info.setClusterError(err)
		plugin.WriteJSON(w, info)
		return
	}
	info.Server = rt.Config.Host
	// The probe and cloud detection run side by side: one deadline for both.
	wait, cancel := context.WithTimeout(r.Context(), probeWait)
	defer cancel()
	// With impersonation (§7.20) the capabilities are the caller's, from
	// their view's probe; a refused view makes the cluster unusable for
	// them, with the reason.
	view, id, err := s.userRuntime(c.user, role, rt)
	info.Impersonation = describeIdentity(id)
	if err != nil {
		info.setClusterError(err)
		info.Cluster.Platform = activePlatform(wait, rt)
		plugin.WriteJSON(w, info)
		return
	}
	info.Capabilities = probedCaps(wait, view)
	info.Cluster.Platform = activePlatform(wait, rt)
	plugin.WriteJSON(w, info)
}

// probedCaps returns rt's capabilities once its first probe finished,
// waiting at most probeWait; a probe still unfinished after that reports
// none. A result that left capabilities unchecked (probeIncomplete) and
// is no longer fresh has the probe run again in the background (see
// kube.Runtime.Reprobe); the next call reports its result.
func probedCaps(ctx context.Context, rt *kube.Runtime) kube.Capabilities {
	ctx, cancel := context.WithTimeout(ctx, probeWait)
	defer cancel()
	_ = rt.WaitProbed(ctx)
	rt.Reprobe()
	return rt.Caps()
}

func (s *Server) handleVersion(w http.ResponseWriter, _ *http.Request, _ *call) {
	plugin.WriteJSON(w, s.build)
}

// handleHealthz is the liveness check: the process answers. It looks at
// nothing else, so a database problem never restarts the server.
func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request, _ *call) {
	plugin.WriteJSON(w, map[string]string{"status": "ok"})
}

// readyTimeout bounds the database check of /readyz.
const readyTimeout = 2 * time.Second

// handleReadyz is the readiness check: the server is not stopping and
// its database answers a read within readyTimeout. It does not check
// that the database can be written.
func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request, _ *call) {
	ready := s.life.stopping.Err() == nil
	if ready {
		ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
		defer cancel()
		if err := s.store.Ready(ctx); err != nil {
			log.Printf("[readyz] the database is not ready: %s", logsafe.Text(err.Error()))
			ready = false
		}
	}
	if !ready {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"status":"unavailable"}` + "\n"))
		return
	}
	plugin.WriteJSON(w, map[string]string{"status": "ok"})
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
