package api

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"kubebench/internal/identity"
	"kubebench/internal/identity/ldapauth"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
	"kubebench/internal/store"
)

// Settings > Authentication (docs/design-v0.5.md §3.6): the configured
// providers (without their secrets), the group mappings and the "who would
// I be" preview. Admins only; mapping changes are audited.

// providerCheckTimeout bounds the status check of a provider.
const providerCheckTimeout = 5 * time.Second

// providerSetting is one configuration value of a provider. Secrets are
// never sent: SecretSet only says whether one is configured.
type providerSetting struct {
	Key       string `json:"key"`
	Value     string `json:"value"`
	SecretSet *bool  `json:"secretSet,omitempty"`
}

type providerStatus struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

type providerView struct {
	Source   string            `json:"source"`
	Name     string            `json:"name"`
	Settings []providerSetting `json:"settings"`
	Status   providerStatus    `json:"status"`
	// Warnings name insecure settings (plaintext, tlsVerifyDisabled).
	Warnings []string `json:"warnings"`
}

type authSettingsView struct {
	// PublicURL is the configured or, when unset, the derived URL.
	PublicURL           string         `json:"publicUrl"`
	PublicURLConfigured bool           `json:"publicUrlConfigured"`
	RequireGroup        bool           `json:"requireGroup"`
	Providers           []providerView `json:"providers"`
	// MappingsDrift says that KUBEBENCH_AUTH_GROUP_MAPPINGS changed after
	// it was seeded (the change is ignored); null otherwise.
	MappingsDrift *mappingsDriftView `json:"mappingsDrift"`
}

type mappingsDriftView struct {
	SeededAt string `json:"seededAt"`
	// Changed is false for databases seeded before the configured set was
	// recorded: then only the configured mappings not stored are known.
	Changed    bool          `json:"changed"`
	Configured int           `json:"configured"`
	Stored     int           `json:"stored"`
	Missing    []mappingBody `json:"missing"`
}

// mappingsDrift compares KUBEBENCH_AUTH_GROUP_MAPPINGS with what was
// seeded from it.
func (s *Server) mappingsDrift() (*mappingsDriftView, error) {
	configured := make([]store.GroupMapping, 0, len(s.cfg.Auth.Mappings))
	for _, m := range s.cfg.Auth.Mappings {
		configured = append(configured, store.GroupMapping{Group: m.Group, Source: m.Source, Role: m.Role, Cluster: m.Cluster})
	}
	d, err := s.store.GroupMappingsDrift(configured)
	if err != nil || d == nil {
		return nil, err
	}
	v := &mappingsDriftView{
		SeededAt: d.SeededAt.UTC().Format(time.RFC3339), Changed: d.Changed,
		Configured: d.Configured, Stored: d.Stored, Missing: []mappingBody{},
	}
	for _, m := range d.Missing {
		v.Missing = append(v.Missing, mappingBody{Group: m.Group, Source: m.Source, Role: m.Role, Cluster: m.Cluster})
	}
	return v, nil
}

func (s *Server) handleAuthSettings(w http.ResponseWriter, r *http.Request, _ *call) {
	view := authSettingsView{
		PublicURL:           s.publicURL(r),
		PublicURLConfigured: s.cfg.PublicURL != "",
		RequireGroup:        s.ident.service.RequireGroup(),
		Providers:           []providerView{},
	}
	drift, err := s.mappingsDrift()
	if err != nil {
		writeErr(w, err)
		return
	}
	view.MappingsDrift = drift
	if p := s.ident.oidc; p != nil {
		view.Providers = append(view.Providers, s.oidcView(r))
	}
	if p, ok := s.ident.passwords[store.UserSourceLDAP].(*ldapauth.Provider); ok {
		view.Providers = append(view.Providers, ldapView(r.Context(), p))
	}
	plugin.WriteJSON(w, view)
}

func (s *Server) oidcView(r *http.Request) providerView {
	p := s.ident.oidc
	cfg := p.Config()
	secretSet := cfg.ClientSecret != ""
	v := providerView{
		Source: p.Source(),
		Name:   p.Name(),
		Settings: []providerSetting{
			{Key: "issuer", Value: cfg.Issuer},
			{Key: "clientId", Value: cfg.ClientID},
			{Key: "clientSecret", SecretSet: &secretSet},
			{Key: "redirectUrl", Value: s.publicURL(r) + oidcCallbackPath},
			{Key: "scopes", Value: strings.Join(cfg.Scopes, " ")},
			{Key: "usernameClaim", Value: cfg.UsernameClaim},
			{Key: "groupsClaim", Value: cfg.GroupsClaim},
			{Key: "allowedDomains", Value: strings.Join(cfg.AllowedDomains, ", ")},
			{Key: "caFile", Value: cfg.CAFile},
		},
		Warnings: []string{},
	}
	ctx, cancel := context.WithTimeout(r.Context(), providerCheckTimeout)
	defer cancel()
	if err := p.Check(ctx); err != nil {
		v.Status.Error = err.Error()
	} else {
		v.Status.OK = true
	}
	return v
}

type mappingView struct {
	ID      int64  `json:"id"`
	Group   string `json:"group"`
	Source  string `json:"source"`
	Role    string `json:"role"`
	Cluster string `json:"cluster"`
	// ClusterExists is false for a mapping to a cluster the inventory does
	// not have (yet): it grants nothing until a cluster of that name exists.
	ClusterExists bool `json:"clusterExists"`
}

func (s *Server) handleListMappings(w http.ResponseWriter, _ *http.Request, _ *call) {
	mappings, err := s.store.ListGroupMappings()
	if err != nil {
		writeErr(w, err)
		return
	}
	known, err := s.clusterNames()
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]mappingView, 0, len(mappings))
	for _, m := range mappings {
		out = append(out, mappingView{ID: m.ID, Group: m.Group, Source: m.Source, Role: m.Role, Cluster: m.Cluster,
			ClusterExists: m.Cluster == "" || known[m.Cluster]})
	}
	plugin.WriteJSON(w, out)
}

// clusterNames is the set of the inventory's cluster names.
func (s *Server) clusterNames() (map[string]bool, error) { return s.store.ClusterNames() }

type mappingBody struct {
	Group   string `json:"group"`
	Source  string `json:"source"`
	Role    string `json:"role"`
	Cluster string `json:"cluster"`
}

// decodeMapping reads a mapping body and records it as the audit detail
// (groups, roles and cluster names are not secret).
func decodeMapping(w http.ResponseWriter, r *http.Request, c *call, id int64) (store.GroupMapping, error) {
	var body mappingBody
	if err := decodeJSON(w, r, &body); err != nil {
		return store.GroupMapping{}, err
	}
	m := store.GroupMapping{ID: id, Group: body.Group, Source: body.Source, Role: body.Role, Cluster: body.Cluster}.Normalize()
	c.setAudit("mapping/"+m.Group, auditJSON(map[string]string{"source": m.Source, "role": m.Role, "cluster": m.Cluster}))
	if err := m.Validate(); err != nil {
		return m, refuse(http.StatusBadRequest, plugin.CodeBadRequest, err)
	}
	return m, nil
}

func (s *Server) handleCreateMapping(w http.ResponseWriter, r *http.Request, c *call) {
	m, err := decodeMapping(w, r, c, 0)
	if err != nil {
		writeErr(w, err)
		return
	}
	id, err := s.store.CreateGroupMapping(m)
	if err != nil {
		writeErr(w, err)
		return
	}
	plugin.WriteJSON(w, map[string]int64{"id": id})
}

func (s *Server) handleUpdateMapping(w http.ResponseWriter, r *http.Request, c *call) {
	id, err := mappingID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	m, err := decodeMapping(w, r, c, id)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.store.UpdateGroupMapping(m); err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w)
}

func (s *Server) handleDeleteMapping(w http.ResponseWriter, r *http.Request, c *call) {
	id, err := mappingID(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	m, err := s.store.GetGroupMapping(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	c.setAudit("mapping/"+m.Group, auditJSON(map[string]string{"source": m.Source, "role": m.Role, "cluster": m.Cluster}))
	if err := s.store.DeleteGroupMapping(id); err != nil {
		writeErr(w, err)
		return
	}
	writeOK(w)
}

func mappingID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, badRequest(reasonMappingID, reason.Params{"id": r.PathValue("id")})
	}
	return id, nil
}

type previewGrant struct {
	Cluster string `json:"cluster"`
	Role    string `json:"role"`
	Exists  bool   `json:"exists"`
}

type previewView struct {
	Source     string         `json:"source"`
	Username   string         `json:"username"`
	Groups     []string       `json:"groups"`
	GroupsFrom string         `json:"groupsFrom"`
	Admin      bool           `json:"admin"`
	Clusters   []previewGrant `json:"clusters"`
	Matched    []int64        `json:"matched"`
	Allowed    bool           `json:"allowed"`
	Reason     string         `json:"reason"`
	// ExistingSource is the source of the account that has the username
	// ("" when there is none).
	ExistingSource string     `json:"existingSource"`
	LastSignIn     *time.Time `json:"lastSignIn"`
}

// handlePreviewSignIn shows what signing in would do for a user ("who
// would I be") without creating a user or a session.
func (s *Server) handlePreviewSignIn(w http.ResponseWriter, r *http.Request, c *call) {
	var body struct {
		Source   string    `json:"source"`
		Username string    `json:"username"`
		Groups   *[]string `json:"groups"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeErr(w, err)
		return
	}
	body.Username = strings.TrimSpace(body.Username)
	if !store.ValidExternalSource(body.Source) {
		c.setAudit("user/"+body.Username, auditJSON(map[string]string{"source": body.Source}))
		writeErr(w, badRequest(reasonPreviewSource, nil))
		return
	}
	if p, ok := s.ident.passwords[body.Source]; ok {
		body.Username = normalizeLogin(p, body.Username)
	}
	c.setAudit("user/"+body.Username, auditJSON(map[string]string{"source": body.Source}))
	var groups []string
	if body.Groups != nil {
		groups = []string{}
		for _, g := range *body.Groups {
			if g = strings.TrimSpace(g); g != "" {
				groups = append(groups, g)
			}
		}
	}
	var lookup identity.Lookuper
	if p, ok := s.ident.passwords[body.Source].(identity.Lookuper); ok {
		lookup = p
	}
	p, err := s.ident.service.Preview(r.Context(), body.Source, body.Username, groups, lookup)
	if err != nil {
		writeErr(w, err)
		return
	}
	known, err := s.clusterNames()
	if err != nil {
		writeErr(w, err)
		return
	}
	view := previewView{
		Source: p.Source, Username: p.Username, Groups: nonNilStrings(p.Groups), GroupsFrom: p.GroupsFrom,
		Admin: p.Grants.Admin, Clusters: []previewGrant{}, Matched: p.Grants.Matched,
		Allowed: p.Allowed, Reason: p.Reason, LastSignIn: p.LastSignIn,
	}
	if view.Matched == nil {
		view.Matched = []int64{}
	}
	for cluster, role := range p.Grants.Clusters {
		view.Clusters = append(view.Clusters, previewGrant{Cluster: cluster, Role: role, Exists: known[cluster]})
	}
	slices.SortFunc(view.Clusters, func(a, b previewGrant) int { return strings.Compare(a.Cluster, b.Cluster) })
	if p.Existing != nil {
		view.ExistingSource = p.Existing.Source
	}
	plugin.WriteJSON(w, view)
}

func nonNilStrings(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
