package kube

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"kubebench/internal/store"
)

// ErrClusterRemoved is Manager.Runtime's error for a cluster that was
// removed (Manager.Remove) while a request still held its record.
var ErrClusterRemoved = errors.New("the cluster was removed")

// ErrClusterChanged is Manager.Runtime's error for a record that is no
// longer the stored one (an admin saved the cluster after the caller read
// it): the caller reads the record again, repeats its checks and retries.
var ErrClusterChanged = errors.New("the cluster changed, retry the request")

// Manager caches one Runtime per cluster id, building them lazily.
//
// Closing a runtime waits for its background work (the watch hub's
// goroutines, which may sit in a call to an unreachable API server), so a
// runtime leaves the cache at once but is closed in the background: one
// cluster's slow shutdown must hold up neither the request that replaced
// or removed it nor the requests for every other cluster. Requests still
// holding it keep working (Close is idempotent).
//
// A runtime nobody uses is unloaded (UnloadIdle): one that no request
// asked for (Runtime; Peek does not count) for the idle time and that has
// no lease (Acquire: requests while they run, live-update streams,
// terminals) is removed from the cache and closed, which stops its
// sampler, Prometheus discovery, CRD watch, capability probe and watch
// hub. The next request builds it again.
type Manager struct {
	mu         sync.Mutex
	getCluster func(int64) (*store.Cluster, error)
	build      func(store.Cluster) (*Runtime, error)
	runtimes   map[int64]*managed
	// removed holds the ids of deleted clusters. Cluster ids are never
	// reused, so a request that read a record before its deletion cannot
	// build (and leave behind) a runtime that nothing would ever close.
	removed map[int64]struct{}
	now     func() time.Time // a variable for tests
}

// managed is a cached runtime with its use; guarded by Manager.mu.
type managed struct {
	rt       *Runtime
	lastUsed time.Time // when a request last asked for it or a lease ended
	leases   int       // Acquire calls not released yet
}

// unloadInterval is how often RunUnloader looks for idle runtimes.
const unloadInterval = time.Minute

// NewManagerFor builds real runtimes that connect to the clusters with opts.
func NewManagerFor(st *store.Store, opts Options) *Manager {
	return NewManagerWith(st.GetCluster, func(c store.Cluster) (*Runtime, error) { return newRuntime(c, opts) })
}

// NewManagerWith builds runtimes with build, e.g. one returning
// NewRuntimeForTest runtimes around fake clients.
func NewManagerWith(getCluster func(int64) (*store.Cluster, error), build func(store.Cluster) (*Runtime, error)) *Manager {
	return &Manager{getCluster: getCluster, build: build, runtimes: map[int64]*managed{}, removed: map[int64]struct{}{}, now: time.Now}
}

// SetClockForTest makes the manager measure idle time with now.
func (m *Manager) SetClockForTest(now func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = now
}

// Runtime returns the runtime of cluster, building it on first use. When
// the stored record changed since (new credentials, rename, read-only or
// environment flag) the runtime is rebuilt, so Runtime.Cluster always
// matches the database. Such edits are rare admin actions; the price is a
// fresh metrics-server sample history. A removed cluster gets
// ErrClusterRemoved, a record older than the stored one ErrClusterChanged.
func (m *Manager) Runtime(cluster *store.Cluster) (*Runtime, error) {
	m.mu.Lock()
	if _, gone := m.removed[cluster.ID]; gone {
		m.mu.Unlock()
		return nil, ErrClusterRemoved
	}
	var stale *Runtime
	if cached, ok := m.runtimes[cluster.ID]; ok {
		if cached.rt.Cluster == *cluster {
			cached.lastUsed = m.now()
			m.mu.Unlock()
			return cached.rt, nil
		}
		stale = cached.rt
	}
	// A different record may be older, even on a cache miss after Drop.
	// Check before evicting or building. The caller must retry with fresh
	// authorization checks if its snapshot no longer matches.
	current, err := m.getCluster(cluster.ID)
	if errors.Is(err, store.ErrNotFound) {
		err = ErrClusterRemoved
	} else if err == nil && *current != *cluster {
		err = ErrClusterChanged
	}
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	delete(m.runtimes, cluster.ID)
	rt, err := m.build(*cluster)
	if err == nil {
		m.runtimes[cluster.ID] = &managed{rt: rt, lastUsed: m.now()}
	}
	m.mu.Unlock()
	if stale != nil {
		go stale.Close()
	}
	return rt, err
}

// Drop forgets the cached runtime of a cluster whose record
// changed (e.g. new credentials) and closes it, so that its background work
// stops using the old record; the next request builds a fresh one.
func (m *Manager) Drop(clusterID int64) {
	m.mu.Lock()
	cached := m.runtimes[clusterID]
	delete(m.runtimes, clusterID)
	m.mu.Unlock()
	if cached != nil {
		go cached.rt.Close()
	}
}

// Remove forgets and closes the runtime of a deleted cluster for good:
// Runtime refuses to build another one for its id.
func (m *Manager) Remove(clusterID int64) {
	m.mu.Lock()
	m.removed[clusterID] = struct{}{}
	m.mu.Unlock()
	m.Drop(clusterID)
}

// Peek returns the cached runtime of cluster when one is built for its
// current record, without building one (e.g. to show what is known about
// clusters nobody uses right now). It does not count as a use: it keeps
// no runtime from being unloaded.
func (m *Manager) Peek(cluster *store.Cluster) *Runtime {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cached, ok := m.runtimes[cluster.ID]; ok && cached.rt.Cluster == *cluster {
		return cached.rt
	}
	return nil
}

// Acquire keeps rt (for a user's view, the runtime it belongs to) loaded
// until release is called; release counts as a use. A runtime that is no
// longer cached (dropped, replaced, unloaded) gets a lease that holds
// nothing. Calling release more than once is harmless.
func (m *Manager) Acquire(rt *Runtime) (release func()) {
	owner := rt
	if rt.shared != nil && rt.owner != nil {
		owner = rt.owner
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cached, ok := m.runtimes[owner.Cluster.ID]
	if !ok || cached.rt != owner {
		return func() {}
	}
	cached.leases++
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			cached.leases--
			cached.lastUsed = m.now()
		})
	}
}

// Live is the number of loaded runtimes.
func (m *Manager) Live() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.runtimes)
}

// UnloadIdle unloads the runtimes without a lease that no request asked
// for during idle, and returns how many. They leave the cache under the
// lock and are closed outside it.
func (m *Manager) UnloadIdle(idle time.Duration) int {
	var unloaded []*Runtime
	m.mu.Lock()
	now := m.now()
	for id, cached := range m.runtimes {
		if cached.leases == 0 && now.Sub(cached.lastUsed) >= idle {
			delete(m.runtimes, id)
			unloaded = append(unloaded, cached.rt)
		}
	}
	m.mu.Unlock()
	for _, rt := range unloaded {
		log.Printf("[kube] cluster=%s unused for %s: connection closed", rt.Cluster.Name, idle)
		rt.Close()
	}
	return len(unloaded)
}

// RunUnloader calls UnloadIdle every minute until ctx ends; idle <= 0
// keeps every runtime loaded.
func (m *Manager) RunUnloader(ctx context.Context, idle time.Duration) {
	if idle <= 0 {
		return
	}
	ticker := time.NewTicker(unloadInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.UnloadIdle(idle)
		}
	}
}
