package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"

	"kubebench/internal/cloudauth"
	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
	"kubebench/internal/store"
)

// clusterView is one inventory entry (src/data/types.ts ClusterEntry).
type clusterView struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Source      string `json:"source"`
	Active      bool   `json:"active"`
	Context     string `json:"context,omitempty"`
	Server      string `json:"server,omitempty"`
	Address     string `json:"address,omitempty"`
	Error       string `json:"error,omitempty"`
	ReadOnly    bool   `json:"readOnly"`
	Environment string `json:"environment"`
	Role        string `json:"role"` // the caller's effective role on the cluster
	// KubeconfigPath labels where the credentials come from (v0.4 field).
	KubeconfigPath string `json:"kubeconfigPath,omitempty"`
	// Platform is the detected provider and version support (§7.12).
	Platform *platformView `json:"platform"`
	// Admins only: the cloud whose identity signs in to the cluster in
	// process (aws, gcp, azure; "" for other credentials) and the provider
	// of its stored per-cluster credentials ("" = the server's own
	// identity). The credentials themselves are never returned.
	CloudAuth        string `json:"cloudAuth,omitempty"`
	CloudCredentials string `json:"cloudCredentials,omitempty"`
	// Admins only: how the cluster was added (store.Origin*: pasted,
	// path, environment = KUBECONFIG at the first start, incluster,
	// address; unknown for kubeconfigs stored before v0.9).
	Origin string `json:"origin,omitempty"`
	// AllowedNamespaces is the admin's namespace list for credentials
	// that cannot list namespaces (§7.16); [] = detected.
	AllowedNamespaces []string `json:"allowedNamespaces"`
	// Impersonation are the cluster's impersonation settings (§7.20);
	// admins only.
	Impersonation *store.Impersonation `json:"impersonation,omitempty"`
}

func describeCluster(uc *store.UserCluster, activeID *int64) clusterView {
	c := &uc.Cluster
	view := clusterView{
		ID: c.ID, Name: c.Name, Source: c.Source, Address: c.Address, Context: c.Context,
		Active:   activeID != nil && *activeID == c.ID,
		ReadOnly: c.ReadOnly, Environment: c.Environment, Role: uc.Role,
		AllowedNamespaces: c.Namespaces(),
	}
	if view.AllowedNamespaces == nil {
		view.AllowedNamespaces = []string{}
	}
	switch c.Source {
	case store.SourceInCluster:
		view.KubeconfigPath = "(in-cluster service account)"
		view.Server = "kubernetes.default.svc"
	case store.SourceAddress:
		view.Server = c.Address
	default:
		view.KubeconfigPath = "(stored kubeconfig)"
		kc, err := clientcmd.Load([]byte(c.Kubeconfig))
		if err != nil {
			view.Error = "unparseable kubeconfig"
			break
		}
		view.Context = c.Context
		if view.Context == "" {
			view.Context = kc.CurrentContext
		}
		if ctx, ok := kc.Contexts[view.Context]; ok {
			if cluster, ok := kc.Clusters[ctx.Cluster]; ok {
				view.Server = cluster.Server
			}
		}
	}
	return view
}

func (s *Server) handleListClusters(w http.ResponseWriter, _ *http.Request, c *call) {
	clusters, err := s.store.ListClusters(c.user)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]clusterView, 0, len(clusters))
	for i := range clusters {
		view := describeCluster(&clusters[i], c.user.ActiveClusterID)
		cluster := &clusters[i].Cluster
		view.Platform = s.platformOf(cluster, view.Server)
		if c.user.IsAdmin() {
			view.CloudAuth = cloudAuthOf(cluster)
			view.CloudCredentials = cloudauth.ProviderOf(cluster.Credentials)
			view.Origin = cluster.Origin
			settings := cluster.Impersonation
			if settings == (store.Impersonation{}) {
				settings.UserPrefix = store.DefaultImpersonationUserPrefix // what enabling it starts with
			}
			view.Impersonation = &settings
		}
		out = append(out, view)
	}
	plugin.WriteJSON(w, out)
}

// handleAddCluster stores a kubeconfig (pasted content or, when
// features.pathKubeconfig, a server-side path) or an address bookmark.
// JSON bodies and the v0.4 query parameters are both accepted.
func (s *Server) handleAddCluster(w http.ResponseWriter, r *http.Request, c *call) {
	var body struct {
		Name    string `json:"name"`
		Content string `json:"content"`
		Path    string `json:"path"`
		Address string `json:"address"`
		Context string `json:"context"`
		// Per-cluster cloud credentials (§7.12), write-only.
		Credentials json.RawMessage `json:"credentials"`
		// The namespaces the UI offers when the credential cannot list
		// them (§7.16).
		AllowedNamespaces []string `json:"allowedNamespaces"`
		// Impersonation settings (§7.20); off when absent.
		Impersonation json.RawMessage `json:"impersonation"`
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		if err := decodeJSON(w, r, &body); err != nil {
			writeErr(w, err)
			return
		}
	} else {
		// The v0.4 query form, deprecated (docs/api.md).
		markDeprecated(w)
		q := r.URL.Query()
		body.Name, body.Path, body.Address, body.Context = q.Get("name"), q.Get("path"), q.Get("address"), q.Get("context")
	}
	body.Name = strings.TrimSpace(body.Name)
	c.setAudit("cluster/"+body.Name, "")
	if err := validateClusterName(body.Name); err != nil {
		writeErr(w, err)
		return
	}

	allowed, err := normalizeNamespaces(body.AllowedNamespaces)
	if err != nil {
		writeErr(w, err)
		return
	}
	cluster := store.Cluster{Name: body.Name, Context: body.Context, AllowedNamespaces: store.JoinNamespaces(allowed)}
	settings, err := decodeImpersonation(body.Impersonation)
	if err != nil {
		writeErr(w, err)
		return
	}
	if settings != nil {
		if cluster.Impersonation, err = settings.apply(store.Impersonation{}); err != nil {
			writeErr(w, err)
			return
		}
	}
	switch {
	case body.Content != "":
		cluster.Source, cluster.Origin, cluster.Kubeconfig = store.SourceKubeconfig, store.OriginPasted, body.Content
	case body.Path != "":
		if !s.cfg.AllowPathKubeconfig {
			writeErr(w, fail(http.StatusForbidden, plugin.CodeForbidden, reasonPathDisabled, nil))
			return
		}
		if dir := s.requestWrittenDir(body.Path); dir != "" {
			writeErr(w, fail(http.StatusForbidden, plugin.CodeForbidden, reasonPathWritten,
				reason.Params{"path": body.Path, "dir": dir}))
			return
		}
		content, err := kube.ReadKubeconfig(body.Path)
		if err != nil {
			writeErr(w, badRequest(reasonReadKubeconfig, reason.Params{"path": body.Path, "detail": err.Error()}))
			return
		}
		cluster.Source, cluster.Origin, cluster.Kubeconfig = store.SourceKubeconfig, store.OriginPath, string(content)
	case body.Address != "":
		cluster.Source, cluster.Origin, cluster.Address = store.SourceAddress, store.OriginAddress, body.Address
	default:
		writeErr(w, badRequest(reasonSourceRequired, nil))
		return
	}
	audit := map[string]string{"source": cluster.Source, "origin": cluster.Origin}
	if cluster.Impersonation.Enabled {
		audit["impersonation"] = "on"
	}
	c.setAudit("", auditJSON(audit))

	if cluster.Source == store.SourceKubeconfig {
		if err := s.checkKubeconfig(cluster.Kubeconfig, cluster.Context, !cluster.ServerOwned()); err != nil {
			writeErr(w, err)
			return
		}
	}
	credentials, _, err := decodeCredentials(body.Credentials, &cluster)
	if err != nil {
		writeErr(w, err)
		return
	}
	if credentials != "" {
		cluster.Credentials = credentials
		audit["credentials"] = cloudauth.ProviderOf(credentials) // the provider only, never the values
		c.setAudit("", auditJSON(audit))
	}
	if err := s.ambientIdentityError(&cluster); err != nil {
		writeErr(w, err)
		return
	}
	id, err := s.store.AddCluster(cluster)
	if err != nil {
		writeErr(w, err)
		return
	}
	plugin.WriteJSON(w, map[string]any{"ok": true, "id": id})
}

// requestWrittenDir is the directory of path's that KubeBench fills with
// content that requests supply (Helm repository indexes and chart uploads,
// other plugins' data, external plugins), or "" when path is outside all
// of them. A kubeconfig added by path is trusted as one of the server's
// own files (it may run exec plugins), which such a file is not.
func (s *Server) requestWrittenDir(path string) string {
	dirs := []string{s.cfg.PluginsDir}
	for _, p := range s.plugins {
		dirs = append(dirs, filepath.Join(s.cfg.DataDir, p.Manifest().ID))
	}
	target := resolvedPath(path)
	for _, dir := range dirs {
		if rel, err := filepath.Rel(resolvedPath(dir), target); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return dir
		}
	}
	return ""
}

// resolvedPath is path made absolute with its symbolic links resolved, as
// far as they exist.
func resolvedPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

// checkKubeconfig validates kubeconfig content for the given context ("" =
// current). Pasted content is whatever the admin's browser sent: unless
// KUBEBENCH_ALLOW_KUBECONFIG_EXEC is set, its credentials must be
// self-contained, so that it cannot make KubeBench run commands or read
// local files (such as its own service-account token or database) as the
// server's account. A kubeconfig added by path is one of the server's own
// files, which the path setting already trusts.
func (s *Server) checkKubeconfig(content, contextName string, pasted bool) error {
	kc, err := clientcmd.Load([]byte(content))
	if err != nil {
		return badRequest(reasonBadKubeconfig, reason.Params{"detail": err.Error()})
	}
	if contextName == "" {
		contextName = kc.CurrentContext
	}
	ctx, ok := kc.Contexts[contextName]
	if !ok {
		return badRequest(reasonUnknownContext, reason.Params{"context": contextName})
	}
	// An auth provider KubeBench cannot use fails whatever the source;
	// say so now rather than when the cluster is first used.
	if err := kube.CheckAuthProvider(kc.AuthInfos[ctx.AuthInfo]); err != nil {
		return refuse(http.StatusBadRequest, plugin.CodeBadRequest, err)
	}
	if !pasted || s.cfg.AllowKubeconfigExec {
		return nil
	}
	// The clouds' exec plugins are not run but replaced in process
	// (§7.12), so they need no exception here; the identity they sign in
	// with is checked by ambientIdentityError.
	if refs := serverSideReferences(kc.Clusters[ctx.Cluster], kc.AuthInfos[ctx.AuthInfo]); len(refs) > 0 {
		return fail(http.StatusForbidden, plugin.CodeForbidden, reasonServerSideRefs,
			reason.Params{"references": strings.Join(refs, ", ")})
	}
	return nil
}

// serverSideReferences lists what the cluster/user entries would read or
// run on the server.
func serverSideReferences(cluster *clientcmdapi.Cluster, user *clientcmdapi.AuthInfo) []string {
	var refs []string
	if cluster != nil && cluster.CertificateAuthority != "" {
		refs = append(refs, "a certificate-authority file")
	}
	if user != nil {
		if user.ClientCertificate != "" || user.ClientKey != "" {
			refs = append(refs, "client certificate files")
		}
		if user.TokenFile != "" {
			refs = append(refs, "a token file")
		}
		if user.Exec != nil && cloudauth.ProviderFor(user) == "" {
			refs = append(refs, "an exec credential plugin")
		}
		// The oidc auth provider runs nothing: it refreshes the ID token
		// at the issuer the kubeconfig names, as the API server it names
		// is contacted too. Only its CA file would be read on the server.
		switch {
		case kube.IsOIDCAuthProvider(user):
			if user.AuthProvider.Config[kube.OIDCCAFileKey] != "" {
				refs = append(refs, "an idp-certificate-authority file")
			}
		case user.AuthProvider != nil:
			refs = append(refs, "an auth provider")
		}
	}
	sort.Strings(refs)
	return refs
}

// normalizeNamespaces validates a cluster's allowed namespaces (§7.16):
// namespace names, blanks dropped, duplicates removed, at most
// kube.MaxProbeNamespaces. The result is never nil.
func normalizeNamespaces(names []string) ([]string, error) {
	out := []string{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || slices.Contains(out, name) {
			continue
		}
		if len(validation.IsDNS1123Label(name)) > 0 {
			return nil, badRequest(reason.NotNamespace, reason.Params{"value": name})
		}
		out = append(out, name)
	}
	if len(out) > kube.MaxProbeNamespaces {
		return nil, badRequest(reasonNamespaceCount, reason.Params{"max": kube.MaxProbeNamespaces})
	}
	return out, nil
}

func validateClusterName(name string) error {
	if name == "" || len(name) > 63 {
		return badRequest(reasonClusterName, nil)
	}
	return nil
}

// handleDeleteCluster removes a cluster by its ID (§4.3). The ID names the
// row the caller saw: a name could by now belong to another cluster.
func (s *Server) handleDeleteCluster(w http.ResponseWriter, r *http.Request, c *call) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, badRequest(reasonClusterID, reason.Params{"id": r.PathValue("id")}))
		return
	}
	cluster, err := s.store.GetCluster(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, fail(http.StatusNotFound, plugin.CodeNotFound, reasonClusterIDMissing, reason.Params{"id": id}))
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	c.setAudit("cluster/"+cluster.Name, "")
	s.removeCluster(w, c, cluster)
}

// handleDeleteClusterByName is the deprecated v0.4 form DELETE
// /api/clusters?name= (removed in v0.14).
func (s *Server) handleDeleteClusterByName(w http.ResponseWriter, r *http.Request, c *call) {
	markDeprecated(w)
	name := r.URL.Query().Get("name")
	cluster, err := s.store.ClusterByName(name)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, fail(http.StatusNotFound, plugin.CodeNotFound, reasonClusterNotFound, reason.Params{"name": name}))
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	s.removeCluster(w, c, cluster)
}

// removeCluster deletes the cluster; the group mappings that name it go with it.
func (s *Server) removeCluster(w http.ResponseWriter, c *call, cluster *store.Cluster) {
	deleted, err := s.store.DeleteClusterAndMappings(cluster.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	c.setAudit("", auditJSON(map[string]any{"groupMappingsDeleted": deleted}))
	s.manager.Remove(cluster.ID)
	writeOK(w)
}

// handleUpdateCluster renames a cluster or changes its safety flags or
// credentials (§4.3). The cluster's runtime is closed, so its background
// work (sampler, live updates) stops using the old record at once; the
// next request builds one for the new record.
func (s *Server) handleUpdateCluster(w http.ResponseWriter, r *http.Request, c *call) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, badRequest(reasonClusterID, reason.Params{"id": r.PathValue("id")}))
		return
	}
	cluster, err := s.store.GetCluster(id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, fail(http.StatusNotFound, plugin.CodeNotFound, reasonClusterIDMissing, reason.Params{"id": id}))
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	var body struct {
		Name        *string `json:"name"`
		ReadOnly    *bool   `json:"readOnly"`
		Environment *string `json:"environment"`
		// Per-cluster cloud credentials (§7.12): an object replaces them,
		// null removes them, absent leaves them.
		Credentials json.RawMessage `json:"credentials"`
		// Replaces the allowed namespaces (§7.16); [] clears them.
		AllowedNamespaces *[]string `json:"allowedNamespaces"`
		// Changes the impersonation settings (§7.20); absent fields keep
		// their value.
		Impersonation json.RawMessage `json:"impersonation"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	update := store.ClusterUpdate{ReadOnly: body.ReadOnly, Environment: body.Environment}
	changes := map[string]any{}
	if body.Name != nil {
		name := strings.TrimSpace(*body.Name)
		update.Name, changes["name"] = &name, name
	}
	if body.ReadOnly != nil {
		changes["readOnly"] = *body.ReadOnly
	}
	if body.Environment != nil {
		changes["environment"] = *body.Environment
	}
	var namespacesErr error
	if body.AllowedNamespaces != nil {
		allowed, err := normalizeNamespaces(*body.AllowedNamespaces)
		update.AllowedNamespaces, changes["allowedNamespaces"], namespacesErr = &allowed, allowed, err
	}
	var impersonationErr error
	if settings, err := decodeImpersonation(body.Impersonation); err != nil {
		impersonationErr = err
		changes["impersonation"] = "invalid"
	} else if settings != nil {
		next, err := settings.apply(cluster.Impersonation)
		update.ExpectedImpersonation = &cluster.Impersonation
		update.Impersonation, impersonationErr = &next, err
		changes["impersonation"] = next // settings only, no secrets
	}
	credentials, removeCredentials, credErr := decodeCredentials(body.Credentials, cluster)
	switch {
	case credentials != "":
		update.Credentials, changes["credentials"] = &credentials, cloudauth.ProviderOf(credentials)
	case removeCredentials:
		update.Credentials, changes["credentials"] = &credentials, nil
	case credErr != nil: // audited as an attempt to change the credentials
		changes["credentials"] = "invalid"
	}
	c.setAudit("cluster/"+cluster.Name, auditJSON(changes))
	if credErr != nil {
		writeErr(w, credErr)
		return
	}
	if len(changes) == 0 {
		writeErr(w, badRequest(reasonClusterNothing, nil))
		return
	}
	if namespacesErr != nil {
		writeErr(w, namespacesErr)
		return
	}
	if impersonationErr != nil {
		writeErr(w, impersonationErr)
		return
	}
	if update.Name != nil {
		if err := validateClusterName(*update.Name); err != nil {
			writeErr(w, err)
			return
		}
	}
	if update.Environment != nil && !store.ValidEnvironment(*update.Environment) {
		writeErr(w, badRequest(reasonEnvironment, reason.Params{"environment": *update.Environment}))
		return
	}
	if update.Credentials != nil {
		// Removing the credentials, or replacing them with an AWS profile,
		// would sign in with the server's own identity: refused for a
		// pasted kubeconfig (or one of unknown origin), allowed for one of
		// the server's own files (ambientIdentityError).
		changed := *cluster
		changed.Credentials = *update.Credentials
		if err := s.ambientIdentityError(&changed); err != nil {
			writeErr(w, err)
			return
		}
	}
	// A rename moves the cluster's group mappings along (or is refused
	// when they would clash with mappings of the new name).
	moved, err := s.store.UpdateClusterAndMappings(id, update)
	if err != nil {
		if errors.Is(err, store.ErrImpersonationChanged) {
			err = fail(http.StatusConflict, plugin.CodeConflict, reasonImpersonationChanged, reason.Params{"cluster": cluster.Name})
		}
		writeErr(w, err)
		return
	}
	if update.Name != nil && *update.Name != cluster.Name {
		changes["groupMappingsMoved"] = moved
		c.setAudit("", auditJSON(changes))
	}
	s.manager.Drop(id)
	writeOK(w)
}

func (s *Server) handleActivateCluster(w http.ResponseWriter, r *http.Request, c *call) {
	query := r.URL.Query()
	name := query.Get("name")
	var cluster *store.Cluster
	var err error
	if query.Has("id") {
		id, parseErr := strconv.ParseInt(query.Get("id"), 10, 64)
		if parseErr != nil || id <= 0 || len(query["id"]) != 1 || query.Has("name") {
			writeErr(w, badRequest(reasonClusterID, reason.Params{"id": query.Get("id")}))
			return
		}
		cluster, err = s.store.GetCluster(id)
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, fail(http.StatusNotFound, plugin.CodeNotFound, reasonClusterIDMissing, reason.Params{"id": id}))
			return
		}
	} else {
		// The v0.4 form by name is deprecated (removed in v0.14).
		markDeprecated(w)
		cluster, err = s.store.ClusterByName(name)
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, fail(http.StatusNotFound, plugin.CodeNotFound, reasonClusterNotFound, reason.Params{"name": name}))
			return
		}
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	// check refuses clusters the caller cannot activate; a retry (see
	// runtimeFor) reads the record and checks it again.
	check := func(cluster *store.Cluster) error {
		if cluster.Source == store.SourceAddress {
			return badRequest(reasonAddressOnly, nil)
		}
		role, err := s.store.ClusterRole(c.user, cluster.ID)
		if err != nil {
			return err
		}
		if role == "" {
			return fail(http.StatusForbidden, plugin.CodeForbidden, reasonNoAccess, reason.Params{"name": cluster.Name})
		}
		return nil
	}
	if err := check(cluster); err != nil {
		writeErr(w, err)
		return
	}
	cluster, _, err = s.runtimeFor(cluster, func() (*store.Cluster, error) {
		fresh, err := s.store.GetCluster(cluster.ID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, fail(http.StatusNotFound, plugin.CodeNotFound, reasonClusterIDMissing, reason.Params{"id": cluster.ID})
		}
		if err != nil {
			return nil, err
		}
		return fresh, check(fresh)
	})
	name = cluster.Name
	if refusal, ok := rereadFailed(err); ok {
		err = refusal
	} else if err == nil {
		err = s.store.SetActiveCluster(c.user.ID, cluster.ID)
	} else if !errors.Is(err, kube.ErrClusterRemoved) && !isAPIError(err) {
		err = badRequest(reasonConnectFailed, reason.Params{"name": name, "detail": err.Error()})
	}
	if errors.Is(err, kube.ErrClusterRemoved) || errors.Is(err, store.ErrNotFound) {
		err = fail(http.StatusNotFound, plugin.CodeNotFound, reasonClusterIDMissing, reason.Params{"id": cluster.ID})
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w)
}
