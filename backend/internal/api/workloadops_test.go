package api

import (
	"context"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"kubebench/internal/kube"
	"kubebench/internal/kube/kubetest"
	"kubebench/internal/plugin"
	"kubebench/internal/reason"
)

// addRollout adds Deployment "api" at revision 2 with the ReplicaSets of
// revisions 1 and 2.
func (e *testEnv) addRollout() {
	e.t.Helper()
	yes := true
	labels := map[string]string{"app": "api"}
	rs := func(rev, image string) *appsv1.ReplicaSet {
		return &appsv1.ReplicaSet{
			ObjectMeta: metav1.ObjectMeta{
				Name: "api-" + rev, Namespace: "default", Labels: labels,
				Annotations:     map[string]string{"deployment.kubernetes.io/revision": rev},
				OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment", Name: "api", UID: "api-uid", Controller: &yes}},
			},
			Spec: appsv1.ReplicaSetSpec{Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "api", Image: image}}},
			}},
		}
	}
	e.add(
		&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name: "api", Namespace: "default", UID: "api-uid",
				Annotations: map[string]string{"deployment.kubernetes.io/revision": "2"},
			},
			Spec: appsv1.DeploymentSpec{
				Selector: &metav1.LabelSelector{MatchLabels: labels},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{Labels: labels},
					Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "api", Image: "api:2"}}},
				},
			},
		},
		rs("1", "api:1"), rs("2", "api:2"),
	)
}

func (e *testEnv) deployment(name string) *appsv1.Deployment {
	e.t.Helper()
	d, err := e.cs.AppsV1().Deployments("default").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		e.t.Fatal(err)
	}
	return d
}

func TestRolloutThroughTheAPI(t *testing.T) {
	e := newTestEnv(t, nil)
	e.addRollout()

	history := decode[kube.RolloutHistory](t, e.do(http.MethodGet, "/api/deployments/history?ns=default&name=api", "bob", nil))
	if history.CurrentRevision != 2 || len(history.Revisions) != 2 || !history.Revisions[0].Current {
		t.Fatalf("history = %+v", history)
	}
	expect(t, e.do(http.MethodGet, "/api/deployments/history?ns=default", "bob", nil), http.StatusBadRequest, plugin.CodeBadRequest)

	expect(t, e.do(http.MethodPost, "/api/deployments/rollback?ns=default&name=api&revision=2", "alice", nil), http.StatusConflict, plugin.CodeConflict)
	if row := e.lastAudit(); row.Status != http.StatusConflict || !strings.HasPrefix(row.Detail, "conflict: ") {
		t.Fatalf("a refused rollback is audited with the reason: %+v", row)
	}
	expect(t, e.do(http.MethodPost, "/api/deployments/rollback?ns=default&name=api&revision=5", "alice", nil), http.StatusNotFound, plugin.CodeNotFound)
	for _, rev := range []string{"", "0", "two"} {
		expect(t, e.do(http.MethodPost, "/api/deployments/rollback?ns=default&name=api&revision="+rev, "alice", nil), http.StatusBadRequest, plugin.CodeBadRequest)
	}

	// Paused Deployments are not rolled back.
	expect(t, e.do(http.MethodPost, "/api/deployments/pause?ns=default&name=api", "alice", nil), http.StatusOK, "")
	expectAudit(t, e, "POST /api/deployments/pause", "deployment/default/api", http.StatusOK, "")
	if !e.deployment("api").Spec.Paused {
		t.Fatal("pause is the default")
	}
	deployments := decode[[]kube.DeploymentInfo](t, e.do(http.MethodGet, "/api/deployments?ns=default", "bob", nil))
	for _, d := range deployments {
		if d.Name == "api" && !d.Paused {
			t.Fatalf("the list reports the pause: %+v", d)
		}
	}
	expect(t, e.do(http.MethodPost, "/api/deployments/rollback?ns=default&name=api&revision=1", "alice", nil), http.StatusConflict, plugin.CodeConflict)
	expect(t, e.do(http.MethodPost, "/api/deployments/pause?ns=default&name=api&paused=false", "alice", nil), http.StatusOK, "")

	expect(t, e.do(http.MethodPost, "/api/deployments/rollback?ns=default&name=api&revision=1", "alice", nil), http.StatusOK, "")
	expectAudit(t, e, "POST /api/deployments/rollback", "deployment/default/api", http.StatusOK, `{"revision":"1"}`)
	if img := e.deployment("api").Spec.Template.Spec.Containers[0].Image; img != "api:1" {
		t.Fatalf("image after rollback = %s", img)
	}
}

// latestAudit is the newest audit row of action, read as an admin.
func (e *testEnv) latestAudit(action string) auditView {
	e.t.Helper()
	page := decode[auditPage](e.t, e.do(http.MethodGet, "/api/audit?limit=1&action="+url.QueryEscape(action), "admin", nil))
	if len(page.Items) != 1 {
		e.t.Fatalf("no audit row for %s", action)
	}
	row := page.Items[0]
	if row.ID < 1 || !rfc3339.MatchString(row.TS) {
		e.t.Fatalf("audit row id and time = %d %q", row.ID, row.TS)
	}
	row.ID, row.TS = 0, ""
	return row
}

var rfc3339 = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?Z$`)

// restartedAt is a restartedAt stamp: the time of the restart.
var restartedAt = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(Z|[+-]\d\d:\d\d)$`)

func TestRestartRoute(t *testing.T) {
	t.Run("200: a StatefulSet", func(t *testing.T) {
		e := newTestEnv(t, nil)
		e.add(&appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: "default"}})

		rec := e.do(http.MethodPost, "/api/workloads/restart?kind=StatefulSet&ns=default&name=db", "alice", nil)

		expect(t, rec, http.StatusOK, "")
		s, err := e.cs.AppsV1().StatefulSets("default").Get(context.Background(), "db", metav1.GetOptions{})
		if err != nil || !restartedAt.MatchString(s.Spec.Template.Annotations["kubectl.kubernetes.io/restartedAt"]) {
			t.Fatalf("restartedAt = %v, %v", s.Spec.Template.Annotations, err)
		}
		want := auditView{User: "alice", Cluster: "test", Action: "POST /api/workloads/restart", Target: "statefulset/default/db", Status: http.StatusOK}
		if row := e.latestAudit(want.Action); row != want {
			t.Fatalf("audit row = %+v, want %+v", row, want)
		}
	})
	t.Run("200: the Deployment route", func(t *testing.T) {
		e := newTestEnv(t, nil)

		rec := e.do(http.MethodPost, "/api/deployments/restart?ns=default&name=web", "alice", nil)

		expect(t, rec, http.StatusOK, "")
		if a := e.deployment("web").Spec.Template.Annotations; !restartedAt.MatchString(a["kubectl.kubernetes.io/restartedAt"]) {
			t.Fatalf("restartedAt = %v", a)
		}
	})
	t.Run("400: a kind it cannot restart", func(t *testing.T) {
		e := newTestEnv(t, nil)

		rec := e.do(http.MethodPost, "/api/workloads/restart?kind=ReplicaSet&ns=default&name=db", "alice", nil)

		expect(t, rec, http.StatusBadRequest, plugin.CodeBadRequest)
		want := plugin.ErrorBody{Error: `only a Deployment, StatefulSet or DaemonSet can be restarted, not "ReplicaSet"`, Code: plugin.CodeBadRequest,
			Reason: "workload.restart_kind", Params: reason.Params{"kind": "ReplicaSet"}}
		if body := decode[plugin.ErrorBody](t, rec); !reflect.DeepEqual(body, want) {
			t.Fatalf("body = %+v, want %+v", body, want)
		}
		if m := e.mutations(); len(m) != 0 {
			t.Fatalf("mutations = %v", m)
		}
	})
}

func TestScaleParams(t *testing.T) {
	missing := func(fields string) error {
		return &apiError{status: http.StatusBadRequest, code: plugin.CodeBadRequest, reason: reasonRequiredParams, params: reason.Params{"fields": fields}}
	}
	badReplicas := &apiError{status: http.StatusBadRequest, code: plugin.CodeBadRequest, reason: reason.FieldMin, params: reason.Params{"field": "replicas", "min": 0}}
	for _, tc := range []struct {
		name, query    string
		ns, objectName string
		replicas       int32
		err            error
	}{
		{"a workload by kind", "kind=StatefulSet&ns=shop&name=db&replicas=3", "shop", "db", 3, nil},
		{"a workload by kind without a namespace", "kind=StatefulSet&name=db&replicas=3", "", "", 0, missing("ns, name")},
		{"a workload by kind without a name", "kind=StatefulSet&ns=shop&replicas=3", "", "", 0, missing("ns, name")},
		{"a kind by apiVersion without a namespace", "apiVersion=example.com/v1&kind=Pool&name=edge&replicas=3", "", "edge", 3, nil},
		{"a kind by apiVersion without a name", "apiVersion=example.com/v1&kind=Pool&ns=shop&replicas=3", "", "", 0, missing("name")},
		{"zero replicas", "kind=StatefulSet&ns=shop&name=db&replicas=0", "shop", "db", 0, nil},
		{"the most replicas", "kind=StatefulSet&ns=shop&name=db&replicas=2147483647", "shop", "db", 2147483647, nil},
		{"one more than the most replicas", "kind=StatefulSet&ns=shop&name=db&replicas=2147483648", "", "", 0, badReplicas},
		{"negative replicas", "kind=StatefulSet&ns=shop&name=db&replicas=-1", "", "", 0, badReplicas},
		{"replicas that are not a number", "kind=StatefulSet&ns=shop&name=db&replicas=many", "", "", 0, badReplicas},
		{"no replicas", "kind=StatefulSet&ns=shop&name=db", "", "", 0, badReplicas},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q, err := url.ParseQuery(tc.query)
			if err != nil {
				t.Fatal(err)
			}
			ns, name, replicas, err := scaleParams(q)
			if ns != tc.ns || name != tc.objectName || replicas != tc.replicas || !reflect.DeepEqual(err, tc.err) {
				t.Fatalf("scaleParams = %q %q %d %v, want %q %q %d %v", ns, name, replicas, err, tc.ns, tc.objectName, tc.replicas, tc.err)
			}
		})
	}
}

func TestScaleRoute(t *testing.T) {
	t.Run("200: a StatefulSet by kind", func(t *testing.T) {
		e := newTestEnv(t, nil)
		dyn := e.dynamicFake()
		if err := dyn.Tracker().Add(kubetest.Object("apps/v1", "StatefulSet", "default", "db", map[string]any{"spec": map[string]any{"replicas": int64(1)}})); err != nil {
			t.Fatal(err)
		}

		rec := e.do(http.MethodPost, "/api/workloads/scale?kind=StatefulSet&ns=default&name=db&replicas=3", "alice", nil)

		expect(t, rec, http.StatusOK, "")
		obj, err := dyn.Resource(schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "statefulsets"}).Namespace("default").Get(context.Background(), "db", metav1.GetOptions{})
		if n, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas"); err != nil || n != 3 {
			t.Fatalf("replicas = %d, %v", n, err)
		}
		want := auditView{User: "alice", Cluster: "test", Action: "POST /api/workloads/scale", Target: "statefulset/default/db", Status: http.StatusOK, Detail: `{"replicas":"3"}`}
		if row := e.latestAudit(want.Action); row != want {
			t.Fatalf("audit row = %+v, want %+v", row, want)
		}
	})
	t.Run("200: a cluster-scoped custom resource without a namespace", func(t *testing.T) {
		pools := kubetest.Kind{GVK: schema.GroupVersionKind{Group: "example.com", Version: "v1", Kind: "Pool"}, Resource: "pools"}
		e, dyn := editingEnvWith(t, []kubetest.Kind{pools},
			kubetest.Object("example.com/v1", "Pool", "", "edge", map[string]any{"spec": map[string]any{"replicas": int64(1)}}))
		e.cs.Fake.Resources[0].APIResources = append(e.cs.Fake.Resources[0].APIResources, metav1.APIResource{Name: "pools/scale", Kind: "Scale"})

		rec := e.do(http.MethodPost, "/api/workloads/scale?apiVersion=example.com/v1&kind=Pool&name=edge&replicas=4", "alice", nil)

		expect(t, rec, http.StatusOK, "")
		obj, err := dyn.Resource(pools.GVR()).Get(context.Background(), "edge", metav1.GetOptions{})
		if n, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas"); err != nil || n != 4 {
			t.Fatalf("replicas = %d, %v", n, err)
		}
		want := auditView{User: "alice", Cluster: "test", Action: "POST /api/workloads/scale", Target: "pool/edge", Status: http.StatusOK, Detail: `{"apiVersion":"example.com/v1","replicas":"4"}`}
		if row := e.latestAudit(want.Action); row != want {
			t.Fatalf("audit row = %+v, want %+v", row, want)
		}
	})
	t.Run("200: the count the caller expected", func(t *testing.T) {
		e := newTestEnv(t, nil)
		dyn := e.dynamicFake()
		if err := dyn.Tracker().Add(kubetest.Object("apps/v1", "StatefulSet", "default", "db", map[string]any{"spec": map[string]any{"replicas": int64(2)}})); err != nil {
			t.Fatal(err)
		}

		rec := e.do(http.MethodPost, "/api/workloads/scale?kind=StatefulSet&ns=default&name=db&replicas=3&expectedReplicas=2", "alice", nil)

		expect(t, rec, http.StatusOK, "")
		obj, err := dyn.Resource(schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "statefulsets"}).Namespace("default").Get(context.Background(), "db", metav1.GetOptions{})
		if n, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas"); err != nil || n != 3 {
			t.Fatalf("replicas = %d, %v", n, err)
		}
	})
	t.Run("409: the count changed since the caller read it", func(t *testing.T) {
		e := newTestEnv(t, nil)
		dyn := e.dynamicFake()
		if err := dyn.Tracker().Add(kubetest.Object("apps/v1", "StatefulSet", "default", "db", map[string]any{"spec": map[string]any{"replicas": int64(6)}})); err != nil {
			t.Fatal(err)
		}

		rec := e.do(http.MethodPost, "/api/workloads/scale?kind=StatefulSet&ns=default&name=db&replicas=3&expectedReplicas=2", "alice", nil)

		expect(t, rec, http.StatusConflict, plugin.CodeConflict)
		if body := decode[plugin.ErrorBody](t, rec); body.Reason != "workload.scale_changed" {
			t.Fatalf("body = %+v", body)
		}
		obj, err := dyn.Resource(schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "statefulsets"}).Namespace("default").Get(context.Background(), "db", metav1.GetOptions{})
		if n, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas"); err != nil || n != 6 {
			t.Fatalf("replicas = %d, %v", n, err)
		}
	})
	t.Run("400: an expected count that is not a number", func(t *testing.T) {
		e := newTestEnv(t, nil)

		rec := e.do(http.MethodPost, "/api/workloads/scale?kind=StatefulSet&ns=default&name=db&replicas=3&expectedReplicas=x", "alice", nil)

		expect(t, rec, http.StatusBadRequest, plugin.CodeBadRequest)
		if a := e.dynamicFake().Actions(); len(a) != 0 {
			t.Fatalf("the cluster was asked: %v", a)
		}
	})
	t.Run("400: no replicas", func(t *testing.T) {
		e := newTestEnv(t, nil)

		rec := e.do(http.MethodPost, "/api/workloads/scale?kind=StatefulSet&ns=default&name=db", "alice", nil)

		expect(t, rec, http.StatusBadRequest, plugin.CodeBadRequest)
		want := plugin.ErrorBody{Error: "replicas must be a number of at least 0", Code: plugin.CodeBadRequest, Reason: "field.min", Params: reason.Params{"field": "replicas", "min": float64(0)}}
		if body := decode[plugin.ErrorBody](t, rec); !reflect.DeepEqual(body, want) {
			t.Fatalf("body = %+v, want %+v", body, want)
		}
		if a := e.dynamicFake().Actions(); len(a) != 0 {
			t.Fatalf("the cluster was asked: %v", a)
		}
	})
	t.Run("404: a kind the cluster does not serve", func(t *testing.T) {
		e, dyn := editingEnv(t)

		rec := e.do(http.MethodPost, "/api/workloads/scale?apiVersion=example.com/v1&kind=Gadget&ns=default&name=g&replicas=1", "alice", nil)

		expect(t, rec, http.StatusNotFound, plugin.CodeNotFound)
		if a := dyn.Actions(); len(a) != 0 {
			t.Fatalf("the cluster was asked: %v", a)
		}
	})
}

func TestCronJobsThroughTheAPI(t *testing.T) {
	e := newTestEnv(t, nil)
	e.add(&batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Name: "report", Namespace: "default", UID: "report-uid"},
		Spec: batchv1.CronJobSpec{Schedule: "@daily", JobTemplate: batchv1.JobTemplateSpec{Spec: batchv1.JobSpec{
			Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "r", Image: "r:1"}}}},
		}}},
	})

	run := decode[kube.CronJobRun](t, e.do(http.MethodPost, "/api/cronjobs/trigger?ns=default&name=report", "alice", nil))
	if !strings.HasPrefix(run.Job, "report-manual-") {
		t.Fatalf("run = %+v", run)
	}
	expectAudit(t, e, "POST /api/cronjobs/trigger", "cronjob/default/report", http.StatusOK, `{"job":"`+run.Job+`"}`)
	if _, err := e.cs.BatchV1().Jobs("default").Get(context.Background(), run.Job, metav1.GetOptions{}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.do(http.MethodPost, "/api/cronjobs/trigger?ns=default&name=ghost", "alice", nil), http.StatusNotFound, plugin.CodeKubernetes)

	expect(t, e.do(http.MethodPost, "/api/cronjobs/suspend?ns=default&name=report", "alice", nil), http.StatusOK, "")
	cj, err := e.cs.BatchV1().CronJobs("default").Get(context.Background(), "report", metav1.GetOptions{})
	if err != nil || cj.Spec.Suspend == nil || !*cj.Spec.Suspend {
		t.Fatalf("suspend: %+v, %v", cj, err)
	}
	expectAudit(t, e, "POST /api/cronjobs/suspend", "cronjob/default/report", http.StatusOK, "")
	expect(t, e.do(http.MethodPost, "/api/cronjobs/suspend?ns=default&name=report&suspend=perhaps", "alice", nil), http.StatusBadRequest, plugin.CodeBadRequest)
}
