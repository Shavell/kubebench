package helm

import (
	"flag"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

// failedWriteChild marks the test binary that TestRepoFileSurvivesFailedWrite
// runs itself in.
const failedWriteChild = "KUBEBENCH_TEST_FAILED_WRITE_CHILD"

// A write of repositories.yaml that fails half-way (here: the process may
// not write more than a few bytes per file, as on a full disk) keeps the
// repositories, and their credentials, as they were.
//
// The file size limit applies to the whole process, also to the test log
// that `go test` keeps for its cache: a flush of that log during the test
// would fail the package. With a test log the test runs in a child process
// without one.
func TestRepoFileSurvivesFailedWrite(t *testing.T) {
	if f := flag.Lookup("test.testlogfile"); f != nil && f.Value.String() != "" && os.Getenv(failedWriteChild) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRepoFileSurvivesFailedWrite$", "-test.count=1")
		cmd.Env = append(os.Environ(), failedWriteChild+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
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
