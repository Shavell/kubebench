package kube

import (
	"sync"
	"time"
)

// Bounds of a view's access review cache.
const (
	// accessTTL and maxAccessEntries bound a view's access review cache.
	accessTTL        = time.Minute
	maxAccessEntries = 2048
)

// AccessCheck is one access question about the impersonated user: may
// they Verb Resource (Subresource) of Group in Namespace ("" = in all
// namespaces, or cluster-wide for cluster-scoped resources), the object
// Name ("" = any)?
type AccessCheck struct {
	Verb        string `json:"verb"`
	Group       string `json:"group"`
	Resource    string `json:"resource"`
	Subresource string `json:"subresource"`
	Namespace   string `json:"namespace"`
	Name        string `json:"name"`
}

// accessCache remembers a view's access reviews for accessTTL, at most
// maxAccessEntries.
type accessCache struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[AccessCheck]accessEntry
}

type accessEntry struct {
	allowed bool
	expires time.Time
}

func newAccessCache() *accessCache {
	return &accessCache{now: time.Now, entries: map[AccessCheck]accessEntry{}}
}

func (c *accessCache) lookup(q AccessCheck) (allowed, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[q]
	if !ok || c.now().After(e.expires) {
		return false, false
	}
	return e.allowed, true
}

func (c *accessCache) store(q AccessCheck, allowed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.entries) >= maxAccessEntries {
		for k, e := range c.entries {
			if now.After(e.expires) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= maxAccessEntries {
			clear(c.entries) // a burst of distinct questions; start over
		}
	}
	c.entries[q] = accessEntry{allowed: allowed, expires: now.Add(accessTTL)}
}
