package helm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chartutil"
	kubefake "helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
	helmtime "helm.sh/helm/v3/pkg/time"

	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

// failingDeployed is release storage whose queries for deployed revisions
// fail, as when the API server cannot be read.
type failingDeployed struct{ *driver.Memory }

var errStorage = errors.New("storage unavailable")

func (d failingDeployed) Query(labels map[string]string) ([]*release.Release, error) {
	if labels["status"] == release.StatusDeployed.String() {
		return nil, errStorage
	}
	return d.Memory.Query(labels)
}

func testConfig(d driver.Driver) *action.Configuration {
	return &action.Configuration{
		Releases:     storage.Init(d),
		KubeClient:   &kubefake.PrintingKubeClient{Out: io.Discard},
		Capabilities: chartutil.DefaultCapabilities,
		Log:          func(string, ...any) {},
	}
}

// storeRevisions stores revisions of release "web" in namespace shop with
// the given statuses, revision 1 first; revision n renders greeting "v<n>".
func storeRevisions(t *testing.T, cfg *action.Configuration, statuses ...release.Status) {
	t.Helper()
	for i, status := range statuses {
		rev := i + 1
		ch := testChart("demo", "0.1."+string(rune('0'+rev)))
		rel := &release.Release{
			Name: "web", Namespace: "shop", Version: rev, Chart: ch,
			Config:   map[string]any{"greeting": "v" + string(rune('0'+rev))},
			Manifest: "kind: ConfigMap\ndata:\n  greeting: v" + string(rune('0'+rev)) + "\n",
			Info: &release.Info{
				Status: status, Description: "test",
				FirstDeployed: helmtime.Time{Time: time.Now()}, LastDeployed: helmtime.Time{Time: time.Now()},
			},
		}
		if err := cfg.Releases.Create(rel); err != nil {
			t.Fatal(err)
		}
	}
}

func dryRunUpgrade(t *testing.T, cfg *action.Configuration) (*UpgradeResult, error) {
	t.Helper()
	return upgrade(context.Background(), cfg, "shop", "web", UpgradeRequest{Values: "greeting: next\n", DryRun: true}, nil)
}

// After a failed upgrade, Helm upgrades from the last deployed revision, so
// the preview compares with that one, not with the failed revision.
func TestUpgradePreviewComparesWithTheDeployedRevision(t *testing.T) {
	for _, tc := range []struct {
		name       string
		statuses   []release.Status
		baseRev    int
		baseStatus string
	}{
		{"deployed latest", []release.Status{release.StatusSuperseded, release.StatusDeployed}, 2, "deployed"},
		{"failed after deployed", []release.Status{release.StatusDeployed, release.StatusFailed}, 1, "deployed"},
		{"failed twice after deployed", []release.Status{release.StatusSuperseded, release.StatusDeployed, release.StatusFailed, release.StatusFailed}, 2, "deployed"},
		{"only failed", []release.Status{release.StatusFailed}, 1, "failed"},
		{"failed after superseded", []release.Status{release.StatusSuperseded, release.StatusFailed}, 2, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig(driver.NewMemory())
			storeRevisions(t, cfg, tc.statuses...)
			res, err := dryRunUpgrade(t, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if res.BaseRevision != tc.baseRev || res.BaseStatus != tc.baseStatus {
				t.Fatalf("base = revision %d (%s), want %d (%s)", res.BaseRevision, res.BaseStatus, tc.baseRev, tc.baseStatus)
			}
			want := "greeting: v" + string(rune('0'+tc.baseRev))
			contains(t, "current manifest", res.CurrentManifest, want)
			// A values-only upgrade keeps the base revision's chart.
			if wantVersion := "0.1." + string(rune('0'+tc.baseRev)); res.Release.ChartVersion != wantVersion {
				t.Fatalf("values-only upgrade uses chart %s, want %s", res.Release.ChartVersion, wantVersion)
			}
		})
	}
}

// An upgrade while another operation is pending is refused with 409 and a
// hint how to recover.
func TestUpgradeWhilePending(t *testing.T) {
	for _, status := range []release.Status{release.StatusPendingUpgrade, release.StatusPendingInstall, release.StatusPendingRollback} {
		cfg := testConfig(driver.NewMemory())
		storeRevisions(t, cfg, release.StatusDeployed, status)
		_, err := dryRunUpgrade(t, cfg)
		if rc, _, _ := reason.Of(err); rc != reasonOperationPending {
			t.Fatalf("%s: upgrade error = %v, want %s", status, err, reasonOperationPending)
		}
		rec := httptest.NewRecorder()
		writeError(rec, err)
		if rec.Code != http.StatusConflict {
			t.Fatalf("%s: status %d, want 409", status, rec.Code)
		}
	}
}

// Helm's own refusal of a concurrent operation is a 409 as well.
func TestHelmPendingErrorIsConflict(t *testing.T) {
	rec := httptest.NewRecorder()
	writeError(rec, errors.New("another operation (install/upgrade/rollback) is in progress"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status %d, want 409", rec.Code)
	}
	fails(t, rec, http.StatusConflict, plugin.CodeConflict)
}

// A failure to read the deployed revision is reported, not replaced by
// another base.
func TestUpgradeBaseStorageError(t *testing.T) {
	cfg := testConfig(failingDeployed{driver.NewMemory()})
	storeRevisions(t, cfg, release.StatusDeployed, release.StatusFailed)
	if _, err := dryRunUpgrade(t, cfg); !errors.Is(err, errStorage) {
		t.Fatalf("upgrade error = %v, want the storage error", err)
	}
}
