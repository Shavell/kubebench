package api

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
	"kubebench/internal/store"
)

// permissions is the caller's effective permission set on the active
// cluster (src/data/types.ts SessionPermissions).
type permissions struct {
	Role     string `json:"role"` // admin | operator | viewer
	CanRead  bool   `json:"canRead"`
	CanWrite bool   `json:"canWrite"`
	CanExec  bool   `json:"canExec"`
	IsAdmin  bool   `json:"isAdmin"`
	ReadOnly bool   `json:"readOnly"`
}

// permissionsFor derives the permissions from the same rule the router
// enforces (mutationDenied). Without a cluster nothing can be read, and a
// non-admin counts as a viewer.
func permissionsFor(user *store.User, role string, cluster *store.Cluster) permissions {
	p := permissions{Role: role, IsAdmin: user.IsAdmin()}
	if cluster == nil {
		p.Role = store.ClusterRoleViewer
		if user.IsAdmin() {
			p.Role = store.RoleAdmin
		}
		return p
	}
	p.CanRead = true
	p.ReadOnly = cluster.ReadOnly
	p.CanWrite = mutationDenied(role, cluster) == nil
	p.CanExec = p.CanWrite
	return p
}

// mutationDenied explains why role may not write or exec on cluster, or
// returns nil. A read-only cluster refuses everyone, admins included, and
// is reported first, as the UI does.
func mutationDenied(role string, cluster *store.Cluster) error {
	if cluster.ReadOnly {
		return fail(http.StatusForbidden, plugin.CodeClusterReadOnly, reasonReadOnly, reason.Params{"cluster": cluster.Name})
	}
	if role != store.RoleAdmin && role != store.ClusterRoleOperator {
		return fail(http.StatusForbidden, plugin.CodeForbiddenRole, reasonRoleNoChange, reason.Params{"cluster": cluster.Name, "role": role})
	}
	return nil
}

// contributionDenied explains why role may not change data that every
// user of cluster sees (accessContribute), or returns nil. Unlike
// mutationDenied it ignores the read-only flag: such data lives in
// KubeBench, not in the cluster.
func contributionDenied(role string, cluster *store.Cluster) error {
	if role != store.RoleAdmin && role != store.ClusterRoleOperator {
		return fail(http.StatusForbidden, plugin.CodeForbiddenRole, reasonRoleNoContribute, reason.Params{"cluster": cluster.Name, "role": role})
	}
	return nil
}

// browseDenied explains why role may not open the service browser on
// cluster (§7.14), or returns nil: it reaches into the cluster network
// with KubeBench's credential, so it needs the operator or admin role. A
// read-only cluster does not refuse it; the proxy then sends only GET and
// HEAD requests.
func browseDenied(role string, cluster *store.Cluster) error {
	if role != store.RoleAdmin && role != store.ClusterRoleOperator {
		return fail(http.StatusForbidden, plugin.CodeForbiddenRole, reasonRoleNoBrowse, reason.Params{"cluster": cluster.Name, "role": role})
	}
	return nil
}

// activeCluster returns the caller's active cluster and their role on it.
// It never chooses a cluster by itself (only /api/info does, see
// selectCluster), so a request cannot act on a cluster other than the one
// the UI shows.
func (s *Server) activeCluster(user *store.User) (*store.Cluster, string, error) {
	if user.ActiveClusterID == nil {
		return nil, "", fail(http.StatusConflict, plugin.CodeNoCluster, reasonNoActive, nil)
	}
	cluster, err := s.store.GetCluster(*user.ActiveClusterID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, "", fail(http.StatusConflict, plugin.CodeNoCluster, reasonActiveRemoved, nil)
	}
	if err != nil {
		return nil, "", err
	}
	role, err := s.store.ClusterRole(user, cluster.ID)
	if err != nil {
		return nil, "", err
	}
	if role == "" {
		return nil, "", fail(http.StatusConflict, plugin.CodeNoCluster, reasonAccessRevoked, reason.Params{"cluster": cluster.Name})
	}
	return cluster, role, nil
}

// A pin is a precondition only. Resolve the runtime from the same active
// cluster record that passed this check, never from the supplied ID.
func checkExpectedCluster(r *http.Request, cluster *store.Cluster, required bool) error {
	values := r.Header.Values("X-KubeBench-Cluster")
	switch r.Pattern {
	case "GET /api/watch", "GET /api/logs/stream", "GET /api/exec/ws":
		// URL.Query silently drops malformed escapes, which could turn a
		// malformed pin into an unpinned read.
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			return badRequest(reasonInvalidClusterID, nil)
		}
		values = append(values, query["cluster"]...)
	}
	if len(values) == 0 {
		if required {
			return fail(http.StatusPreconditionRequired, plugin.CodeBadRequest, reasonExpectedCluster, nil)
		}
		return nil
	}
	if len(values) != 1 {
		return badRequest(reasonInvalidClusterID, nil)
	}
	if values[0] != "none" {
		id, err := strconv.ParseUint(values[0], 10, 63)
		if err != nil || id == 0 {
			return badRequest(reasonInvalidClusterID, nil)
		}
		if int64(id) == cluster.ID {
			return nil
		}
	}
	return fail(http.StatusConflict, plugin.CodeConflict, reasonClusterChanged, reason.Params{"cluster": cluster.Name})
}

// resolveCluster fills c with the active cluster, the role and the runtime.
func (s *Server) resolveCluster(r *http.Request, c *call, required bool) error {
	read := func() (*store.Cluster, error) {
		cluster, role, err := s.activeCluster(c.user)
		if err != nil {
			return nil, err
		}
		c.cluster, c.role = cluster, role
		return cluster, checkExpectedCluster(r, cluster, required)
	}
	cluster, err := read()
	if err != nil {
		return err
	}
	cluster, rt, err := s.runtimeFor(cluster, read)
	if refusal, ok := rereadFailed(err); ok {
		return refusal
	}
	if errors.Is(err, kube.ErrClusterRemoved) {
		return fail(http.StatusConflict, plugin.CodeNoCluster, reasonActiveRemoved, nil)
	}
	if isAPIError(err) {
		return err
	}
	if err != nil {
		return fail(http.StatusServiceUnavailable, plugin.CodeNoCluster, reasonClusterDown, reason.Params{"cluster": cluster.Name, "detail": err.Error()})
	}
	c.rt = rt
	return nil
}

// runtimeFor returns the runtime of cluster, the record the caller read
// with read. When an admin saved the cluster after that read
// (kube.ErrClusterChanged), it reads again with read, which repeats the
// caller's own checks (role, pin) and must return the same cluster, and
// tries once more with the fresh record, which it returns. A request is
// never moved to another cluster: a record that changes again meanwhile
// is a 409 conflict to retry, and a refusal of read (the cluster removed,
// the access revoked) is returned as is.
func (s *Server) runtimeFor(cluster *store.Cluster, read func() (*store.Cluster, error)) (*store.Cluster, *kube.Runtime, error) {
	rt, err := s.manager.Runtime(cluster)
	if !errors.Is(err, kube.ErrClusterChanged) {
		return cluster, rt, err
	}
	fresh, err := read()
	if err != nil {
		return cluster, nil, rereadError{err}
	}
	if fresh.ID != cluster.ID {
		return cluster, nil, fail(http.StatusConflict, plugin.CodeConflict, reasonClusterChanged, reason.Params{"cluster": fresh.Name})
	}
	rt, err = s.manager.Runtime(fresh)
	if errors.Is(err, kube.ErrClusterChanged) {
		return fresh, nil, fail(http.StatusConflict, plugin.CodeConflict, reasonClusterUpdated, reason.Params{"cluster": fresh.Name})
	}
	return fresh, rt, err
}

// rereadError is runtimeFor's error when the caller's read refused the
// retry; see rereadFailed.
type rereadError struct{ error }

func (e rereadError) Unwrap() error { return e.error }

// rereadFailed returns the error of the caller's own read when runtimeFor
// failed with it: the caller answers it as it answers a first read.
func rereadFailed(err error) (error, bool) {
	var re rereadError
	if errors.As(err, &re) {
		return re.error, true
	}
	return nil, false
}

// isAPIError reports an error that already is an answer (status, code
// and reason).
func isAPIError(err error) bool {
	var ae *apiError
	return errors.As(err, &ae)
}

// impersonate replaces c's runtime with the caller's view of it when the
// cluster impersonates (§7.20). The router calls it after KubeBench's own
// gates, which stay the outer gate: a request they refuse never costs an
// access review.
func (s *Server) impersonate(c *call) error {
	view, id, err := s.userRuntime(c.user, c.role, c.rt)
	c.identity = id
	if err != nil {
		return err
	}
	c.rt = view
	return nil
}

// selectCluster is activeCluster for /api/info: when no usable cluster is
// active it activates the first cluster the caller may use. The app reads
// /api/info at boot and shows the cluster it reports, so switching here
// cannot surprise a request in flight.
func (s *Server) selectCluster(user *store.User) (*store.Cluster, string, error) {
	cluster, role, err := s.activeCluster(user)
	if err == nil || !hasCode(err, plugin.CodeNoCluster) {
		return cluster, role, err
	}
	clusters, err := s.store.ListClusters(user)
	if err != nil {
		return nil, "", err
	}
	for i := range clusters {
		uc := &clusters[i]
		if uc.Source == store.SourceAddress {
			continue // bookmarks cannot be activated
		}
		if err := s.store.SetActiveCluster(user.ID, uc.ID); err != nil {
			return nil, "", err
		}
		user.ActiveClusterID = &uc.ID
		return &uc.Cluster, uc.Role, nil
	}
	if user.IsAdmin() {
		return nil, "", fail(http.StatusConflict, plugin.CodeNoCluster, reasonNoneAdded, nil)
	}
	return nil, "", fail(http.StatusConflict, plugin.CodeNoCluster, reasonNoneAssigned, nil)
}
