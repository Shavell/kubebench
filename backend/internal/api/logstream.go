package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"k8s.io/apimachinery/pkg/labels"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

// Limits of GET /api/logs/stream (design §7.1).
const (
	defaultStreamTail = 500
	maxStreamTail     = 10000
	maxStreamPods     = 10
	// maxLogEvent bounds the data of one event: longer log lines are sent
	// in parts, so neither side buffers a runaway line without limit.
	maxLogEvent = 64 << 10
)

// logStreamRequest is a parsed GET /api/logs/stream.
type logStreamRequest struct {
	namespace string
	pod       string // either one pod …
	selector  string // … or the pods a label selector matches
	container string
	opts      kube.LogFollowOptions
}

func parseLogStreamRequest(q url.Values) (logStreamRequest, error) {
	req := logStreamRequest{
		namespace: q.Get("ns"),
		pod:       q.Get("pod"),
		selector:  q.Get("selector"),
		container: q.Get("container"),
	}
	if req.namespace == "" {
		return req, badRequest(reason.FieldRequired, reason.Params{"field": "ns"})
	}
	if (req.pod == "") == (req.selector == "") {
		return req, badRequest(reasonPodOrSelector, nil)
	}
	if req.selector != "" {
		if _, err := labels.Parse(req.selector); err != nil {
			return req, badRequest(reasonSelector, reason.Params{"detail": err.Error()})
		}
	}
	tail := int64(defaultStreamTail)
	if raw := q.Get("tail"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			return req, badRequest(reasonLogTail, nil)
		}
		tail = min(n, maxStreamTail)
	}
	if tail > 0 {
		req.opts.TailLines = &tail
	}
	var err error
	if req.opts.Previous, err = boolFlag(q, "previous", false); err != nil {
		return req, err
	}
	if req.opts.Timestamps, err = boolFlag(q, "timestamps", false); err != nil {
		return req, err
	}
	if raw := q.Get("sinceSeconds"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 1 {
			return req, badRequest(reason.FieldMin, reason.Params{"field": "sinceSeconds", "min": 1})
		}
		req.opts.SinceSeconds = n
	}
	return req, nil
}

// handleLogStream follows container logs as Server-Sent Events: one
// "data:" line per log line, "event: pods" first with the followed
// containers, "event: error" when a log fails and "event: end" when every
// log ended. Problems found before the stream starts (bad parameters, a
// missing pod or container, no matching pod) are ordinary JSON errors.
func (s *Server) handleLogStream(w http.ResponseWriter, r *http.Request, c *call) {
	req, err := parseLogStreamRequest(r.URL.Query())
	if err != nil {
		writeErr(w, err)
		return
	}
	release, err := s.streamLimits.acquire(c.user.ID, kindLogStream)
	if err != nil {
		writeErr(w, err)
		return
	}
	defer release()
	// The server's shutdown ends the stream too (see streamLogs).
	ctx, cancel := s.streamContext(r.Context())
	defer cancel()

	var feeds []logFeed
	matched := 1
	if req.pod != "" {
		src, err := c.rt.PodLogSource(ctx, req.namespace, req.pod, req.container)
		if err != nil {
			plugin.WriteK8sError(w, err)
			return
		}
		// Opened before the response starts, so that e.g. a missing
		// previous container is reported with its real status.
		body, err := c.rt.FollowLog(ctx, req.namespace, src, req.opts)
		if err != nil {
			plugin.WriteK8sError(w, err)
			return
		}
		feeds = []logFeed{{source: src, open: func(context.Context) (io.ReadCloser, error) { return body, nil }}}
	}
	var follow *selectorFollow
	if req.selector != "" {
		resolve := func(ctx context.Context) ([]logFeed, int, error) {
			// Every match: streamLogs follows the first maxStreamPods it
			// has not followed before.
			sources, matched, err := c.rt.SelectorLogSources(ctx, req.namespace, req.selector, req.container, math.MaxInt)
			feeds := make([]logFeed, 0, len(sources))
			for _, src := range sources {
				feeds = append(feeds, logFeed{source: src, prefixed: true, open: func(ctx context.Context) (io.ReadCloser, error) {
					return c.rt.FollowLog(ctx, req.namespace, src, req.opts)
				}})
			}
			return feeds, matched, err
		}
		feeds, matched, err = resolve(ctx)
		if err != nil {
			plugin.WriteK8sError(w, err)
			return
		}
		if len(feeds) == 0 {
			writeErr(w, fail(http.StatusNotFound, plugin.CodeNotFound, reasonNoPodMatches,
				reason.Params{"namespace": req.namespace, "selector": req.selector}))
			return
		}
		// A previous container's log does not grow; only a live
		// selector stream follows pods that appear later.
		if !req.opts.Previous {
			follow = &selectorFollow{every: s.streams.logResolve, max: s.streams.logResolveMax, resolve: resolve}
		}
	}

	sse, err := startSSE(w, s.streams.logWriteWait)
	defer sse.end()
	if err != nil {
		return // the client is gone
	}
	// A logout or a revoked assignment ends the stream too.
	streamLogs(ctx, sse, feeds, matched, s.streams.logHeartbeat, func() error { return s.stillAllowed(ctx, c, accessRead) }, follow)
}

// selectorFollow keeps a selector stream's pods current: resolve lists
// the containers the selector matches now (and how many pods matched),
// first after every. While it finds the same containers the interval
// doubles, up to max (every when max is lower); a change, or the end of
// a followed log, brings it back to every.
type selectorFollow struct {
	every   time.Duration
	max     time.Duration
	resolve func(ctx context.Context) ([]logFeed, int, error)
}

// next is the interval after one of interval that found the same
// containers.
func (f *selectorFollow) next(interval time.Duration) time.Duration {
	return max(min(2*interval, f.max), f.every)
}

// feedSet identifies what a resolve found: the containers, whether they
// have run, and the number of matching pods.
func feedSet(feeds []logFeed, matched int) string {
	keys := make([]string, 0, len(feeds))
	for _, f := range feeds {
		keys = append(keys, f.key()+"/"+strconv.FormatBool(f.source.Started))
	}
	slices.Sort(keys)
	return strconv.Itoa(matched) + "\n" + strings.Join(keys, "\n")
}

// logFeed is one container log of a stream.
type logFeed struct {
	source kube.LogSource
	// prefixed starts every line with "[pod/container] " (selector streams).
	prefixed bool
	open     func(ctx context.Context) (io.ReadCloser, error)
}

// key identifies the container of one pod incarnation: a pod recreated
// under the same name (a StatefulSet's) is a new feed.
func (f logFeed) key() string {
	return string(f.source.UID) + "/" + f.source.String()
}

func (f logFeed) prefix() string {
	if !f.prefixed {
		return ""
	}
	return "[" + f.source.String() + "] "
}

// logEvent is what a feed hands to the writer: a line, or an error.
type logEvent struct {
	name string // "" for a log line, "error"
	data string
}

// podsEvent is the data of the first event: the containers the stream
// follows ("pod/container") and how many pods matched (at most
// maxStreamPods are followed).
type podsEvent struct {
	Pods  []string `json:"pods"`
	Total int      `json:"total"`
}

// streamLogs runs feeds concurrently and writes their lines to sse until
// all of them ended (then "event: end"), the client went away or stopped
// reading, ctx ended, or check (run every heartbeat, when set) failed or
// the server stopped (ctx from streamContext; both end with "event:
// error" and the reason). Idle streams get a heartbeat comment every
// heartbeat. It returns once every feed has stopped and closed its log.
//
// With follow (a live selector stream) the set of feeds is kept current
// instead: pods that start to match are followed (up to maxStreamPods at
// once), the logs of pods that no longer match (deleted, relabelled) are
// closed, and every change is announced with another "event: pods". Such
// a stream does not end when its logs did: new pods may still come.
func streamLogs(ctx context.Context, sse *sseWriter, feeds []logFeed, matched int, heartbeat time.Duration, check func() error, follow *selectorFollow) {
	ctx, cancel := context.WithCancel(ctx)
	events := make(chan logEvent, 256)
	ended := make(chan string) // keys of feeds whose log ended
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait() // the feeds stop once ctx is done
	}()

	type running struct {
		feed   logFeed
		cancel context.CancelFunc
	}
	active := map[string]running{} // followed now, by feedKey
	// Followed while it matched: a log that ended is not reopened. A
	// container counts once it ran (see resync); a pod that no longer
	// matches is forgotten.
	seen := map[string]bool{}
	var order []string // active keys in announcement order
	start := func(f logFeed) {
		key := f.key()
		fctx, fcancel := context.WithCancel(ctx)
		active[key], seen[key] = running{feed: f, cancel: fcancel}, true
		order = append(order, key)
		wg.Go(func() {
			f.run(fctx, events)
			select {
			case ended <- key:
			case <-ctx.Done():
			}
		})
	}
	drop := func(key string) {
		if r, ok := active[key]; ok {
			r.cancel()
			delete(active, key)
			order = slices.DeleteFunc(order, func(k string) bool { return k == key })
		}
	}
	announce := func() bool {
		ev := podsEvent{Pods: make([]string, 0, len(order)), Total: matched}
		for _, key := range order {
			ev.Pods = append(ev.Pods, active[key].feed.source.String())
		}
		data, _ := json.Marshal(ev)
		return sse.event("pods", string(data)) == nil && sse.flush() == nil
	}
	for _, f := range feeds {
		// A live selector stream leaves a container that has not run yet
		// to resync, which starts it once it runs: opened now, its log
		// would fail and never be retried.
		if follow != nil && !f.source.Started {
			continue
		}
		if len(active) < maxStreamPods {
			start(f)
		}
	}
	if !announce() {
		return
	}
	// The interval of follow.resolve, and what it found last.
	var interval time.Duration
	var lastSet string
	if follow != nil {
		interval, lastSet = follow.every, feedSet(feeds, matched)
	}
	// resync follows what follow.resolve found, sets the interval to the
	// next round and reports whether the stream may go on.
	resync := func() bool {
		found, total, err := follow.resolve(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return true
			}
			// A failed list (API server briefly away) changes nothing.
			data, _ := json.Marshal(reason.Message{Text: err.Error()})
			return sse.event("error", string(data)) == nil
		}
		if set := feedSet(found, total); set != lastSet {
			interval, lastSet = follow.every, set
		} else {
			interval = follow.next(interval)
		}
		now := map[string]logFeed{}
		for _, f := range found {
			now[f.key()] = f
		}
		changed := total != matched
		matched = total
		for _, key := range slices.Clone(order) {
			if _, ok := now[key]; !ok {
				drop(key)
				changed = true
			}
		}
		for key := range seen {
			if _, ok := now[key]; !ok {
				delete(seen, key)
			}
		}
		for _, f := range found {
			// A container still being created has no log yet: it is
			// picked up by a later round once it runs.
			if key := f.key(); !seen[key] && f.source.Started && len(active) < maxStreamPods {
				start(f)
				changed = true
			}
		}
		return !changed || announce()
	}
	var resolveC <-chan time.Time
	var resolveTimer *time.Timer
	if follow != nil {
		resolveTimer = time.NewTimer(interval)
		defer resolveTimer.Stop()
		resolveC = resolveTimer.C
	}

	// The feeds stop as well when the server stops, so its end is
	// reported whichever comes first.
	stopped := func() bool {
		if !shuttingDown(ctx) {
			return false
		}
		_ = sse.explain("error", errShuttingDown)
		return true
	}
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			stopped()
			return
		case <-ticker.C:
			if check != nil {
				if err := check(); err != nil {
					_ = sse.explain("error", accessEnded(err))
					return
				}
			}
			if sse.comment("ping") != nil || sse.flush() != nil {
				return
			}
		case <-resolveC:
			if !resync() {
				return
			}
			resolveTimer.Reset(interval)
		case key := <-ended:
			if _, ok := active[key]; ok {
				delete(active, key) // stays in seen: not reopened
				order = slices.DeleteFunc(order, func(k string) bool { return k == key })
				if follow != nil {
					// Its pod may be gone or restarting: look soon.
					interval = follow.every
					resolveTimer.Reset(interval)
				}
			}
			if len(active) > 0 || follow != nil {
				continue
			}
			// Write the lines the last feeds sent before they ended.
		drain:
			for {
				select {
				case ev := <-events:
					if sse.event(ev.name, ev.data) != nil {
						return
					}
				default:
					break drain
				}
			}
			if stopped() {
				return
			}
			_ = sse.event("end", "")
			_ = sse.flush()
			return
		case ev := <-events:
			if sse.event(ev.name, ev.data) != nil {
				return
			}
			// Flush once a burst is written rather than after every line.
			if len(events) == 0 && sse.flush() != nil {
				return
			}
		}
	}
}

// run opens the feed's log and sends its lines, then an error event if
// the log failed. It returns when the log ends or ctx is done.
func (f logFeed) run(ctx context.Context, events chan<- logEvent) {
	send := func(ev logEvent) bool {
		select {
		case events <- ev:
			return true
		case <-ctx.Done():
			return false
		}
	}
	prefix := f.prefix()
	body, err := f.open(ctx)
	if err != nil {
		send(feedError(prefix, err))
		return
	}
	defer body.Close()
	// Closing the body ends a read in progress, also for a log opened
	// before the stream started (under a longer-lived context).
	stop := context.AfterFunc(ctx, func() { _ = body.Close() })
	defer stop()
	err = readLines(body, maxLogEvent, func(line string) bool {
		return send(logEvent{data: prefix + line})
	})
	if err != nil && ctx.Err() == nil {
		send(feedError(prefix, err))
	}
}

// feedError is the "error" event of a log that failed: its message (from
// the cluster, untranslated) as a reason.Message, like the stream's own
// errors.
func feedError(prefix string, err error) logEvent {
	data, _ := json.Marshal(reason.Message{Text: prefix + err.Error()})
	return logEvent{name: "error", data: string(data)}
}

// readLines calls emit with every line of r, without its line break and
// with carriage returns removed (SSE reads them as line breaks). A line
// longer than max bytes is emitted in parts of at most max bytes, cut at
// UTF-8 character boundaries. It stops early when emit returns false.
func readLines(r io.Reader, max int, emit func(string) bool) error {
	br := bufio.NewReaderSize(r, max)
	var line []byte
	for {
		chunk, err := br.ReadSlice('\n')
		line = append(line, chunk...)
		// A line is complete at its line break, and also when the log ends
		// or fails after a last line without one.
		complete := len(line) > 0 && !errors.Is(err, bufio.ErrBufferFull)
		if complete && line[len(line)-1] == '\n' {
			line = line[:len(line)-1]
		}
		for len(line) > max {
			cut := runeCut(line, max)
			if !emit(stripCR(line[:cut])) {
				return nil
			}
			line = line[:copy(line, line[cut:])]
		}
		if complete {
			if !emit(stripCR(line)) {
				return nil
			}
			line = line[:0]
		}
		switch {
		case err == nil, errors.Is(err, bufio.ErrBufferFull):
		case errors.Is(err, io.EOF):
			return nil
		default:
			return err
		}
	}
}

// runeCut is the largest cut point ≤ n that does not split a UTF-8
// character of b (n itself when b is not valid UTF-8 there).
func runeCut(b []byte, n int) int {
	if n >= len(b) {
		return len(b)
	}
	for cut := n; cut > 0 && cut > n-utf8.UTFMax; cut-- {
		if utf8.RuneStart(b[cut]) {
			return cut
		}
	}
	return n
}

func stripCR(b []byte) string {
	out := make([]byte, 0, len(b))
	for _, c := range b {
		if c != '\r' {
			out = append(out, c)
		}
	}
	return string(out)
}
