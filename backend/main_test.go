package main

import (
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"k8s.io/client-go/tools/clientcmd"

	"kubebench/internal/config"
	"kubebench/internal/kube"
	"kubebench/internal/password"
	"kubebench/internal/store"
)

func testConfig(t *testing.T, env map[string]string) *config.Config {
	t.Helper()
	vars := map[string]string{"KUBEBENCH_DB": filepath.Join(t.TempDir(), "kubebench.db")}
	for k, v := range env {
		vars[k] = v
	}
	cfg, err := config.FromEnv(func(k string) (string, bool) { v, ok := vars[k]; return v, ok }, false)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// migratedDB is the content of a database with every migration applied,
// made once per run: migrating costs about 10 ms per database, 160 ms
// under the race detector. A migrated database without rows is what a
// first start finds after migrating.
var migratedDB = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "kubebench-main-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "kubebench.db")
	st, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	if err := st.Close(); err != nil { // checkpoints the WAL into the file
		return nil, err
	}
	return os.ReadFile(path)
})

// openStore opens cfg's database, starting from a copy of migratedDB.
func openStore(t *testing.T, cfg *config.Config) *store.Store {
	t.Helper()
	content, err := migratedDB()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.DBPath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// Without KUBEBENCH_ADMIN_PASSWORD the first admin gets a random password,
// written to a file only its owner may read and never logged; there is no
// well-known default any more.
func TestBootstrapGeneratesTheFirstAdminPassword(t *testing.T) {
	cfg := testConfig(t, nil)
	st := openStore(t, cfg)
	var logs strings.Builder
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	if err := bootstrap(cfg, st); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(cfg.DataDir, initialAdminPasswordFile)
	info, err := os.Stat(file)
	if err != nil {
		t.Fatalf("no password file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("password file mode = %v, want 0600", info.Mode().Perm())
	}
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	pw := strings.TrimSuffix(string(content), "\n")
	if err := password.Check(pw); err != nil || len(pw) < 20 {
		t.Fatalf("generated password %q: %v", pw, err)
	}
	admin, err := st.Authenticate("admin", pw)
	if err != nil || admin.Role != store.RoleAdmin || !admin.MustChangePassword {
		t.Fatalf("admin = %+v (err %v)", admin, err)
	}
	if _, err := st.Authenticate("admin", config.LegacyAdminPassword); err == nil {
		t.Fatal("the old well-known password must not work")
	}
	if strings.Contains(logs.String(), pw) || !strings.Contains(logs.String(), file) {
		t.Fatalf("the log must name the file, not the password: %s", logs.String())
	}

	// Another new database gets another password.
	other := testConfig(t, nil)
	if err := bootstrap(other, openStore(t, other)); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(filepath.Join(other.DataDir, initialAdminPasswordFile)); string(again) == string(content) {
		t.Fatal("the generated password must be random")
	}
}

func TestBootstrapForcesChangingAConfiguredPassword(t *testing.T) {
	custom := testConfig(t, map[string]string{"KUBEBENCH_ADMIN_PASSWORD": "chosen-by-the-operator"})
	st := openStore(t, custom)
	if err := bootstrap(custom, st); err != nil {
		t.Fatal(err)
	}
	// A configured password is stored where others may read it (an env
	// file, the chart's Secret), so it must be replaced too.
	if admin, err := st.Authenticate("admin", "chosen-by-the-operator"); err != nil || !admin.MustChangePassword {
		t.Fatalf("a configured password must be changed at first sign-in: %+v (err %v)", admin, err)
	}
	// The configured password wins: nothing is generated.
	if _, err := os.Stat(filepath.Join(custom.DataDir, initialAdminPasswordFile)); !os.IsNotExist(err) {
		t.Fatalf("a configured password must not write the password file: %v", err)
	}
}

// A database that already has users keeps them: no password is generated
// and none is written.
func TestBootstrapLeavesAnExistingAdminAlone(t *testing.T) {
	cfg := testConfig(t, nil)
	st := openStore(t, cfg)
	if _, err := st.CreateUser("admin", "an-existing-password", store.RoleAdmin, false); err != nil {
		t.Fatal(err)
	}
	if err := bootstrap(cfg, st); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, initialAdminPasswordFile)); !os.IsNotExist(err) {
		t.Fatalf("an existing database must not get a password file: %v", err)
	}
	if _, err := st.Authenticate("admin", "an-existing-password"); err != nil {
		t.Fatalf("the existing password must keep working: %v", err)
	}
}

// `kubebench initial-admin-password` prints the generated password, for
// images without a shell (kubectl exec).
func TestPrintInitialAdminPassword(t *testing.T) {
	cfg := testConfig(t, nil)
	var out strings.Builder
	if err := printInitialAdminPassword(cfg, &out); err == nil {
		t.Fatal("a missing file must be an error")
	}
	if err := bootstrap(cfg, openStore(t, cfg)); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(cfg.DataDir, initialAdminPasswordFile))
	if err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := printInitialAdminPassword(cfg, &out); err != nil || out.String() != string(content) {
		t.Fatalf("printed %q (err %v), want %q", out.String(), err, content)
	}
}

func TestBootstrapSeedsOnlyANewDatabase(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "ca.crt"), "CA-DATA")
	kubeconfig := filepath.Join(dir, "config")
	writeTestFile(t, kubeconfig, `apiVersion: v1
kind: Config
clusters:
- name: lab
  cluster: {server: "https://lab:6443", certificate-authority: ca.crt}
contexts:
- name: lab
  context: {cluster: lab, user: lab}
current-context: lab
users:
- name: lab
  user: {token: abc}
`)
	cfg := testConfig(t, map[string]string{"KUBECONFIG": kubeconfig})
	st := openStore(t, cfg)
	if err := bootstrap(cfg, st); err != nil {
		t.Fatal(err)
	}
	cluster, err := st.ClusterByName("lab")
	if err != nil {
		t.Fatal(err)
	}
	// The referenced CA file is embedded, so the stored copy is self-contained.
	kc, err := clientcmd.Load([]byte(cluster.Kubeconfig))
	if err != nil || string(kc.Clusters["lab"].CertificateAuthorityData) != "CA-DATA" || kc.Clusters["lab"].CertificateAuthority != "" {
		t.Fatalf("stored kubeconfig = %s (err %v)", cluster.Kubeconfig, err)
	}

	// Later starts leave the inventory alone: a removed seed stays removed.
	if err := st.DeleteCluster(cluster.ID); err != nil {
		t.Fatal(err)
	}
	if err := bootstrap(cfg, st); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ClusterByName("lab"); err == nil {
		t.Fatal("the seed cluster came back on a later start")
	}
}

// labKubeconfig writes a kubeconfig file of context lab.
func labKubeconfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config")
	writeTestFile(t, path, `apiVersion: v1
kind: Config
clusters:
- name: lab
  cluster: {server: "https://lab:6443"}
contexts:
- name: lab
  context: {cluster: lab, user: lab}
current-context: lab
users:
- name: lab
  user: {token: abc}
`)
	return path
}

func TestBootstrapSeedsKUBECONFIGAsEnvironment(t *testing.T) {
	cfg := testConfig(t, map[string]string{"KUBECONFIG": labKubeconfig(t)})
	st := openStore(t, cfg)

	if err := bootstrap(cfg, st); err != nil {
		t.Fatal(err)
	}

	cluster, err := st.ClusterByName("lab")
	if err != nil || cluster.Origin != store.OriginEnvironment {
		t.Fatalf("seeded cluster = %+v, %v", cluster, err)
	}
}

// captureLog collects what the standard logger writes during the test.
func captureLog(t *testing.T) *strings.Builder {
	t.Helper()
	var out strings.Builder
	flags := log.Flags()
	log.SetOutput(&out)
	log.SetFlags(0)
	t.Cleanup(func() { log.SetOutput(os.Stderr); log.SetFlags(flags) })
	return &out
}

// addLegacy stores a kubeconfig cluster of unknown origin holding content.
func addLegacy(t *testing.T, st *store.Store, content string) store.Cluster {
	t.Helper()
	c := store.Cluster{Name: "legacy", Source: store.SourceKubeconfig, Kubeconfig: content}
	id, err := st.AddCluster(c)
	if err != nil {
		t.Fatal(err)
	}
	c.ID, c.Origin = id, store.OriginUnknown
	return c
}

func TestAdoptSeededKubeconfig(t *testing.T) {
	merged := func(t *testing.T, path string) string {
		content, err := kube.MergeKubeconfigs([]string{path})
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	t.Run("a stored kubeconfig holding the KUBECONFIG content", func(t *testing.T) {
		path := labKubeconfig(t)
		cfg := testConfig(t, map[string]string{"KUBECONFIG": path})
		st := openStore(t, cfg)
		want := addLegacy(t, st, merged(t, path))
		logged := captureLog(t)

		adoptSeededKubeconfig(cfg, st)

		want.Origin = store.OriginEnvironment
		if got, err := st.GetCluster(want.ID); err != nil || *got != want {
			t.Fatalf("cluster = %+v, %v; want %+v", got, err, want)
		}
		if got := logged.String(); got != "[inventory] 1 stored cluster(s) recorded as seeded from KUBECONFIG "+path+"\n" {
			t.Fatalf("log = %q", got)
		}
	})
	t.Run("a stored kubeconfig holding other content", func(t *testing.T) {
		path := labKubeconfig(t)
		cfg := testConfig(t, map[string]string{"KUBECONFIG": path})
		st := openStore(t, cfg)
		want := addLegacy(t, st, merged(t, path)+"\n")
		logged := captureLog(t)

		adoptSeededKubeconfig(cfg, st)

		if got, err := st.GetCluster(want.ID); err != nil || *got != want {
			t.Fatalf("cluster = %+v, %v; want %+v", got, err, want)
		}
		if got := logged.String(); got != "" {
			t.Fatalf("log = %q", got)
		}
	})
	t.Run("no KUBECONFIG", func(t *testing.T) {
		cfg := testConfig(t, nil)
		st := openStore(t, cfg)
		want := addLegacy(t, st, merged(t, labKubeconfig(t)))
		logged := captureLog(t)

		adoptSeededKubeconfig(cfg, st)

		if got, err := st.GetCluster(want.ID); err != nil || *got != want {
			t.Fatalf("cluster = %+v, %v; want %+v", got, err, want)
		}
		if got := logged.String(); got != "" {
			t.Fatalf("log = %q", got)
		}
	})
	t.Run("a KUBECONFIG that is not a kubeconfig", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config")
		writeTestFile(t, path, "{not yaml")
		cfg := testConfig(t, map[string]string{"KUBECONFIG": path})
		st := openStore(t, cfg)
		want := addLegacy(t, st, "{not yaml")
		logged := captureLog(t)

		adoptSeededKubeconfig(cfg, st)

		if got, err := st.GetCluster(want.ID); err != nil || *got != want {
			t.Fatalf("cluster = %+v, %v; want %+v", got, err, want)
		}
		if got := logged.String(); got != "" {
			t.Fatalf("log = %q", got)
		}
	})
	t.Run("the store failing", func(t *testing.T) {
		cfg := testConfig(t, map[string]string{"KUBECONFIG": labKubeconfig(t)})
		st := openStore(t, cfg)
		st.Close()
		logged := captureLog(t)

		adoptSeededKubeconfig(cfg, st)

		if got := logged.String(); got != "[inventory] recording the origin of KUBECONFIG clusters: sql: database is closed\n" {
			t.Fatalf("log = %q", got)
		}
	})
}

// A later start restores the origin of a kubeconfig stored before it was
// recorded (adoptSeededKubeconfig).
func TestBootstrapAdoptsOnALaterStart(t *testing.T) {
	cfg := testConfig(t, map[string]string{"KUBECONFIG": labKubeconfig(t)})
	st := openStore(t, cfg)
	if err := bootstrap(cfg, st); err != nil {
		t.Fatal(err)
	}
	seeded, err := st.ClusterByName("lab")
	if err != nil {
		t.Fatal(err)
	}
	want := addLegacy(t, st, seeded.Kubeconfig)

	if err := bootstrap(cfg, st); err != nil {
		t.Fatal(err)
	}

	want.Origin = store.OriginEnvironment
	if got, err := st.GetCluster(want.ID); err != nil || *got != want {
		t.Fatalf("cluster = %+v, %v; want %+v", got, err, want)
	}
}

// A KUBECONFIG path list is merged the way kubectl merges it: the first
// file that sets the current context wins, and missing files are skipped.
func TestBootstrapSeedsAKubeconfigList(t *testing.T) {
	dir := t.TempDir()
	kubeconfig := func(name string, current bool) string {
		path := filepath.Join(dir, name)
		content := `apiVersion: v1
kind: Config
clusters:
- name: ` + name + `
  cluster: {server: "https://` + name + `:6443"}
contexts:
- name: ` + name + `
  context: {cluster: ` + name + `, user: ` + name + `}
users:
- name: ` + name + `
  user: {token: abc}
`
		if current {
			content += "current-context: " + name + "\n"
		}
		writeTestFile(t, path, content)
		return path
	}
	list := strings.Join([]string{
		filepath.Join(dir, "missing"), kubeconfig("dev", false), kubeconfig("prod", true),
	}, string(filepath.ListSeparator))
	cfg := testConfig(t, map[string]string{"KUBECONFIG": list})
	st := openStore(t, cfg)
	if err := bootstrap(cfg, st); err != nil {
		t.Fatal(err)
	}
	cluster, err := st.ClusterByName("prod")
	if err != nil {
		t.Fatalf("the list was not seeded: %v", err)
	}
	kc, err := clientcmd.Load([]byte(cluster.Kubeconfig))
	if err != nil || kc.CurrentContext != "prod" || len(kc.Contexts) != 2 {
		t.Fatalf("stored kubeconfig = %s (err %v)", cluster.Kubeconfig, err)
	}
}

// KUBEBENCH_ADMIN_PASSWORD is used, and so checked, for a new database
// only: a value that breaks the policy stops the first start as a
// configuration error and creates no admin.
func TestBootstrapChecksTheAdminPassword(t *testing.T) {
	for _, bad := range []string{"short", strings.Repeat("x", 73)} {
		cfg := testConfig(t, map[string]string{"KUBEBENCH_ADMIN_PASSWORD": bad})
		st := openStore(t, cfg)
		var cerr *configError
		if err := bootstrap(cfg, st); !errors.As(err, &cerr) || cerr.key != "KUBEBENCH_ADMIN_PASSWORD" {
			t.Fatalf("bootstrap with a %d-byte password = %v", len(bad), err)
		}
		if n, err := st.CountUsers(); err != nil || n != 0 {
			t.Fatalf("users = %d (err %v), want none", n, err)
		}
	}
	// An existing database ignores the variable, so an old value cannot stop it.
	cfg := testConfig(t, map[string]string{"KUBEBENCH_ADMIN_PASSWORD": "short"})
	st := openStore(t, cfg)
	if _, err := st.CreateUser("admin", "an-existing-password", store.RoleAdmin, false); err != nil {
		t.Fatal(err)
	}
	if err := bootstrap(cfg, st); err != nil {
		t.Fatalf("a database with users must start: %v", err)
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHealthcheck(t *testing.T) {
	healthy := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" || !healthy {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))

	cfg := &config.Config{ListenAddr: ":" + port}
	if code := healthcheck(cfg); code != 0 {
		t.Fatalf("healthy server: exit %d", code)
	}
	healthy = false
	if code := healthcheck(cfg); code != 1 {
		t.Fatalf("unhealthy server: exit %d", code)
	}
	srv.Close()
	if code := healthcheck(cfg); code != 1 {
		t.Fatalf("stopped server: exit %d", code)
	}
}

func TestHealthURL(t *testing.T) {
	for addr, want := range map[string]string{
		":9876":          "http://127.0.0.1:9876/healthz",
		"0.0.0.0:9876":   "http://127.0.0.1:9876/healthz",
		"[::]:9876":      "http://127.0.0.1:9876/healthz",
		"10.0.0.5:9876":  "http://10.0.0.5:9876/healthz",
		"localhost:8080": "http://localhost:8080/healthz",
	} {
		if got := healthURL(&config.Config{ListenAddr: addr}); got != want {
			t.Errorf("healthURL(%q) = %q, want %q", addr, got, want)
		}
	}
	tlsCfg := &config.Config{ListenAddr: ":9443", TLSCert: "c", TLSKey: "k"}
	if got := healthURL(tlsCfg); got != "https://127.0.0.1:9443/healthz" {
		t.Errorf("TLS healthURL = %q", got)
	}
}

// A certificate that cannot be loaded is reported as a configuration
// error (exit status 2) before the database or any directory is created.
func TestServeChecksTheTLSFilesFirst(t *testing.T) {
	dir := t.TempDir()
	cfg := testConfig(t, map[string]string{
		"KUBEBENCH_DB":       filepath.Join(dir, "data", "kubebench.db"),
		"KUBEBENCH_TLS_CERT": filepath.Join(dir, "missing.crt"),
		"KUBEBENCH_TLS_KEY":  filepath.Join(dir, "missing.key"),
	})
	err := serve(cfg)
	var cerr *configError
	if !errors.As(err, &cerr) || cerr.key != "KUBEBENCH_TLS_CERT/KUBEBENCH_TLS_KEY" {
		t.Fatalf("serve = %v, want a configuration error", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "data")); !os.IsNotExist(err) {
		t.Fatalf("serve created the data directory before checking the certificate: %v", err)
	}
}
