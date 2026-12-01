package kube

import (
	"context"
	"sync"
	"time"
)

// Bounds of the view cache.
const (
	// maxViews bounds the user views cached per cluster.
	maxViews = 256
	// viewTTL is how long a view is reused before it is built again,
	// which re-checks the impersonation permission and re-runs the
	// user's capability probe.
	viewTTL = 5 * time.Minute
	// refusedViewTTL is how long a refused impersonation is remembered.
	refusedViewTTL = 30 * time.Second
)

// viewCache keeps the users' views of one runtime, at most maxViews; a
// refused view is remembered for refusedViewTTL so that a misconfigured
// cluster does not cost an access review per request.
type viewCache struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[string]*viewEntry
}

type viewEntry struct {
	done    chan struct{} // closed once view or err is set
	view    *Runtime
	err     error
	expires time.Time
	used    time.Time
}

func newViewCache() *viewCache {
	return &viewCache{now: time.Now, entries: map[string]*viewEntry{}}
}

// get returns the view cached under key, building it with build when
// there is none (or it expired); concurrent callers share one build.
func (c *viewCache) get(ctx context.Context, key string, build func() (*Runtime, error)) (*Runtime, error) {
	c.mu.Lock()
	now := c.now()
	e, ok := c.entries[key]
	if ok {
		select {
		case <-e.done:
			if now.After(e.expires) {
				ok = false
			}
		default: // being built
		}
	}
	if !ok {
		e = &viewEntry{done: make(chan struct{})}
		c.evictLocked(now)
		c.entries[key] = e
		c.mu.Unlock()
		view, err := build()
		c.mu.Lock()
		e.view, e.err = view, err
		ttl := viewTTL
		if err != nil {
			ttl = refusedViewTTL
		}
		e.expires = c.now().Add(ttl)
		close(e.done)
	}
	e.used = now
	c.mu.Unlock()
	select {
	case <-e.done:
		return e.view, e.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// evictLocked makes room for one entry: expired entries go first, then
// the least recently used one.
func (c *viewCache) evictLocked(now time.Time) {
	if len(c.entries) < maxViews {
		return
	}
	var oldest string
	var oldestUse time.Time
	for k, e := range c.entries {
		select {
		case <-e.done:
		default:
			continue // being built
		}
		if now.After(e.expires) {
			delete(c.entries, k)
			continue
		}
		if oldest == "" || e.used.Before(oldestUse) {
			oldest, oldestUse = k, e.used
		}
	}
	if len(c.entries) >= maxViews && oldest != "" {
		delete(c.entries, oldest)
	}
}

// size is the number of cached views (tests).
func (c *viewCache) size() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
