package api

import (
	"context"
	"sync"
	"time"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
)

// Detect results are cached per cluster and plugin (§4.6), and per
// impersonated identity (§7.20): a Detect on a user's view may depend on
// that user's access (Helm's on their capabilities).
const (
	detectTTL     = time.Minute
	detectTimeout = 10 * time.Second
)

type detectKey struct {
	clusterID int64
	pluginID  string
	identity  string // kube.Runtime.IdentityKey
}

// maxDetectEntries bounds the cache; beyond it expired entries go, then
// the one that expires first.
const maxDetectEntries = 4096

type detectEntry struct {
	status  plugin.Status
	expires time.Time
}

type detectCache struct {
	mu      sync.Mutex
	now     func() time.Time
	timeout time.Duration // detectTimeout; shorter in tests
	entries map[detectKey]detectEntry
}

func newDetectCache(now func() time.Time) *detectCache {
	return &detectCache{now: now, timeout: detectTimeout, entries: map[detectKey]detectEntry{}}
}

// status returns p's Detect result for rt's cluster, cached for a minute.
// Detect runs detached from the request, so a client hanging up cannot
// cache a false "unavailable", and after the capability probe, so a Detect
// based on rt.Caps() sees its result. The wait for the probe and Detect
// each get the cache's timeout; a result obtained after either ran out is
// returned but not cached, since it may only reflect a slow cluster.
func (d *detectCache) status(p plugin.Plugin, rt *kube.Runtime) plugin.Status {
	key := detectKey{clusterID: rt.Cluster.ID, pluginID: p.Manifest().ID, identity: rt.IdentityKey()}
	d.mu.Lock()
	entry, ok := d.entries[key]
	d.mu.Unlock()
	if ok && d.now().Before(entry.expires) {
		return entry.status
	}
	probed := waitFor(d.timeout, rt.WaitProbed) == nil
	ctx, cancel := context.WithTimeout(context.Background(), d.timeout)
	defer cancel()
	st := p.Detect(ctx, rt)
	if probed && ctx.Err() == nil {
		d.mu.Lock()
		if _, ok := d.entries[key]; !ok && len(d.entries) >= maxDetectEntries {
			d.evictLocked()
		}
		d.entries[key] = detectEntry{status: st, expires: d.now().Add(detectTTL)}
		d.mu.Unlock()
	}
	return st
}

// evictLocked makes room for one entry: expired entries go and, when none
// did, the one that expires first.
func (d *detectCache) evictLocked() {
	now := d.now()
	var first detectKey
	var firstExpires time.Time
	for k, e := range d.entries {
		if !now.Before(e.expires) {
			delete(d.entries, k)
			continue
		}
		if firstExpires.IsZero() || e.expires.Before(firstExpires) {
			first, firstExpires = k, e.expires
		}
	}
	if len(d.entries) >= maxDetectEntries {
		delete(d.entries, first)
	}
}

// waitFor runs wait with a context that ends after timeout.
func waitFor(timeout time.Duration, wait func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return wait(ctx)
}
