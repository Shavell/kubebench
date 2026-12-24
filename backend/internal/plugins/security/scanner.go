package security

import (
	"context"
	"sync"
	"time"

	"kubebench/internal/kube"
	"kubebench/internal/reason"
)

// scanTimeout bounds one scan, however many requests wait for it.
const scanTimeout = 2 * time.Minute

// Bounds of the reports built with a user's access (impersonation): each
// is kept for userScanTTL, and at most maxUserScans of them, the oldest
// going first. The shared report of each cluster (the stored credential's)
// is kept until the next scan.
const (
	userScanTTL  = time.Hour
	maxUserScans = 64
)

// errBusy refuses a scan while one with other options runs on the cluster.
var errBusy = reason.New(reasonBusy, nil)

// scanner runs at most one scan per cluster at a time and keeps each
// cluster's last result. A request for the scan that is running waits for
// it and shares its result, so repeated clicks or several users cost one
// pass over the cluster. With impersonation (§7.20) a scan reads what its
// user may read, so scans and results are kept per user (within
// userScanTTL and maxUserScans): one user never sees a report built with
// another's access.
type scanner struct {
	now     func() time.Time
	mu      sync.Mutex
	results map[scanKey]keptResult
	running map[scanKey]*flight
}

// keptResult is a last result and when it was kept.
type keptResult struct {
	res *result
	at  time.Time
}

// scanKey is whose scan of which cluster: the runtime's IdentityKey, ""
// for the stored credential.
type scanKey struct {
	cluster  int64
	identity string
}

func keyOf(rt *kube.Runtime) scanKey {
	return scanKey{cluster: rt.Cluster.ID, identity: rt.IdentityKey()}
}

// flight is a running scan.
type flight struct {
	opts ScanOptions
	done chan struct{}
	res  *result
	err  error
}

func newScanner(now func() time.Time) *scanner {
	return &scanner{now: now, results: map[scanKey]keptResult{}, running: map[scanKey]*flight{}}
}

// last is the last scan result of rt's cluster with rt's access, or nil
// (also once a user's result expired).
func (s *scanner) last(rt *kube.Runtime) *result {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := keyOf(rt)
	kept, ok := s.results[id]
	if !ok {
		return nil
	}
	if s.expired(id, kept, s.now()) {
		delete(s.results, id)
		return nil
	}
	return kept.res
}

// expired reports whether a user's result outlived userScanTTL.
func (s *scanner) expired(id scanKey, kept keptResult, now time.Time) bool {
	return id.identity != "" && !now.Before(kept.at.Add(userScanTTL))
}

// keepLocked stores id's result, then drops expired user results and,
// beyond maxUserScans, the oldest ones.
func (s *scanner) keepLocked(id scanKey, res *result) {
	now := s.now()
	s.results[id] = keptResult{res: res, at: now}
	users := 0
	for k, kept := range s.results {
		switch {
		case k.identity == "":
		case s.expired(k, kept, now):
			delete(s.results, k)
		default:
			users++
		}
	}
	for ; users > maxUserScans; users-- {
		var oldest scanKey
		var oldestAt time.Time
		for k, kept := range s.results {
			if k.identity != "" && k != id && (oldestAt.IsZero() || kept.at.Before(oldestAt)) {
				oldest, oldestAt = k, kept.at
			}
		}
		delete(s.results, oldest)
	}
}

// run scans rt's cluster with opts, or joins the scan with the same options
// already running there.
func (s *scanner) run(ctx context.Context, rt *kube.Runtime, opts ScanOptions) (*result, error) {
	id := keyOf(rt)
	s.mu.Lock()
	if f := s.running[id]; f != nil {
		s.mu.Unlock()
		if f.opts != opts {
			return nil, errBusy
		}
		select {
		case <-f.done:
			return f.res, f.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f := &flight{opts: opts, done: make(chan struct{})}
	s.running[id] = f
	s.mu.Unlock()

	// Others may be waiting for this scan: it outlives the request that
	// started it, up to scanTimeout.
	scanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), scanTimeout)
	f.res, f.err = s.scan(scanCtx, rt, opts)
	cancel()

	s.mu.Lock()
	delete(s.running, id)
	if f.err == nil {
		s.keepLocked(id, f.res)
	}
	s.mu.Unlock()
	close(f.done)
	return f.res, f.err
}

func (s *scanner) scan(ctx context.Context, rt *kube.Runtime, opts ScanOptions) (*result, error) {
	inv, err := collect(ctx, rt.CS)
	if err != nil {
		return nil, err
	}
	// Nothing could be read: the cluster or the credential is the problem,
	// not one permission.
	if len(inv.errs) == len(allKinds) {
		return nil, inv.errs[kindNamespaces]
	}
	if err := collectOpenShift(ctx, rt.Dyn, inv); err != nil {
		return nil, err
	}
	res := newScan(inv, opts).run(catalog)
	res.generatedAt = s.now().UTC()
	res.cluster = rt.Cluster.Name
	return res, nil
}
