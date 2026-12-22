package main

import (
	"crypto/rand"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	"k8s.io/client-go/tools/clientcmd"

	"kubebench/internal/config"
	"kubebench/internal/kube"
	"kubebench/internal/password"
	"kubebench/internal/store"
)

// prepareDirs creates the database and data directories. The plugins
// directory is created when possible; it may also be a read-only mount.
func prepareDirs(cfg *config.Config) error {
	for _, dir := range []string{filepath.Dir(cfg.DBPath), cfg.DataDir} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
	}
	if err := os.MkdirAll(cfg.PluginsDir, 0o750); err != nil {
		log.Printf("[plugins] %s: %v", cfg.PluginsDir, err)
	}
	return nil
}

// initialAdminPasswordFile, in the data directory, holds the password
// generated for the first admin when KUBEBENCH_ADMIN_PASSWORD is unset.
const initialAdminPasswordFile = "initial-admin-password"

// writeSecretFile replaces path with content, readable by its owner only.
// The content goes to a new 0600 file first, so a reader never sees a
// partial file and an older file's mode does not carry over.
func writeSecretFile(path, content string) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // a no-op once renamed
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// printInitialAdminPassword writes the generated first admin password to
// out (`kubebench initial-admin-password`): the image has no shell to read
// the file with. Once the admin has changed it, the file is stale.
func printInitialAdminPassword(cfg *config.Config, out io.Writer) error {
	content, err := os.ReadFile(filepath.Join(cfg.DataDir, initialAdminPasswordFile))
	if err != nil {
		return err
	}
	_, err = out.Write(content)
	return err
}

// configError is a configuration problem found after config.Load: a
// setting that only matters for a new database. main reports it like
// config.Load's errors, with exit status 2.
type configError struct{ key, msg string }

func (e *configError) Error() string { return e.key + ": " + e.msg }

// bootstrap fills a new database: the first admin, then the inventory
// seeded from the in-cluster service account and KUBECONFIG. A database
// that already has users is left alone, so a removed seed cluster stays
// removed. On later starts only the origin of kubeconfigs stored before it
// was recorded is restored (adoptSeededKubeconfig).
func bootstrap(cfg *config.Config, st *store.Store) error {
	n, err := st.CountUsers()
	if err != nil {
		return err
	}
	if n > 0 {
		adoptSeededKubeconfig(cfg, st)
		return nil
	}
	// KUBEBENCH_ADMIN_PASSWORD is read for a new database only, so it is
	// checked here: a chosen password must meet the policy. Without one a
	// random password is generated and written to a file in the data
	// directory that only the server's user may read; it is never logged.
	pw, file := cfg.AdminPassword, ""
	if pw != "" {
		if err := password.Check(pw); err != nil {
			return &configError{key: "KUBEBENCH_ADMIN_PASSWORD", msg: err.Error()}
		}
	} else {
		pw = rand.Text()
		file = filepath.Join(cfg.DataDir, initialAdminPasswordFile)
		if err := writeSecretFile(file, pw+"\n"); err != nil {
			return fmt.Errorf("write the initial admin password: %w", err)
		}
	}
	// The password must be replaced at the first sign-in, also when it was
	// configured: a configured one stays in the environment, an env file or
	// a Kubernetes Secret (the chart's), readable by others, e.g. by anyone
	// who may read that Secret through KubeBench itself, and a generated one
	// stays in its file (§3.5: every password someone else knows).
	if _, err := st.CreateUser("admin", pw, store.RoleAdmin, true); err != nil {
		if file != "" {
			_ = os.Remove(file)
		}
		return fmt.Errorf("create the initial admin: %w", err)
	}
	if file != "" {
		log.Printf(`[auth] created user "admin" with a generated password, stored in %s; it must be changed at first sign-in`, file)
	} else {
		log.Printf(`[auth] created user "admin" with KUBEBENCH_ADMIN_PASSWORD; it must be changed at first sign-in`)
	}

	if cfg.InCluster {
		seedCluster(st, store.Cluster{Name: "in-cluster", Source: store.SourceInCluster}, "the in-cluster service account")
	}
	if cfg.Kubeconfig != "" {
		seedKubeconfig(st, cfg.Kubeconfig)
	}
	return nil
}

// seedKubeconfig registers the KUBECONFIG files, merged as kubectl merges
// them and named after the current context. Problems are logged: the
// inventory can still be filled in the UI.
func seedKubeconfig(st *store.Store, pathList string) {
	content, err := kube.MergeKubeconfigs(filepath.SplitList(pathList))
	if err != nil {
		log.Printf("[inventory] KUBECONFIG %s: %v", pathList, err)
		return
	}
	name := "kubeconfig"
	if kc, err := clientcmd.Load(content); err == nil && kc.CurrentContext != "" {
		name = kc.CurrentContext
	}
	seedCluster(st, store.Cluster{
		Name: name, Source: store.SourceKubeconfig, Origin: store.OriginEnvironment, Kubeconfig: string(content),
	}, pathList)
}

// adoptSeededKubeconfig records the KUBECONFIG files as the origin of the
// stored kubeconfigs of unknown origin (from before v0.9) whose content is
// exactly what seeding them would store now: such a cluster holds nothing
// but the server's own files. Problems are logged; the clusters then stay
// of unknown origin, which is treated like a pasted kubeconfig.
func adoptSeededKubeconfig(cfg *config.Config, st *store.Store) {
	if cfg.Kubeconfig == "" {
		return
	}
	content, err := kube.MergeKubeconfigs(filepath.SplitList(cfg.Kubeconfig))
	if err != nil {
		return // reported when the inventory was seeded; nothing to compare with
	}
	n, err := st.AdoptEnvironmentKubeconfig(string(content))
	if err != nil {
		log.Printf("[inventory] recording the origin of KUBECONFIG clusters: %v", err)
		return
	}
	if n > 0 {
		log.Printf("[inventory] %d stored cluster(s) recorded as seeded from KUBECONFIG %s", n, cfg.Kubeconfig)
	}
}

func seedCluster(st *store.Store, c store.Cluster, from string) {
	if _, err := st.AddCluster(c); err != nil {
		log.Printf("[inventory] cannot add %q from %s: %v", c.Name, from, err)
		return
	}
	log.Printf("[inventory] added cluster %q from %s", c.Name, from)
}
