package kube

import (
	"container/list"
	"context"
	"log"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	metricsv1beta1 "k8s.io/metrics/pkg/apis/metrics/v1beta1"

	"kubebench/internal/reason"
)

const (
	sampleInterval = 15 * time.Second
	maxSamples     = 240 // ≈ 1h

	// nodeCapsMaxAge is how long the nodes' capacity is reused before the
	// nodes are listed again; a node that reports metrics but is not in
	// the list yet makes it listed again after nodeCapsRetry.
	nodeCapsMaxAge = 5 * time.Minute
	nodeCapsRetry  = time.Minute

	// maxWatchedPods bounds the Pods that keep a series (the ones asked
	// for most recently); one nobody asked for within podIdleTTL loses it.
	maxWatchedPods = 200
	podIdleTTL     = 15 * time.Minute

	// maxPodNamespaceLists: when the watched Pods are in more namespaces,
	// their metrics are read with one list of all namespaces.
	maxPodNamespaceLists = 8
)

type MetricPoint struct {
	Time  string  `json:"time"`
	Value float64 `json:"value"`
}

type usage struct{ cpu, memMi float64 }

// sample is one successful scrape of the nodes' metrics with the capacity
// of the nodes at that time, so every percentage refers to the nodes that
// existed when it was measured. It holds no Pod data: a Pod's series is
// kept only while someone watches it (podSeries).
type sample struct {
	seq         uint64 // position in the history; see podPoint
	time        string
	nodes       map[string]usage // usage of the nodes that reported metrics
	nodeCaps    map[string]usage // capacity of every node; shared by the samples of one node list, never changed
	cluster     usage            // sum of nodes
	clusterCaps usage            // capacity of the nodes that reported metrics
	podRef      usage            // capacity Pod percentages refer to (see PodSeries)
}

// podPoint is one measured use of a watched Pod, with the capacity its
// percentage refers to; seq is the sample it belongs to.
type podPoint struct {
	seq  uint64
	time string
	used usage
	ref  usage
}

// podSeries is the history of a Pod someone asked for (PodSeries).
type podSeries struct {
	key       string // "namespace/name"
	lastAsked time.Time
	points    []podPoint
}

// nodeCapsCache is the capacity of the nodes from their latest list.
type nodeCapsCache struct {
	at     time.Time
	caps   map[string]usage // never changed once stored: samples share it
	podRef usage
}

// Sampler polls metrics.k8s.io into a ring buffer so "last N minutes"
// series exist even without Prometheus (it keeps running with
// Prometheus: the overview's use and source=metrics-server rely on it).
// It only ever answers with what a scrape measured: while the metrics
// API does not work, every question gets the reason (Status) instead of
// zeros.
//
// The history holds cluster totals and node usage only. Pod metrics are
// read only for the Pods whose series someone asked for, at most
// maxWatchedPods of them, each until nobody asked for podIdleTTL.
type Sampler struct {
	rt  *Runtime
	now func() time.Time // the clock of PodSeries' requests; a variable for tests

	scrapeMu sync.Mutex    // one scrape at a time; guards nodeCaps
	nodeCaps nodeCapsCache // see nodeCapacity

	mu        sync.RWMutex
	buffer    []sample
	seq       uint64 // seq of the newest sample
	status    error  // why the latest scrape failed; nil after a successful one
	podStatus error  // why the latest read of the watched Pods' metrics failed
	pods      map[string]*list.Element
	podLRU    *list.List // of *podSeries, most recently asked for first

	scraped     chan struct{} // closed after the first scrape attempt
	scrapedOnce sync.Once
	stop        chan struct{}
}

func newSampler(rt *Runtime) *Sampler {
	return &Sampler{
		rt: rt, now: time.Now,
		pods: map[string]*list.Element{}, podLRU: list.New(),
		scraped: make(chan struct{}), stop: make(chan struct{}),
	}
}

// start begins polling in the background until Stop.
func (s *Sampler) start() { go s.loop() }

// Stop ends polling; call it once (Runtime.Close does).
func (s *Sampler) Stop() { close(s.stop) }

func (s *Sampler) loop() {
	s.tick()
	ticker := time.NewTicker(sampleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.tick()
		}
	}
}

func (s *Sampler) tick() {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	s.sampleAt(ctx, time.Now())
}

// sampleAt scrapes the metrics API and records the outcome.
func (s *Sampler) sampleAt(ctx context.Context, now time.Time) {
	s.scrapeMu.Lock()
	defer s.scrapeMu.Unlock()
	sm, err := s.scrape(ctx, now)
	var pods map[string]usage
	var podErr error
	watched := s.watchedPodKeys()
	if err == nil && len(watched) > 0 {
		pods, podErr = s.scrapePods(ctx, watched)
	}
	s.record(sm, err, pods, podErr, now)
}

// scrape reads the node metrics and relates them to the nodes' capacity.
func (s *Sampler) scrape(ctx context.Context, now time.Time) (sample, error) {
	nodeMetrics, err := s.rt.Metrics.MetricsV1beta1().NodeMetricses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return sample{}, s.rt.explainMetricsAPI(ctx, err)
	}
	if len(nodeMetrics.Items) == 0 {
		return sample{}, reason.New(reasonMetricsEmpty, nil)
	}
	reported := make([]string, 0, len(nodeMetrics.Items))
	for _, m := range nodeMetrics.Items {
		reported = append(reported, m.Name)
	}
	caps, err := s.nodeCapacity(ctx, now, reported)
	if err != nil {
		return sample{}, err
	}

	sm := sample{
		time:     now.Format("15:04"),
		nodes:    make(map[string]usage, len(nodeMetrics.Items)),
		nodeCaps: caps.caps,
		podRef:   caps.podRef,
	}
	for _, m := range nodeMetrics.Items {
		capacity, known := caps.caps[m.Name]
		if !known {
			continue // a node that is gone (or not listed yet) has no capacity to relate to
		}
		u := usage{cpu: CPUCores(m.Usage.Cpu()), memMi: MemoryMi(m.Usage.Memory())}
		sm.nodes[m.Name] = u
		sm.cluster.cpu += u.cpu
		sm.cluster.memMi += u.memMi
		sm.clusterCaps.cpu += capacity.cpu
		sm.clusterCaps.memMi += capacity.memMi
	}
	if len(sm.nodes) == 0 {
		return sample{}, reason.New(reasonMetricsEmpty, nil)
	}
	return sm, nil
}

// nodeCapacity is the nodes' capacity from a list at most nodeCapsMaxAge
// old (sooner when a node in reported is not in it). The list is read
// from the API server's cache. When listing fails, the previous list is
// used while there is one.
func (s *Sampler) nodeCapacity(ctx context.Context, now time.Time, reported []string) (nodeCapsCache, error) {
	cached := s.nodeCaps
	fresh := cached.caps != nil && now.Sub(cached.at) < nodeCapsMaxAge
	if fresh && now.Sub(cached.at) >= nodeCapsRetry {
		for _, name := range reported {
			if _, known := cached.caps[name]; !known {
				fresh = false
				break
			}
		}
	}
	if fresh {
		return cached, nil
	}
	nodes, err := s.rt.CS.CoreV1().Nodes().List(ctx, metav1.ListOptions{ResourceVersion: "0"})
	if err != nil {
		if cached.caps != nil {
			return cached, nil
		}
		return nodeCapsCache{}, reason.Wrap(err, reasonNodeCapacity, reason.Params{"detail": err.Error()})
	}
	next := nodeCapsCache{at: now, caps: make(map[string]usage, len(nodes.Items))}
	first := ""
	for _, n := range nodes.Items {
		next.caps[n.Name] = usage{cpu: CPUCores(n.Status.Capacity.Cpu()), memMi: MemoryMi(n.Status.Capacity.Memory())}
		if first == "" || n.Name < first {
			first = n.Name
		}
	}
	next.podRef = next.caps[first]
	s.nodeCaps = next
	return next, nil
}

// watchedPodKeys are the keys of the Pods whose series are kept.
func (s *Sampler) watchedPodKeys() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Collect(maps.Keys(s.pods))
}

// scrapePods reads the metrics of the Pods with keys: a list per
// namespace, or one of all namespaces when they are in many.
func (s *Sampler) scrapePods(ctx context.Context, keys []string) (map[string]usage, error) {
	wanted := make(map[string]bool, len(keys))
	namespaces := map[string]bool{}
	for _, key := range keys {
		wanted[key] = true
		namespace, _, _ := strings.Cut(key, "/")
		namespaces[namespace] = true
	}
	lists := slices.Sorted(maps.Keys(namespaces))
	if len(lists) > maxPodNamespaceLists {
		lists = []string{metav1.NamespaceAll}
	}
	out := map[string]usage{}
	for _, namespace := range lists {
		podMetrics, err := s.rt.Metrics.MetricsV1beta1().PodMetricses(namespace).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, s.rt.explainMetricsAPI(ctx, err)
		}
		for i := range podMetrics.Items {
			m := &podMetrics.Items[i]
			if key := m.Namespace + "/" + m.Name; wanted[key] {
				out[key] = podUse(m)
			}
		}
	}
	return out, nil
}

// podUse is the sum of a Pod's containers' use.
func podUse(m *metricsv1beta1.PodMetrics) usage {
	var u usage
	for _, c := range m.Containers {
		u.cpu += CPUCores(c.Usage.Cpu())
		u.memMi += MemoryMi(c.Usage.Memory())
	}
	return u
}

// record keeps a successful sample with the use of the watched Pods (or
// why reading it failed), or the reason the scrape failed, and forgets
// the Pods nobody asked for within podIdleTTL. A change of state is
// logged once instead of on every tick.
func (s *Sampler) record(sm sample, err error, pods map[string]usage, podErr error, now time.Time) {
	s.mu.Lock()
	changed := (err == nil) != (s.status == nil) || (err != nil && err.Error() != s.status.Error())
	s.status = err
	if err == nil {
		s.seq++
		sm.seq = s.seq
		s.buffer = append(s.buffer, sm)
		if len(s.buffer) > maxSamples {
			s.buffer = s.buffer[1:]
		}
		s.podStatus = podErr
		for key, used := range pods {
			if e, ok := s.pods[key]; ok {
				ps := e.Value.(*podSeries)
				ps.points = append(ps.points, podPoint{seq: sm.seq, time: sm.time, used: used, ref: sm.podRef})
				if len(ps.points) > maxSamples {
					ps.points = ps.points[1:]
				}
			}
		}
	}
	for e := s.podLRU.Back(); e != nil; {
		ps := e.Value.(*podSeries)
		if now.Sub(ps.lastAsked) <= podIdleTTL {
			break // the rest were asked for more recently
		}
		prev := e.Prev()
		s.podLRU.Remove(e)
		delete(s.pods, ps.key)
		e = prev
	}
	s.mu.Unlock()
	s.scrapedOnce.Do(func() { close(s.scraped) })
	if changed && s.rt != nil {
		if err != nil {
			log.Printf("[sampler] cluster=%s metrics unavailable: %v", s.rt.Cluster.Name, err)
		} else {
			log.Printf("[sampler] cluster=%s metrics available", s.rt.Cluster.Name)
		}
	}
}

// watchedPods is the number of Pods whose series are kept.
func (s *Sampler) watchedPods() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.pods)
}

// Status is nil when the latest scrape of the metrics API succeeded, else
// the reason it has no data. It waits for the first scrape until ctx ends.
func (s *Sampler) Status(ctx context.Context) error {
	if err := wait(ctx, s.scraped); err != nil {
		return reason.New(reasonMetricsPending, nil)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.status
}

// pct is value as a percentage of total; ok is false without a capacity.
func pct(value, total float64) (float64, bool) {
	if total <= 0 {
		return 0, false
	}
	return math.Round(value/total*1000) / 10, true
}

// window is the number of newest samples a series of minutes covers.
func window(minutes int) int {
	return max(1, minutes*60/int(sampleInterval.Seconds()))
}

// checkMetric refuses what metrics.k8s.io does not report.
func checkMetric(metric string) error {
	if metric != "cpu" && metric != "memory" {
		// metrics.k8s.io reports CPU and memory only.
		return reason.New(reasonNeedsPrometheus, reason.Params{"metric": metric})
	}
	return nil
}

// series picks a point from each of the newest samples of the window;
// pick reports false for a sample that has no value (the node was not
// measured then), which is left out rather than drawn as zero.
func (s *Sampler) series(ctx context.Context, metric string, minutes int, pick func(sample) (float64, bool)) ([]MetricPoint, error) {
	if err := checkMetric(metric); err != nil {
		return nil, err
	}
	if err := s.Status(ctx); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	start := max(0, len(s.buffer)-window(minutes))
	points := []MetricPoint{}
	for _, sm := range s.buffer[start:] {
		if v, ok := pick(sm); ok {
			points = append(points, MetricPoint{Time: sm.time, Value: v})
		}
	}
	return points, nil
}

// percentOf is u's metric ("cpu" or "memory") as a percentage of capacity.
func (u usage) percentOf(metric string, capacity usage) (float64, bool) {
	if metric == "cpu" {
		return pct(u.cpu, capacity.cpu)
	}
	return pct(u.memMi, capacity.memMi)
}

// ClusterSeries is the cluster's CPU or memory use in percent of the
// capacity of the nodes that reported metrics.
func (s *Sampler) ClusterSeries(ctx context.Context, metric string, minutes int) ([]MetricPoint, error) {
	return s.series(ctx, metric, minutes, func(sm sample) (float64, bool) {
		return sm.cluster.percentOf(metric, sm.clusterCaps)
	})
}

// NodeSeries is a node's CPU or memory use in percent of its capacity.
func (s *Sampler) NodeSeries(ctx context.Context, node, metric string, minutes int) ([]MetricPoint, error) {
	return s.series(ctx, metric, minutes, func(sm sample) (float64, bool) {
		u, measured := sm.nodes[node]
		if !measured {
			return 0, false
		}
		return u.percentOf(metric, sm.nodeCaps[node])
	})
}

// PodSeries is a pod's CPU or memory use in percent of one node's capacity,
// like Lens: that of the first node by name, so every point of a sample
// refers to the same node. Only Pods someone asks for have a history: the
// first request starts it with the Pod's current use, the following
// scrapes add to it.
func (s *Sampler) PodSeries(ctx context.Context, namespace, pod, metric string, minutes int) ([]MetricPoint, error) {
	if err := checkMetric(metric); err != nil {
		return nil, err
	}
	if err := s.Status(ctx); err != nil {
		return nil, err
	}
	key := namespace + "/" + pod
	if s.watchPod(key) {
		if err := s.firstPodPoint(ctx, key, namespace, pod); err != nil {
			return nil, err
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.podStatus != nil {
		return nil, s.podStatus
	}
	points := []MetricPoint{}
	e, ok := s.pods[key]
	if !ok {
		return points, nil // forgotten meanwhile (many Pods asked for)
	}
	since := s.seq - min(s.seq, uint64(window(minutes)))
	for _, p := range e.Value.(*podSeries).points {
		if p.seq <= since {
			continue
		}
		if v, ok := p.used.percentOf(metric, p.ref); ok {
			points = append(points, MetricPoint{Time: p.time, Value: v})
		}
	}
	return points, nil
}

// watchPod marks key as asked for now and reports whether its series
// starts now, forgetting the one asked for least recently when
// maxWatchedPods are watched.
func (s *Sampler) watchPod(key string) bool {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.pods[key]; ok {
		e.Value.(*podSeries).lastAsked = now
		s.podLRU.MoveToFront(e)
		return false
	}
	if s.podLRU.Len() >= maxWatchedPods {
		oldest := s.podLRU.Back()
		s.podLRU.Remove(oldest)
		delete(s.pods, oldest.Value.(*podSeries).key)
	}
	s.pods[key] = s.podLRU.PushFront(&podSeries{key: key, lastAsked: now})
	return true
}

// firstPodPoint starts the series of a Pod asked for the first time with
// its current use, so it does not wait for the next scrape. A Pod
// without metrics gets no point.
func (s *Sampler) firstPodPoint(ctx context.Context, key, namespace, pod string) error {
	if s.rt == nil || s.rt.Metrics == nil {
		return nil
	}
	m, err := s.rt.Metrics.MetricsV1beta1().PodMetricses(namespace).Get(ctx, pod, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return s.rt.explainMetricsAPI(ctx, err)
	}
	used := podUse(m)
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.pods[key]
	if !ok || len(s.buffer) == 0 {
		return nil
	}
	if ps := e.Value.(*podSeries); len(ps.points) == 0 {
		last := s.buffer[len(s.buffer)-1]
		ps.points = append(ps.points, podPoint{seq: last.seq, time: s.now().Format("15:04"), used: used, ref: last.podRef})
	}
	return nil
}

// latest is the cluster's use in the newest sample, or the reason there is
// none.
func (s *Sampler) latest(ctx context.Context) (used, capacity usage, err error) {
	if err := s.Status(ctx); err != nil {
		return usage{}, usage{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.buffer) == 0 {
		return usage{}, usage{}, reason.New(reasonMetricsPending, nil)
	}
	last := s.buffer[len(s.buffer)-1]
	return last.cluster, last.clusterCaps, nil
}
