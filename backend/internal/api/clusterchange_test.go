package api

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"kubebench/internal/kube"
	"kubebench/internal/store"
)

// raceClusterEdit makes the manager see an admin's edit of the test
// cluster saved after a request read the record and before the manager
// reads it again: before the manager's next reads, times of them (0 =
// every one), edit runs.
func raceClusterEdit(e *testEnv, times int32, edit func()) {
	var n atomic.Int32
	e.srv.manager = kube.NewManagerWith(func(id int64) (*store.Cluster, error) {
		if k := n.Add(1); times == 0 || k <= times {
			edit()
		}
		return e.store.GetCluster(id)
	}, func(c store.Cluster) (*kube.Runtime, error) {
		return kube.NewRuntimeForTest(c, e.cs, e.dyn), nil
	})
}

// renameEnvironment changes the test cluster's record (as an admin's save does).
func renameEnvironment(e *testEnv) func() {
	var k atomic.Int32
	return func() {
		env := fmt.Sprintf("env-%d", k.Add(1))
		if err := e.store.UpdateCluster(e.cluster, store.ClusterUpdate{Environment: &env}); err != nil {
			e.t.Fatal(err)
		}
	}
}

// A request that read the cluster just before an admin saved it is
// retried with the new record instead of failing as "cluster down".
func TestClusterEditDuringRequestIsRetried(t *testing.T) {
	e := newTestEnv(t, nil)
	raceClusterEdit(e, 1, renameEnvironment(e))
	expect(t, e.do("GET", "/api/pods?ns=default", "alice", nil), http.StatusOK, "")

	raceClusterEdit(e, 1, renameEnvironment(e))
	rec := e.do("GET", "/api/info", "alice", nil)
	expect(t, rec, http.StatusOK, "")
	info := decode[infoView](t, rec)
	if info.ClusterError != "" || info.Cluster == nil || info.Cluster.Environment != "env-1" {
		t.Fatalf("info = %+v", info)
	}

	raceClusterEdit(e, 1, renameEnvironment(e))
	expect(t, e.do("POST", fmt.Sprintf("/api/clusters/activate?id=%d", e.cluster), "alice", nil), http.StatusOK, "")

	raceClusterEdit(e, 1, renameEnvironment(e))
	rec = e.do("GET", "/api/plugins", "alice", nil)
	expect(t, rec, http.StatusOK, "")
	catalog := decode[pluginCatalog](t, rec)
	for _, p := range catalog.Plugins {
		if p.Status.ReasonCode == "cluster.unavailable" {
			t.Fatalf("plugin %s: %+v", p.ID, p.Status)
		}
	}
}

// The retry reads the record and the caller's role again: an assignment
// removed meanwhile refuses the request.
func TestClusterEditRevokingAccessDuringRequest(t *testing.T) {
	e := newTestEnv(t, nil)
	edit := renameEnvironment(e)
	revoke := func() {
		edit()
		if err := e.store.SetAssignments(e.users["alice"], nil); err != nil {
			t.Fatal(err)
		}
	}
	raceClusterEdit(e, 1, revoke)
	rec := e.do("GET", "/api/pods?ns=default", "alice", nil)
	expect(t, rec, http.StatusConflict, "no_cluster")
	if got := errorBody(t, rec).Reason; got != "cluster.access_revoked" {
		t.Fatalf("reason = %s", got)
	}

	if err := e.store.SetAssignments(e.users["alice"], []store.Assignment{{ClusterID: e.cluster, Role: store.ClusterRoleOperator}}); err != nil {
		t.Fatal(err)
	}
	raceClusterEdit(e, 1, revoke)
	expect(t, e.do("POST", fmt.Sprintf("/api/clusters/activate?id=%d", e.cluster), "alice", nil), http.StatusForbidden, "forbidden")
}

// A cluster that keeps changing is a conflict to retry, not an outage.
func TestClusterEditedAgainDuringRetry(t *testing.T) {
	e := newTestEnv(t, nil)
	raceClusterEdit(e, 0, renameEnvironment(e))
	rec := e.do("GET", "/api/pods?ns=default", "alice", nil)
	expect(t, rec, http.StatusConflict, "conflict")
	if got := errorBody(t, rec).Reason; got != "cluster.updated" {
		t.Fatalf("reason = %s", got)
	}
	rec = e.do("POST", fmt.Sprintf("/api/clusters/activate?id=%d", e.cluster), "alice", nil)
	expect(t, rec, http.StatusConflict, "conflict")
}
