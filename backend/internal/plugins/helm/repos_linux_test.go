package helm

import (
	"os"
	"syscall"
	"testing"
)

// A write of repositories.yaml that fails half-way (here: the process may
// not write more than a few bytes per file, as on a full disk) keeps the
// repositories, and their credentials, as they were.
func TestRepoFileSurvivesFailedWrite(t *testing.T) {
	h := newHarness(t)
	cr := newChartRepo(t, testChart("demo", "0.1.0"))
	for _, name := range []string{"first", "second"} {
		ok[Repo](t, h.do("POST", "/repos", RepoInput{Name: name, URL: cr.URL, Username: repoUser, Password: repoPassword}))
	}
	path := h.p.env.settings.RepositoryConfig
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var old syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &old); err != nil {
		t.Skip(err)
	}
	limit := syscall.Rlimit{Cur: 16, Max: old.Max}
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &limit); err != nil {
		t.Skip(err)
	}
	err = h.p.env.removeRepo("first")
	if rerr := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &old); rerr != nil {
		t.Fatal(rerr)
	}
	if err == nil {
		t.Fatal("removing a repository succeeded although its file could not be written")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("repositories.yaml changed by a failed write:\n%s\nwant:\n%s", after, before)
	}
	if !h.p.env.hasRepo("first") || !h.p.env.hasRepo("second") {
		t.Fatal("a failed write lost repositories")
	}

	// Once writes work again, the removal goes through.
	if err := h.p.env.removeRepo("first"); err != nil {
		t.Fatal(err)
	}
	if h.p.env.hasRepo("first") || !h.p.env.hasRepo("second") {
		t.Fatal("removal after a failed write")
	}
}
