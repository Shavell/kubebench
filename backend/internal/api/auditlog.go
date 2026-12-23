package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"kubebench/internal/plugin"
	"kubebench/internal/reason"
	"kubebench/internal/store"
)

// Page sizes of GET /api/audit.
const (
	defaultAuditPage = 100
	maxAuditPage     = 500
)

// auditQueryTimeout bounds a page of GET /api/audit: a filter without an
// index (the action substring) scans the log on the store's only
// connection, which every other request waits for meanwhile.
var auditQueryTimeout = 10 * time.Second

var reasonAuditTimeout = reason.Define("audit.query_timeout",
	"the audit log query took longer than {{seconds}} s: narrow it down with a user or cluster filter")

type auditView struct {
	ID      int64  `json:"id"`
	TS      string `json:"ts"`
	User    string `json:"user"`
	Cluster string `json:"cluster"`
	Action  string `json:"action"`
	Target  string `json:"target"`
	Status  int    `json:"status"`
	Detail  string `json:"detail"`
	// ImpersonatedUser and ImpersonatedGroups: whom the request was sent
	// to the cluster as (§7.20); "" when the stored credential was used.
	ImpersonatedUser   string `json:"impersonatedUser,omitempty"`
	ImpersonatedGroups string `json:"impersonatedGroups,omitempty"`
}

type auditPage struct {
	Items      []auditView `json:"items"`
	NextBefore *int64      `json:"nextBefore"`
}

// handleListAudit pages through the audit log, newest first (§3.4).
func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request, _ *call) {
	q := r.URL.Query()
	limit, err := intParam(q.Get("limit"), defaultAuditPage, 1)
	if err != nil {
		writeErr(w, err)
		return
	}
	before, err := intParam(q.Get("before"), 0, 1)
	if err != nil {
		writeErr(w, err)
		return
	}
	limit = min(limit, maxAuditPage)
	// One extra row tells whether another page exists.
	ctx, cancel := context.WithTimeout(r.Context(), auditQueryTimeout)
	defer cancel()
	rows, err := s.store.ListAudit(ctx, store.AuditQuery{
		Limit: limit + 1, Before: int64(before),
		User: q.Get("user"), Cluster: q.Get("cluster"), Action: q.Get("action"),
	})
	if errors.Is(err, context.DeadlineExceeded) {
		err = fail(http.StatusServiceUnavailable, plugin.CodeInternal, reasonAuditTimeout,
			reason.Params{"seconds": max(1, int(auditQueryTimeout.Seconds()))})
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	page := auditPage{Items: []auditView{}}
	if len(rows) > limit {
		rows = rows[:limit]
		next := rows[limit-1].ID
		page.NextBefore = &next
	}
	for _, e := range rows {
		page.Items = append(page.Items, auditView{
			ID: e.ID, TS: e.Time.UTC().Format(time.RFC3339Nano), User: e.Username, Cluster: e.Cluster,
			Action: e.Action, Target: e.Target, Status: e.Status, Detail: e.Detail,
			ImpersonatedUser: e.ImpersonatedUser, ImpersonatedGroups: e.ImpersonatedGroups,
		})
	}
	plugin.WriteJSON(w, page)
}

// intParam parses an optional integer query value of at least lowest.
func intParam(raw string, fallback, lowest int) (int, error) {
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < lowest {
		return 0, badRequest(reasonInvalidNumber, reason.Params{"value": raw, "min": lowest})
	}
	return n, nil
}
