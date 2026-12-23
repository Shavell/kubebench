package storage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	corev1 "k8s.io/api/core/v1"
	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stesting "k8s.io/client-go/testing"

	"kubebench/internal/plugin"
)

func partialEnv(t *testing.T, forbid ...string) *env {
	t.Helper()
	e := newEnv(t, envOptions{},
		class("standard", "rancher.io/local-path", false, true),
		volume("pv-1", "standard", "10Gi", corev1.VolumeBound),
		claim("a", "one", "standard", "4Gi", corev1.ClaimBound),
		&storagev1.CSIDriver{ObjectMeta: metav1.ObjectMeta{Name: "hostpath.csi.k8s.io"}},
	)
	for _, resource := range forbid {
		denied := apierrors.NewForbidden(schema.GroupResource{Resource: resource}, "", errors.New("denied"))
		e.cs.PrependReactor("list", resource, func(k8stesting.Action) (bool, runtime.Object, error) { return true, nil, denied })
	}
	return e
}

// overviewJSON is the overview as the browser sees it.
func overviewJSON(t *testing.T, e *env) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(expect(t, e.do(http.MethodGet, "/overview", nil), http.StatusOK, ""), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// sections lists the sections the overview reports as failed.
func sections(t *testing.T, out map[string]any) []string {
	t.Helper()
	list, ok := out["errors"].([]any)
	if !ok {
		t.Fatalf("errors = %v, want a list", out["errors"])
	}
	var names []string
	for _, item := range list {
		e := item.(map[string]any)
		if e["error"] == "" || e["errorReason"] != "kubernetes.forbidden" {
			t.Errorf("section error = %v", e)
		}
		names = append(names, e["section"].(string))
	}
	return names
}

// A list the credential may not read leaves what depends on it unknown
// (null, never 0) and says why; the rest of the overview is still served.
func TestOverviewWithAForbiddenList(t *testing.T) {
	const gi = float64(1 << 30)
	t.Run("claims", func(t *testing.T) {
		out := overviewJSON(t, partialEnv(t, "persistentvolumeclaims"))
		if got := sections(t, out); len(got) != 1 || got[0] != "pvcs" {
			t.Fatalf("errors = %v", got)
		}
		if out["pvcs"] != nil {
			t.Errorf("pvcs = %v, want null", out["pvcs"])
		}
		capacity := out["capacity"].(map[string]any)
		if capacity["requestedBytes"] != nil || capacity["provisionedBytes"] != 10*gi {
			t.Errorf("capacity = %v", capacity)
		}
		cls := out["classes"].([]any)[0].(map[string]any)
		if cls["pvcs"] != nil || cls["requestedBytes"] != nil || cls["pvs"] != float64(1) {
			t.Errorf("class = %v", cls)
		}
		if out["pvs"].(map[string]any)["total"] != float64(1) || out["csiDrivers"] != float64(1) {
			t.Errorf("overview = %v", out)
		}
	})
	t.Run("volumes", func(t *testing.T) {
		out := overviewJSON(t, partialEnv(t, "persistentvolumes"))
		if got := sections(t, out); len(got) != 1 || got[0] != "pvs" {
			t.Fatalf("errors = %v", got)
		}
		capacity := out["capacity"].(map[string]any)
		if out["pvs"] != nil || capacity["provisionedBytes"] != nil || capacity["availableBytes"] != nil || capacity["requestedBytes"] != 4*gi {
			t.Errorf("pvs = %v, capacity = %v", out["pvs"], capacity)
		}
		if cls := out["classes"].([]any)[0].(map[string]any); cls["pvs"] != nil || cls["pvcs"] != float64(1) {
			t.Errorf("class = %v", cls)
		}
	})
	t.Run("classes", func(t *testing.T) {
		out := overviewJSON(t, partialEnv(t, "storageclasses"))
		if got := sections(t, out); len(got) != 1 || got[0] != "classes" {
			t.Fatalf("errors = %v", got)
		}
		if out["classes"] != nil || out["pvcs"].(map[string]any)["total"] != float64(1) {
			t.Errorf("overview = %v", out)
		}
	})
	t.Run("CSI drivers", func(t *testing.T) {
		out := overviewJSON(t, partialEnv(t, "csidrivers"))
		if got := sections(t, out); len(got) != 1 || got[0] != "csiDrivers" {
			t.Fatalf("errors = %v", got)
		}
		if out["csiDrivers"] != nil {
			t.Errorf("csiDrivers = %v, want null", out["csiDrivers"])
		}
	})
	t.Run("nothing failed", func(t *testing.T) {
		out := overviewJSON(t, partialEnv(t))
		if got := sections(t, out); len(got) != 0 {
			t.Fatalf("errors = %v", got)
		}
	})
}

// The overview fails as a whole only when nothing could be read, or when
// the request itself ended.
func TestOverviewFailsWhenNothingCanBeRead(t *testing.T) {
	e := partialEnv(t, "storageclasses", "persistentvolumeclaims", "persistentvolumes", "csidrivers")
	expect(t, e.do(http.MethodGet, "/overview", nil), http.StatusForbidden, plugin.CodeKubernetes)

	e = partialEnv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/overview", nil).WithContext(ctx))
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want 504; body %s", rec.Code, rec.Body)
	}
}
