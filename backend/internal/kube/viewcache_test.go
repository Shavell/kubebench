package kube

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

var cacheStart = time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)

// testViews is a view cache on a clock the test moves, counting the
// builds of each key.
type testViews struct {
	cache  *viewCache
	clock  time.Time
	builds map[string]int
}

func newTestViews() *testViews {
	v := &testViews{cache: newViewCache(), clock: cacheStart, builds: map[string]int{}}
	v.cache.now = func() time.Time { return v.clock }
	return v
}

// get asks for key's view, built as a new Runtime named key.
func (v *testViews) get(t *testing.T, key string) *Runtime {
	t.Helper()
	view, err := v.cache.get(context.Background(), key, func() (*Runtime, error) {
		v.builds[key]++
		return &Runtime{identity: &Identity{User: key}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return view
}

// fill caches n views k0 … k<n-1>, one second apart.
func (v *testViews) fill(t *testing.T, n int) {
	t.Helper()
	for i := range n {
		v.clock = v.clock.Add(time.Second)
		v.get(t, fmt.Sprint("k", i))
	}
}

var errRefused = errors.New("refused")

func TestViewCacheGet(t *testing.T) {
	t.Run("a key not cached: built", func(t *testing.T) {
		v := newTestViews()
		view := v.get(t, "alice")
		if view.identity.User != "alice" || v.builds["alice"] != 1 {
			t.Fatalf("view %q after %d builds", view.identity.User, v.builds["alice"])
		}
	})

	t.Run("a cached key: the same view", func(t *testing.T) {
		v := newTestViews()
		first := v.get(t, "alice")
		if again := v.get(t, "alice"); again != first || v.builds["alice"] != 1 {
			t.Fatalf("got another view after %d builds", v.builds["alice"])
		}
	})

	for _, tc := range []struct {
		name   string
		after  time.Duration
		builds int
	}{
		{"a view just before its expiry: reused", viewTTL - time.Nanosecond, 1},
		{"a view at its expiry: reused", viewTTL, 1},
		{"a view past its expiry: built again", viewTTL + time.Nanosecond, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newTestViews()
			v.get(t, "alice")
			v.clock = v.clock.Add(tc.after)
			v.get(t, "alice")
			if v.builds["alice"] != tc.builds {
				t.Fatalf("%d builds, want %d", v.builds["alice"], tc.builds)
			}
		})
	}

	for _, tc := range []struct {
		name   string
		after  time.Duration
		builds int
	}{
		{"a refusal at its expiry: remembered", refusedViewTTL, 1},
		{"a refusal past its expiry: built again", refusedViewTTL + time.Nanosecond, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := newTestViews()
			builds := 0
			refuse := func() (*Runtime, error) { builds++; return nil, errRefused }
			for range 2 {
				view, err := v.cache.get(context.Background(), "bob", refuse)
				if view != nil || err != errRefused {
					t.Fatalf("get = %v, %v; want the refusal", view, err)
				}
				v.clock = v.clock.Add(tc.after)
			}
			if builds != tc.builds {
				t.Fatalf("%d builds, want %d", builds, tc.builds)
			}
		})
	}

	t.Run("callers at once: one build", func(t *testing.T) {
		c := newViewCache()
		release := make(chan struct{})
		var mu sync.Mutex
		builds := 0
		build := func() (*Runtime, error) {
			mu.Lock()
			builds++
			mu.Unlock()
			<-release
			return &Runtime{}, nil
		}
		views := make(chan *Runtime, 2)
		go func() { view, _ := c.get(context.Background(), "alice", build); views <- view }()
		waitBuilding(t, c, "alice")
		go func() { view, _ := c.get(context.Background(), "alice", build); views <- view }()
		time.Sleep(time.Millisecond) // let the second caller find the build under way
		close(release)
		first, second := <-views, <-views
		if first == nil || first != second || builds != 1 {
			t.Fatalf("views %p and %p after %d builds; want one view, one build", first, second, builds)
		}
	})

	t.Run("a caller whose context ends while another builds", func(t *testing.T) {
		c := newViewCache()
		release := make(chan struct{})
		defer close(release)
		go func() {
			_, _ = c.get(context.Background(), "alice", func() (*Runtime, error) { <-release; return &Runtime{}, nil })
		}()
		waitBuilding(t, c, "alice")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		view, err := c.get(ctx, "alice", func() (*Runtime, error) { t.Error("built twice"); return nil, nil })
		if view != nil || err != context.Canceled {
			t.Fatalf("get = %v, %v; want context.Canceled", view, err)
		}
	})
}

// waitBuilding waits until key's entry is in c, being built.
func waitBuilding(t *testing.T, c *viewCache, key string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		_, ok := c.entries[key]
		c.mu.Unlock()
		if ok {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("%s is not being built", key)
}

func TestViewCacheBound(t *testing.T) {
	t.Run("one view below the bound: nothing evicted", func(t *testing.T) {
		v := newTestViews()
		v.fill(t, maxViews)
		if n := v.cache.size(); n != maxViews {
			t.Fatalf("%d views, want %d", n, maxViews)
		}
	})

	t.Run("at the bound: the least recently used goes", func(t *testing.T) {
		v := newTestViews()
		v.fill(t, maxViews)
		v.clock = v.clock.Add(time.Second)
		v.get(t, "k0") // k1 is now the least recently used
		v.get(t, "new")
		v.get(t, "k0")
		v.get(t, "k1")
		if v.cache.size() != maxViews || v.builds["k0"] != 1 || v.builds["k1"] != 2 {
			t.Fatalf("%d views; k0 built %d times, k1 %d; want k1 evicted", v.cache.size(), v.builds["k0"], v.builds["k1"])
		}
	})

	t.Run("at the bound: an expired view goes before the least recently used", func(t *testing.T) {
		v := newTestViews()
		v.get(t, "old")
		v.fill(t, maxViews-1)
		v.get(t, "old") // used last, but built first: it expires first
		v.clock = cacheStart.Add(viewTTL + 500*time.Millisecond)
		v.get(t, "new")
		v.get(t, "k0") // the least recently used, still valid
		if v.cache.size() != maxViews || v.builds["k0"] != 1 {
			t.Fatalf("%d views, k0 built %d times; want the expired view evicted, k0 kept", v.cache.size(), v.builds["k0"])
		}
	})

	t.Run("at the bound: a view being built stays", func(t *testing.T) {
		v := newTestViews()
		release := make(chan struct{})
		done := make(chan *Runtime)
		go func() {
			view, _ := v.cache.get(context.Background(), "building", func() (*Runtime, error) { <-release; return &Runtime{}, nil })
			done <- view
		}()
		waitBuilding(t, v.cache, "building")
		v.fill(t, maxViews-1)
		v.get(t, "new") // evicts k0, never the view being built
		close(release)
		built := <-done
		view, err := v.cache.get(context.Background(), "building", func() (*Runtime, error) { t.Error("built again"); return nil, nil })
		if err != nil || view != built {
			t.Fatalf("get = %p, %v; want the view built before", view, err)
		}
	})
}
