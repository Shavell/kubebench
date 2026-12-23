// Package kube holds one Runtime per cluster: typed and dynamic clients,
// cached discovery with a RESTMapper, the metrics sampler, Prometheus
// access and probed capabilities.
package kube

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/metadata"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/restmapper"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	metricsv "k8s.io/metrics/pkg/client/clientset/versioned"

	"kubebench/internal/cloud"
	"kubebench/internal/cloudauth"
	"kubebench/internal/reason"
	"kubebench/internal/store"
	"kubebench/internal/watch"
)

type Capabilities struct {
	CRDs bool `json:"crds"`
	Helm bool `json:"helm"`
	Exec bool `json:"exec"`
	// OptionalResources are the keys of OptionalResources the cluster
	// serves (OpenShift's resource types, §7.15).
	OptionalResources []string `json:"optionalResources"`

	// Namespace access (§7.16). ListNamespaces: the credential may list
	// namespaces. Namespaces: what the UI offers when it may not (the
	// cluster's allowed namespaces, else the detected ones).
	// DefaultNamespace: where the UI starts on the cluster ("" = all
	// namespaces). ExecNamespaces and HelmNamespaces: when Exec or Helm are
	// allowed only in some of the probed namespaces, those (empty =
	// cluster-wide).
	ListNamespaces   bool     `json:"listNamespaces"`
	Namespaces       []string `json:"namespaces"`
	DefaultNamespace string   `json:"defaultNamespace"`
	ExecNamespaces   []string `json:"execNamespaces,omitempty"`
	HelmNamespaces   []string `json:"helmNamespaces,omitempty"`
}

// Runtime is the connection to one cluster. Its exported fields are set at
// construction and not changed afterwards: the Manager replaces the whole
// Runtime when the stored cluster record changes. The clients are
// interfaces so tests can inject fakes (see NewRuntimeForTest).
//
// A Runtime either uses the stored credential (the one the Manager
// caches) or is a user's view of it (ForUser, §7.20): a view has clients
// that impersonate the user, its own capability probe and access cache,
// and shares the cluster's background state (discovery, the watch hub,
// the metrics sampler, Prometheus discovery, cloud detection), which
// keeps working with the stored credential.
type Runtime struct {
	Cluster store.Cluster
	Config  *rest.Config
	CS      kubernetes.Interface
	Dyn     dynamic.Interface
	Metrics metricsv.Interface
	Sampler *Sampler

	*shared // the cluster's background state, common to all views

	meta     metadata.Interface // object metadata only (counts; the hub's informers use the stored credential's)
	identity *Identity          // the impersonated user of a view; nil with the stored credential
	access   *accessCache       // a view's cached access reviews

	capsMu sync.RWMutex
	caps   Capabilities
	probed chan struct{} // closed once the capability probe finished

	rawOnce   sync.Once // builds rawClient for RawGet on first use
	rawClient *http.Client
	rawErr    error

	proxyOnce sync.Once // builds the service browser's transport; see ProxyTransport
	proxyRT   http.RoundTripper
	proxyBase *url.URL
	proxyErr  error
}

// shared is the state of a cluster connection that does not depend on who
// uses it: it is built with the stored credential and shared by the
// runtime and every user's view of it.
type shared struct {
	opts      Options
	watch     *watch.Hub // live updates (§7.10); see Watch
	discovery discovery.CachedDiscoveryInterface
	mapper    *restmapper.DeferredDiscoveryRESTMapper
	resetMu   sync.Mutex    // guards lastReset
	lastReset time.Time     // when retryOnNoMatch last refreshed discovery
	promDone  chan struct{} // closed once Prometheus discovery finished
	promOnce  sync.Once     // closes promDone
	stop      chan struct{} // closed by Close; ends Prometheus rediscovery
	// promLogged is the last "no Prometheus" outcome findProm logged; only
	// findProm (one goroutine) uses it.
	promLogged string
	closeOnce  sync.Once

	// views are the users' impersonating views (§7.20); newClients builds
	// their clients (a variable for tests).
	views      *viewCache
	newClients func(*rest.Config) (*clients, error)
	owner      *Runtime // the runtime with the stored credential

	mu       sync.RWMutex
	prom     *PromSource
	promErr  error      // why OpenShift monitoring is unusable, when prom is nil
	platform cloudState // see Cloud
}

// Options are the server-wide settings every Runtime shares.
type Options struct {
	Monitoring MonitoringOptions
}

// newRuntime connects to cluster and starts its background work: the
// metrics sampler, Prometheus discovery and the capability probe.
func newRuntime(cluster store.Cluster, opts Options) (*Runtime, error) {
	config, err := restConfigFor(&cluster)
	if err != nil {
		return nil, err
	}
	config.QPS = 50
	config.Burst = 100
	// Names KubeBench in the API server's audit log, and as the field
	// manager of changes made without an explicit one.
	config.UserAgent = FieldManager

	c, err := clientsFor(config)
	if err != nil {
		return nil, err
	}
	disc, err := discoveryFor(config)
	if err != nil {
		return nil, err
	}
	rt := assemble(cluster, config, c.cs, disc, c.dyn, c.meta, c.metrics)
	rt.opts = opts
	rt.newClients = clientsFor
	rt.Sampler.start()
	go rt.watchProm(rt.stop)
	go rt.watchCRDs(rt.stop, c.meta)
	go rt.probeCapabilities()
	go rt.detectCloudOnce()
	return rt, nil
}

// clients are the API clients of one cluster.
type clients struct {
	cs      kubernetes.Interface
	dyn     dynamic.Interface
	meta    metadata.Interface
	metrics metricsv.Interface
}

// clientsFor builds the typed, dynamic, metadata-only and metrics clients
// over one HTTP client that does not follow redirects (see httpClientFor).
func clientsFor(config *rest.Config) (*clients, error) {
	httpClient, err := httpClientFor(config)
	if err != nil {
		return nil, err
	}
	c := &clients{}
	if c.cs, err = kubernetes.NewForConfigAndClient(config, httpClient); err != nil {
		return nil, err
	}
	if c.dyn, err = dynamic.NewForConfigAndClient(config, httpClient); err != nil {
		return nil, err
	}
	if c.meta, err = metadata.NewForConfigAndClient(metadata.ConfigFor(config), httpClient); err != nil {
		return nil, err
	}
	if c.metrics, err = metricsv.NewForConfigAndClient(config, httpClient); err != nil {
		return nil, err
	}
	return c, nil
}

// discoveryTimeout bounds each discovery request. The RESTMapper holds
// its lock while it discovers, so an API server (or a proxy in front of
// it) that never answers would otherwise hold up every lookup of the
// cluster: requests, watch topics and counts alike. A variable for tests.
var discoveryTimeout = 30 * time.Second

// discoveryFor builds the discovery client behind the RESTMapper: unlike
// the other clients, which serve long-running requests (watches, log
// streams), its requests time out after discoveryTimeout. It has its own
// HTTP client, which does not follow redirects either (see httpClientFor).
func discoveryFor(config *rest.Config) (discovery.DiscoveryInterface, error) {
	timed := rest.CopyConfig(config)
	timed.Timeout = discoveryTimeout
	httpClient, err := httpClientFor(timed)
	if err != nil {
		return nil, err
	}
	return discovery.NewDiscoveryClientForConfigAndClient(timed, httpClient)
}

// NewRuntimeForTest builds a Runtime around injected (usually fake)
// clients. It starts no background work: the capability probe counts as
// finished with no capabilities, Prometheus discovery as finished without
// one, cloud detection as finished with nothing recognised (see
// DetectCloudForTest), the sampler as having found no metrics API,
// Metrics is nil, and Config points at an unreachable host. Tests that
// need metrics set Metrics and call SampleForTest; tests of RawGet set
// Config before using the runtime.
func NewRuntimeForTest(cluster store.Cluster, cs kubernetes.Interface, dyn dynamic.Interface) *Runtime {
	config := &rest.Config{Host: "https://kubebench.invalid"}
	rt := assemble(cluster, config, cs, cs.Discovery(), dyn, metadata.NewForConfigOrDie(config), nil)
	close(rt.probed)
	rt.promOnce.Do(func() { close(rt.promDone) })
	rt.Sampler.status = reason.New(reasonMetricsMissing, nil)
	rt.Sampler.scrapedOnce.Do(func() { close(rt.Sampler.scraped) })
	rt.platform.detection, rt.platform.at = cloud.Detection{Provider: cloud.ProviderKubernetes}, time.Now()
	close(rt.platform.done)
	return rt
}

// SetViewClientsForTest makes ForUser build users' views (§7.20) with
// the clients build returns for a view's impersonating config, instead of
// connecting to the cluster.
func (r *Runtime) SetViewClientsForTest(build func(*rest.Config) (kubernetes.Interface, dynamic.Interface)) {
	r.newClients = func(config *rest.Config) (*clients, error) {
		cs, dyn := build(config)
		return &clients{cs: cs, dyn: dyn, meta: metadata.NewForConfigOrDie(config)}, nil
	}
}

// DetectCloudForTest runs cloud detection against the runtime's clients
// now, as a fresh runtime does in the background.
func (r *Runtime) DetectCloudForTest() { r.refreshCloud() }

// ProbeForTest makes the capability probe of a runtime from
// NewRuntimeForTest pending again, as on a freshly built runtime, and
// returns the function that finishes it with caps. Call it before the
// runtime is used.
func (r *Runtime) ProbeForTest() (finish func(Capabilities)) {
	r.capsMu.Lock()
	r.caps = Capabilities{}
	r.capsMu.Unlock()
	r.probed = make(chan struct{})
	return func(caps Capabilities) {
		r.setCaps(caps)
		close(r.probed)
	}
}

// SetPromForTest makes Prom() return a Prometheus at the given Service,
// queried through the clientset's service proxy, as discovery would.
func (r *Runtime) SetPromForTest(namespace, service, port string) {
	r.setProm(r.proxiedProm(namespace, service, port), nil)
}

// DiscoverPromForTest runs Prometheus discovery again with opts, as a
// fresh runtime does in the background, and waits for it.
func (r *Runtime) DiscoverPromForTest(opts Options) {
	r.opts = opts
	r.findProm()
}

// SampleForTest scrapes Metrics once at now, as the sampler does every
// interval.
func (r *Runtime) SampleForTest(ctx context.Context, now time.Time) {
	sm, err := r.Sampler.scrape(ctx, now)
	r.Sampler.record(sm, err)
}

func assemble(cluster store.Cluster, config *rest.Config, cs kubernetes.Interface, disc discovery.DiscoveryInterface,
	dyn dynamic.Interface, meta metadata.Interface, metrics metricsv.Interface) *Runtime {
	cached := memory.NewMemCacheClient(disc)
	rt := &Runtime{
		Cluster: cluster,
		Config:  config,
		CS:      cs,
		Dyn:     dyn,
		meta:    meta,
		Metrics: metrics,
		probed:  make(chan struct{}),
		shared: &shared{
			discovery: cached,
			mapper:    restmapper.NewDeferredDiscoveryRESTMapper(cached),
			promDone:  make(chan struct{}),
			stop:      make(chan struct{}),
			platform:  cloudState{done: make(chan struct{})},
			views:     newViewCache(),
		},
	}
	rt.owner = rt
	rt.Sampler = newSampler(rt)
	rt.watch = watch.NewHub(meta, dyn, rt.resolveTopic, watch.Options{Cluster: cluster.Name})
	return rt
}

// Close stops the runtime's background work and ends its live-update
// subscriptions. It is safe to call more than once; the clients keep
// working for requests still holding the runtime. Closing a user's view
// does nothing: the background work belongs to the runtime.
func (r *Runtime) Close() {
	if r.identity != nil {
		return
	}
	r.closeOnce.Do(func() {
		close(r.stop)
		r.Sampler.Stop()
		r.watch.Close()
	})
}

// Prom returns the Prometheus discovery found, or nil; see
// WaitPromDiscovered.
func (r *Runtime) Prom() *PromSource {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.prom
}

// PromProblem explains why discovery found no Prometheus although the
// cluster has OpenShift monitoring (e.g. KubeBench lacks
// cluster-monitoring-view); nil otherwise.
func (r *Runtime) PromProblem() error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.promErr
}

// Caps returns the probed capabilities; all false until WaitProbed returns.
func (r *Runtime) Caps() Capabilities {
	r.capsMu.RLock()
	defer r.capsMu.RUnlock()
	return r.caps
}

func (r *Runtime) setCaps(caps Capabilities) {
	r.capsMu.Lock()
	r.caps = caps
	r.capsMu.Unlock()
}

// WaitProbed blocks until the capability probe finished, or returns ctx's
// error when ctx ends first.
func (r *Runtime) WaitProbed(ctx context.Context) error { return wait(ctx, r.probed) }

// WaitPromDiscovered blocks until Prometheus discovery finished, so that
// Prom() is final, or returns ctx's error when ctx ends first.
func (r *Runtime) WaitPromDiscovered(ctx context.Context) error { return wait(ctx, r.promDone) }

func wait(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func restConfigFor(cluster *store.Cluster) (*rest.Config, error) {
	if cluster.Source == store.SourceInCluster {
		return rest.InClusterConfig()
	}
	apiConfig, err := clientcmd.Load([]byte(cluster.Kubeconfig))
	if err != nil {
		return nil, err
	}
	contextName := cluster.Context
	if contextName == "" {
		contextName = apiConfig.CurrentContext
	}
	wrap, err := cloudAuth(apiConfig, contextName, cluster.Credentials)
	if err != nil {
		return nil, err
	}
	if wrap == nil {
		var user *clientcmdapi.AuthInfo
		if ctx, ok := apiConfig.Contexts[contextName]; ok {
			user = apiConfig.AuthInfos[ctx.AuthInfo]
		}
		if wrap, err = oidcAuth(user, cluster.ID, cluster.Name); err != nil {
			return nil, err
		}
	}
	config, err := clientcmd.NewNonInteractiveClientConfig(
		*apiConfig, contextName, &clientcmd.ConfigOverrides{}, nil,
	).ClientConfig()
	if err != nil {
		return nil, err
	}
	if wrap != nil {
		config.Wrap(wrap)
	}
	return config, nil
}

// cloudAuth replaces the EKS, GKE and AKS exec plugins of the context's
// user with in-process token providers (§7.12): it removes the recognised
// stanza from apiConfig and returns the transport wrapper that adds the
// tokens, or nil when the user needs none.
func cloudAuth(apiConfig *clientcmdapi.Config, contextName, storedCredentials string) (func(http.RoundTripper) http.RoundTripper, error) {
	creds, err := cloudauth.ParseCredentials(storedCredentials)
	if err != nil {
		return nil, err
	}
	var user *clientcmdapi.AuthInfo
	if ctx, ok := apiConfig.Contexts[contextName]; ok {
		user = apiConfig.AuthInfos[ctx.AuthInfo]
	}
	return cloudauth.Default.Apply(user, creds)
}

func (r *Runtime) probeCapabilities() {
	defer close(r.probed)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	caps := Capabilities{}

	crdGVR := schema.GroupVersionResource{
		Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions",
	}
	if _, err := r.Dyn.Resource(crdGVR).List(ctx, metav1.ListOptions{Limit: 1}); err == nil {
		caps.CRDs = true
	}

	// Helm needs the release secrets; probing a list in all namespaces
	// covers both the SDK availability and RBAC. Without it, and for exec,
	// probeNamespaces checks the cluster's namespaces one by one (§7.16).
	_, helmErr := r.CS.CoreV1().Secrets("").List(ctx, metav1.ListOptions{
		LabelSelector: "owner=helm", Limit: 1,
	})
	probeNamespaces(ctx, r.CS, &r.Cluster, helmErr == nil, &caps)
	if r.identity != nil {
		// A view reports what its user may do; what the cluster serves
		// is the runtime's finding.
		log.Printf("[capabilities] cluster=%s user=%s crds=%v helm=%v%v exec=%v%v namespaces=%v",
			r.Cluster.Name, r.identity.User, caps.CRDs, caps.Helm, caps.HelmNamespaces, caps.Exec, caps.ExecNamespaces,
			caps.ListNamespaces)
		if wait(ctx, r.owner.probed) == nil {
			caps.OptionalResources = r.owner.Caps().OptionalResources
		}
		r.setCaps(caps)
		return
	}
	caps.OptionalResources = servedOptional(r.CS.Discovery())
	r.setCaps(caps)
	log.Printf("[capabilities] cluster=%s crds=%v helm=%v%v exec=%v%v namespaces=%v optional=%v",
		r.Cluster.Name, caps.CRDs, caps.Helm, caps.HelmNamespaces, caps.Exec, caps.ExecNamespaces,
		caps.ListNamespaces, caps.OptionalResources)
}
