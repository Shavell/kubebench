package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"kubebench/internal/kube"
	"kubebench/internal/plugin"
)

// A request to a hung API server ends at the request timeout with 504,
// while long-running routes get no deadline.
func TestRequestTimeout(t *testing.T) {
	e := newTestEnv(t, map[string]string{"KUBEBENCH_REQUEST_TIMEOUT": "1s"})
	hung := make(chan struct{})
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-hung:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(api.Close)
	t.Cleanup(func() { close(hung) })
	cs, err := kubernetes.NewForConfig(&rest.Config{Host: api.URL})
	if err != nil {
		t.Fatal(err)
	}
	e.srv.handle("GET /api/test/hung", accessRead, func(w http.ResponseWriter, r *http.Request, c *call) {
		_, err := cs.CoreV1().Pods("").List(r.Context(), metav1.ListOptions{})
		plugin.WriteK8sError(w, err)
	})
	deadlines := map[string]bool{}
	probe := func(name string) handlerFunc {
		return func(w http.ResponseWriter, r *http.Request, c *call) {
			_, deadlines[name] = r.Context().Deadline()
			writeOK(w)
		}
	}
	e.srv.handle("GET /api/test/read", accessRead, probe("read"))
	e.srv.handle("POST /api/test/write", accessWrite, probe("write"))
	e.srv.handle("GET /api/test/stream", accessRead|longRunning, probe("stream"))
	e.srv.handle("GET /api/test/admin", accessAdmin, probe("admin"))

	start := time.Now()
	expect(t, e.do(http.MethodGet, "/api/test/hung", "bob", nil), http.StatusGatewayTimeout, plugin.CodeKubernetes)
	if d := time.Since(start); d < time.Second || d > 10*time.Second {
		t.Fatalf("the hung request took %v, want about the 1s timeout", d)
	}

	expect(t, e.do(http.MethodGet, "/api/test/read", "bob", nil), http.StatusOK, "")
	expect(t, e.do(http.MethodPost, "/api/test/write", "alice", nil), http.StatusOK, "")
	expect(t, e.do(http.MethodGet, "/api/test/stream", "bob", nil), http.StatusOK, "")
	expect(t, e.do(http.MethodGet, "/api/test/admin", "admin", nil), http.StatusOK, "")
	want := map[string]bool{"read": true, "write": true, "stream": false, "admin": false}
	for name, bounded := range want {
		if deadlines[name] != bounded {
			t.Errorf("%s: deadline = %v, want %v", name, deadlines[name], bounded)
		}
	}
}

func TestRequestTimeoutDisabled(t *testing.T) {
	e := newTestEnv(t, map[string]string{"KUBEBENCH_REQUEST_TIMEOUT": "0"})
	var bounded bool
	e.srv.handle("GET /api/test/read", accessRead, func(w http.ResponseWriter, r *http.Request, c *call) {
		_, bounded = r.Context().Deadline()
		writeOK(w)
	})
	expect(t, e.do(http.MethodGet, "/api/test/read", "bob", nil), http.StatusOK, "")
	if bounded {
		t.Fatal("KUBEBENCH_REQUEST_TIMEOUT=0 must not set a deadline")
	}
}

func TestIsDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()
	for _, err := range []error{ctx.Err(), &rateLimitErr{}} {
		if !plugin.IsDeadline(err) {
			t.Errorf("IsDeadline(%v) = false", err)
		}
	}
	if plugin.IsDeadline(context.Canceled) || plugin.IsDeadline(nil) {
		t.Error("IsDeadline must not match cancellation or nil")
	}
}

// rateLimitErr is what client-go returns when its rate limiter would wait
// past the deadline.
type rateLimitErr struct{}

func (*rateLimitErr) Error() string {
	return "client rate limiter Wait returned an error: rate: Wait(n=1) would exceed context deadline"
}

// timedPlugin records whether its routes run under a deadline.
type timedPlugin struct {
	mu        sync.Mutex
	deadlines map[string]bool
}

func (*timedPlugin) Manifest() plugin.Manifest {
	return plugin.Manifest{ID: "timed", Name: "Timed", Version: "0.0.1", Description: "test plugin", Category: "tools"}
}

func (*timedPlugin) Detect(context.Context, *kube.Runtime) plugin.Status {
	return plugin.Status{Available: true}
}

func (p *timedPlugin) Routes(r plugin.Router) {
	r.Handle(http.MethodGet, "/hung", plugin.AccessRead, func(w http.ResponseWriter, r *http.Request, _ *plugin.Context) {
		select {
		case <-r.Context().Done():
			plugin.WriteK8sError(w, r.Context().Err())
		case <-time.After(10 * time.Second):
			plugin.WriteJSON(w, map[string]bool{"ok": true})
		}
	})
	probe := func(name string) plugin.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request, _ *plugin.Context) {
			_, bounded := r.Context().Deadline()
			p.mu.Lock()
			p.deadlines[name] = bounded
			p.mu.Unlock()
			plugin.WriteJSON(w, map[string]bool{"ok": true})
		}
	}
	r.Handle(http.MethodGet, "/read", plugin.AccessRead, probe("read"))
	r.Handle(http.MethodPost, "/write", plugin.AccessWrite|plugin.DryRunnable, probe("write"))
	r.Handle(http.MethodGet, "/exec", plugin.AccessExec, probe("exec"))
	r.Handle(http.MethodPost, "/contribute", plugin.AccessContribute, probe("contribute"))
	r.Handle(http.MethodPost, "/long", plugin.AccessWrite|plugin.LongRunning, probe("long"))
	r.Handle(http.MethodPost, "/long-read", plugin.AccessRead|plugin.LongRunning, probe("long-read"))
	r.Handle(http.MethodPost, "/admin", plugin.AccessAdmin, probe("admin"))
}

// Plugin routes end at the request timeout like core routes, unless the
// plugin marks them long-running.
func TestPluginRequestTimeout(t *testing.T) {
	p := &timedPlugin{deadlines: map[string]bool{}}
	e := newTestEnv(t, map[string]string{"KUBEBENCH_REQUEST_TIMEOUT": "1s"}, p)

	start := time.Now()
	expect(t, e.do(http.MethodGet, "/api/plugins/timed/hung", "bob", nil), http.StatusGatewayTimeout, plugin.CodeKubernetes)
	if d := time.Since(start); d < time.Second || d > 5*time.Second {
		t.Fatalf("the hung plugin request took %v, want about the 1s timeout", d)
	}

	expect(t, e.do(http.MethodGet, "/api/plugins/timed/read", "bob", nil), http.StatusOK, "")
	expect(t, e.do(http.MethodPost, "/api/plugins/timed/write", "alice", nil), http.StatusOK, "")
	expect(t, e.do(http.MethodGet, "/api/plugins/timed/exec", "alice", nil), http.StatusOK, "")
	expect(t, e.do(http.MethodPost, "/api/plugins/timed/contribute", "alice", nil), http.StatusOK, "")
	expect(t, e.do(http.MethodPost, "/api/plugins/timed/long", "alice", nil), http.StatusOK, "")
	expect(t, e.do(http.MethodPost, "/api/plugins/timed/long-read", "bob", nil), http.StatusOK, "")
	expect(t, e.do(http.MethodPost, "/api/plugins/timed/admin", "admin", nil), http.StatusOK, "")
	want := map[string]bool{
		"read": true, "write": true, "exec": true, "contribute": true,
		"long": false, "long-read": false, "admin": false,
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for name, bounded := range want {
		got, ok := p.deadlines[name]
		if !ok {
			t.Errorf("%s: the route did not run", name)
		} else if got != bounded {
			t.Errorf("%s: deadline = %v, want %v", name, got, bounded)
		}
	}
}

// LongRunning is a flag: the level stays what it was combined with.
func TestLongRunningAccess(t *testing.T) {
	a := plugin.AccessWrite | plugin.DryRunnable | plugin.LongRunning
	if a.Level() != plugin.AccessWrite || !a.IsDryRunnable() || !a.IsLongRunning() {
		t.Fatalf("Level = %v, dry-runnable = %v, long-running = %v", a.Level(), a.IsDryRunnable(), a.IsLongRunning())
	}
	if plugin.AccessRead.IsLongRunning() {
		t.Fatal("AccessRead must not be long-running")
	}
}
