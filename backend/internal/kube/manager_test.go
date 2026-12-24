package kube

import (
	"sync"
	"testing"
	"time"

	"kubebench/internal/store"
)

// testClock is a clock tests move by hand.
type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// idleManager is a manager of clusters with a clock tests move; builds
// counts the runtimes it built.
func idleManager(t *testing.T, clusters ...*store.Cluster) (m *Manager, clock *testClock, builds *int) {
	t.Helper()
	clock = &testClock{now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	builds = new(int)
	var mu sync.Mutex
	m = NewManagerWith(clusterLookup(clusters...), func(c store.Cluster) (*Runtime, error) {
		mu.Lock()
		*builds++
		mu.Unlock()
		rt, _ := testRuntime(t)
		rt.Cluster = c
		return rt, nil
	})
	m.SetClockForTest(clock.Now)
	return m, clock, builds
}

func closed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// stopped reports whether all of rt's background work was told to stop:
// the sampler, Prometheus discovery and the CRD watch (rt.stop) and the
// capability probe's retries.
func stopped(rt *Runtime) bool {
	return closed(rt.Sampler.stop) && closed(rt.stop) && closed(rt.probeStop)
}

// A runtime nobody used for the idle time is unloaded and closed; the next
// request builds it again.
func TestManagerUnloadsIdleRuntimes(t *testing.T) {
	cluster := &store.Cluster{ID: 7, Name: "prod", Source: store.SourceKubeconfig}
	m, clock, builds := idleManager(t, cluster)
	rt, err := m.Runtime(cluster)
	if err != nil {
		t.Fatal(err)
	}
	if m.Live() != 1 {
		t.Fatalf("live runtimes = %d, want 1", m.Live())
	}
	clock.Advance(29 * time.Minute)
	if n := m.UnloadIdle(30 * time.Minute); n != 0 || m.Peek(cluster) != rt || stopped(rt) {
		t.Fatalf("unloaded %d runtimes before the idle time", n)
	}
	clock.Advance(2 * time.Minute)
	if n := m.UnloadIdle(30 * time.Minute); n != 1 || m.Peek(cluster) != nil || m.Live() != 0 {
		t.Fatalf("unloaded %d runtimes, live %d; want the idle one unloaded", n, m.Live())
	}
	if !stopped(rt) {
		t.Fatal("the unloaded runtime's background work keeps running")
	}
	again, err := m.Runtime(cluster)
	if err != nil || again == rt || *builds != 2 {
		t.Fatalf("Runtime after unloading = %p (was %p), %v, builds %d; want a new one", again, rt, err, *builds)
	}
}

// Showing what is known about a cluster (Peek: the inventory, cloud
// refreshes) does not keep its runtime loaded; requests do.
func TestManagerPeekDoesNotKeepRuntimesAlive(t *testing.T) {
	used := &store.Cluster{ID: 1, Name: "used", Source: store.SourceKubeconfig}
	peeked := &store.Cluster{ID: 2, Name: "peeked", Source: store.SourceKubeconfig}
	m, clock, _ := idleManager(t, used, peeked)
	for _, c := range []*store.Cluster{used, peeked} {
		if _, err := m.Runtime(c); err != nil {
			t.Fatal(err)
		}
	}
	for range 4 {
		clock.Advance(10 * time.Minute)
		m.Peek(peeked)
		if _, err := m.Runtime(used); err != nil {
			t.Fatal(err)
		}
		m.UnloadIdle(30 * time.Minute)
	}
	if m.Peek(used) == nil || m.Peek(peeked) != nil {
		t.Fatalf("after 40 minutes: used %p, peeked %p; want only the used one loaded", m.Peek(used), m.Peek(peeked))
	}
}

// A runtime with a lease (a live-update stream, a terminal, a proxied
// request) stays loaded however long it lasts, also when a user's view
// holds the lease; it counts as used when the lease ends.
func TestManagerKeepsLeasedRuntimes(t *testing.T) {
	cluster := &store.Cluster{ID: 7, Name: "prod", Source: store.SourceKubeconfig}
	m, clock, _ := idleManager(t, cluster)
	rt, err := m.Runtime(cluster)
	if err != nil {
		t.Fatal(err)
	}
	view := &Runtime{Cluster: rt.Cluster, shared: rt.shared}
	release := m.Acquire(view)
	clock.Advance(3 * time.Hour)
	if n := m.UnloadIdle(30 * time.Minute); n != 0 || stopped(rt) {
		t.Fatalf("unloaded %d runtimes with a lease", n)
	}
	release()
	release() // a second call changes nothing
	clock.Advance(29 * time.Minute)
	if n := m.UnloadIdle(30 * time.Minute); n != 0 {
		t.Fatalf("unloaded %d runtimes right after their lease ended", n)
	}
	clock.Advance(2 * time.Minute)
	if n := m.UnloadIdle(30 * time.Minute); n != 1 || !stopped(rt) {
		t.Fatalf("unloaded %d runtimes; want the one whose lease ended", n)
	}
}

// A lease of a runtime that was replaced or dropped does not keep its
// successor loaded.
func TestManagerLeaseOfAReplacedRuntime(t *testing.T) {
	cluster := &store.Cluster{ID: 7, Name: "prod", Source: store.SourceKubeconfig}
	m, clock, _ := idleManager(t, cluster)
	old, err := m.Runtime(cluster)
	if err != nil {
		t.Fatal(err)
	}
	release := m.Acquire(old)
	defer release()
	m.Drop(cluster.ID)
	if _, err := m.Runtime(cluster); err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Hour)
	if n := m.UnloadIdle(30 * time.Minute); n != 1 {
		t.Fatalf("unloaded %d runtimes; the old runtime's lease must not hold the new one", n)
	}
}

// Requests, drops, leases and the unloader run concurrently (go test
// -race).
func TestManagerUnloadRaces(t *testing.T) {
	clusters := []*store.Cluster{
		{ID: 1, Name: "a", Source: store.SourceKubeconfig},
		{ID: 2, Name: "b", Source: store.SourceKubeconfig},
	}
	m, clock, _ := idleManager(t, clusters...)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			c := clusters[i%2]
			for range 50 {
				switch i % 4 {
				case 0:
					if rt, err := m.Runtime(c); err == nil {
						m.Acquire(rt)()
					}
				case 1:
					m.Drop(c.ID)
				case 2:
					clock.Advance(time.Minute)
					m.UnloadIdle(30 * time.Minute)
				case 3:
					m.Peek(c)
					m.Live()
				}
			}
		})
	}
	wg.Wait()
	clock.Advance(time.Hour)
	m.UnloadIdle(30 * time.Minute)
	if m.Live() != 0 {
		t.Fatalf("%d runtimes left after an idle hour", m.Live())
	}
}
