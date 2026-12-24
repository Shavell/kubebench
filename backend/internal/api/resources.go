package api

import (
	"net/http"
	"net/url"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/fields"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

// Pod log limits for GET /api/logs (§4.4).
const (
	defaultLogTail = 300
	maxLogTail     = 5000
)

// The list routes of the built-in views take limit (lists.go); those of
// pods, deployments, services and nodes also name and labelSelector.
var (
	handleNodes = filteredListHandler(func(r *http.Request, c *call, f kube.ListFilter, limit int) ([]kube.NodeInfo, *kube.Truncated, error) {
		return c.rt.ListNodes(r.Context(), f, limit)
	})
	handleNamespaces = listHandler(func(r *http.Request, c *call, limit int) ([]kube.NamespaceInfo, *kube.Truncated, error) {
		return c.rt.ListNamespaces(r.Context(), limit)
	})
	handlePods = filteredListHandler(func(r *http.Request, c *call, f kube.ListFilter, limit int) ([]kube.PodInfo, *kube.Truncated, error) {
		q := r.URL.Query()
		return c.rt.ListPods(r.Context(), q.Get("ns"), q.Get("node"), f, limit)
	})
	handleDeployments = filteredListHandler(func(r *http.Request, c *call, f kube.ListFilter, limit int) ([]kube.DeploymentInfo, *kube.Truncated, error) {
		return c.rt.ListDeployments(r.Context(), r.URL.Query().Get("ns"), f, limit)
	})
	handleServices = filteredListHandler(func(r *http.Request, c *call, f kube.ListFilter, limit int) ([]kube.ServiceInfo, *kube.Truncated, error) {
		return c.rt.ListServices(r.Context(), r.URL.Query().Get("ns"), f, limit)
	})
)

// handleYAML renders one object (§7.2): by apiVersion and kind for any
// kind the cluster serves, or by kind alone for the kinds v0.4 knew;
// neat=true strips the fields the API server maintains.
func (s *Server) handleYAML(w http.ResponseWriter, r *http.Request, c *call) {
	q := r.URL.Query()
	neat, err := boolFlag(q, "neat", false)
	if err != nil {
		writeErr(w, err)
		return
	}
	ref := kube.ObjectRef{APIVersion: q.Get("apiVersion"), Kind: q.Get("kind"), Namespace: q.Get("ns"), Name: q.Get("name")}
	if ref.Kind == "" || ref.Name == "" {
		writeErr(w, required("kind", "name"))
		return
	}
	text, version, err := c.rt.ObjectYAMLVersion(r.Context(), ref, neat)
	if err != nil {
		writeClusterErr(w, err)
		return
	}
	out := map[string]string{"yaml": text}
	if version != "" {
		out["resourceVersion"] = version
	}
	plugin.WriteJSON(w, out)
}

// handleEvents lists the events about one object; kind keeps objects of
// different kinds with the same name apart, uid (looked up when not given)
// one incarnation of the object from earlier ones.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, c *call) {
	q := r.URL.Query()
	out, err := c.rt.ListEvents(r.Context(), q.Get("ns"), q.Get("kind"), q.Get("name"), q.Get("uid"))
	writeResult(w, out, err)
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request, c *call) {
	q := r.URL.Query()
	opts, err := logOptions(q)
	if err != nil {
		writeErr(w, err)
		return
	}
	out, err := c.rt.PodLogs(r.Context(), q.Get("ns"), q.Get("pod"), opts)
	writeResult(w, out, err)
}

// logOptions parses tail (default 300, at most 5000), previous and
// sinceSeconds.
func logOptions(q url.Values) (kube.LogOptions, error) {
	opts := kube.LogOptions{Container: q.Get("container"), TailLines: defaultLogTail}
	if raw := q.Get("tail"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 {
			return opts, badRequest(reason.FieldMin, reason.Params{"field": "tail", "min": 1})
		}
		opts.TailLines = min(n, maxLogTail)
	}
	previous, err := boolFlag(q, "previous", false)
	if err != nil {
		return opts, err
	}
	opts.Previous = previous
	if raw := q.Get("sinceSeconds"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 {
			return opts, badRequest(reason.FieldMin, reason.Params{"field": "sinceSeconds", "min": 1})
		}
		opts.SinceSeconds = n
	}
	return opts, nil
}

func (s *Server) handleDeletePod(w http.ResponseWriter, r *http.Request, c *call) {
	q := r.URL.Query()
	ns, name, err := objectParams(q)
	if err != nil {
		writeErr(w, err)
		return
	}
	// force=true deletes at once, with grace period 0 (§7.3).
	force, err := boolFlag(q, "force", false)
	if err != nil {
		writeErr(w, err)
		return
	}
	respondOK(w, c.rt.DeletePod(r.Context(), ns, name, force))
}

func (s *Server) handleScale(w http.ResponseWriter, r *http.Request, c *call) {
	q := r.URL.Query()
	ns, name, err := objectParams(q)
	if err != nil {
		writeErr(w, err)
		return
	}
	replicas, err := strconv.Atoi(q.Get("replicas"))
	if err != nil || replicas < 0 {
		writeErr(w, badRequest(reason.FieldMin, reason.Params{"field": "replicas", "min": 0}))
		return
	}
	respondOK(w, c.rt.ScaleDeployment(r.Context(), ns, name, replicas))
}

func (s *Server) handleRestart(w http.ResponseWriter, r *http.Request, c *call) {
	ns, name, err := objectParams(r.URL.Query())
	if err != nil {
		writeErr(w, err)
		return
	}
	respondOK(w, c.rt.RestartWorkload(r.Context(), "Deployment", ns, name))
}

func (s *Server) handleExec(w http.ResponseWriter, r *http.Request, c *call) {
	q := r.URL.Query()
	ns, pod := q.Get("ns"), q.Get("pod")
	if ns == "" || pod == "" || q.Get("cmd") == "" {
		writeErr(w, required("ns", "pod", "cmd"))
		return
	}
	out, err := c.rt.Exec(r.Context(), ns, pod, q.Get("container"), q.Get("cmd"))
	writeResult(w, out, err)
}

func (s *Server) handleResourceList(w http.ResponseWriter, r *http.Request, c *call) {
	q := r.URL.Query()
	if err := catalogKey(q.Get("key")); err != nil {
		writeErr(w, err)
		return
	}
	limit, err := listLimit(q)
	if err != nil {
		writeErr(w, err)
		return
	}
	eventType, err := eventTypeParam(q)
	if err != nil {
		writeErr(w, err)
		return
	}
	selector := ""
	if eventType != "" {
		if q.Get("key") != "events" {
			writeErr(w, badRequest(reason.FieldInvalid, reason.Params{"field": "type", "detail": "only the events list takes a type"}))
			return
		}
		selector = fields.OneTermEqualSelector("type", eventType).String()
	}
	out, cut, err := c.rt.ListGenericSelected(r.Context(), q.Get("key"), q.Get("ns"), selector, limit)
	writeList(w, out, cut, err)
}

// maxRecentEvents bounds the limit of GET /api/events/recent: the events
// kept while the list is read (the Events view loads up to this many).
const maxRecentEvents = 10_000

// handleRecentEvents answers the newest events (GET /api/events/recent):
// at most limit, with headerListRemaining when more match.
func (s *Server) handleRecentEvents(w http.ResponseWriter, r *http.Request, c *call) {
	q := r.URL.Query()
	limit, err := listLimit(q)
	switch {
	case err == nil && limit == 0:
		err = badRequest(reason.FieldRequired, reason.Params{"field": "limit"})
	case err == nil && limit > maxRecentEvents:
		err = badRequest(reason.FieldRange, reason.Params{"field": "limit", "min": 1, "max": maxRecentEvents})
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	eventType, err := eventTypeParam(q)
	if err != nil {
		writeErr(w, err)
		return
	}
	out, total, err := c.rt.RecentEvents(r.Context(), q.Get("ns"), eventType, limit)
	var cut *kube.Truncated
	if err == nil && total > len(out) {
		cut = &kube.Truncated{Remaining: int64(total - len(out))}
	}
	writeList(w, out, cut, err)
}

// eventTypeParam is the type parameter of the event lists: "" (every
// type), Normal or Warning.
func eventTypeParam(q url.Values) (string, error) {
	switch t := q.Get("type"); t {
	case "", corev1.EventTypeNormal, corev1.EventTypeWarning:
		return t, nil
	}
	return "", badRequest(reason.FieldOneOf, reason.Params{"field": "type", "values": "Normal, Warning"})
}

func (s *Server) handleResourceGet(w http.ResponseWriter, r *http.Request, c *call) {
	q := r.URL.Query()
	if err := catalogKey(q.Get("key")); err != nil {
		writeErr(w, err)
		return
	}
	out, err := c.rt.GetGeneric(r.Context(), q.Get("key"), q.Get("ns"), q.Get("name"))
	writeOpResult(w, out, err)
}

func catalogKey(key string) error {
	if _, ok := kube.Catalog[key]; !ok {
		return badRequest(reasonUnknownResource, reason.Params{"key": key})
	}
	return nil
}

// objectParams returns the required ns and name of a namespaced object.
func objectParams(q url.Values) (ns, name string, err error) {
	ns, name = q.Get("ns"), q.Get("name")
	if ns == "" || name == "" {
		return "", "", required("ns", "name")
	}
	return ns, name, nil
}

// writeResult answers with a value read from the cluster, or its error.
func writeResult(w http.ResponseWriter, v any, err error) {
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	plugin.WriteJSON(w, v)
}

// respondOK answers a cluster mutation that returns no data.
func respondOK(w http.ResponseWriter, err error) {
	if err != nil {
		plugin.WriteK8sError(w, err)
		return
	}
	writeOK(w)
}
