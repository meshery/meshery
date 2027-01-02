package k8s

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	kubeerror "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func obj(kind string, status map[string]interface{}, spec map[string]interface{}) *unstructured.Unstructured {
	u := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "apps/v1",
		"kind":       kind,
		"metadata":   map[string]interface{}{"name": "web", "generation": int64(1)},
	}}
	if spec != nil {
		u.Object["spec"] = spec
	}
	if status != nil {
		u.Object["status"] = status
	}
	return u
}

func deployment(ready int64, conditions []interface{}) *unstructured.Unstructured {
	status := map[string]interface{}{
		"observedGeneration": int64(1),
		"replicas":           ready,
		"updatedReplicas":    ready,
		"readyReplicas":      ready,
		"availableReplicas":  ready,
	}
	if conditions != nil {
		status["conditions"] = conditions
	}
	return obj("Deployment", status, map[string]interface{}{"replicas": int64(2)})
}

func sequence(objs ...*unstructured.Unstructured) objectGetter {
	i := 0
	return func(ctx context.Context) (*unstructured.Unstructured, error) {
		if i >= len(objs) {
			return objs[len(objs)-1], nil
		}
		o := objs[i]
		i++
		return o, nil
	}
}

var fastOpts = DeployOptions{WaitForReady: true, WaitTimeout: 5 * time.Second, WaitPollInterval: time.Millisecond}

func TestWaitForReady_DeploymentBecomesReady(t *testing.T) {
	err := waitForReady(context.Background(), sequence(deployment(1, nil), deployment(2, nil)), "Deployment", "web", false, fastOpts)
	if err != nil {
		t.Fatalf("waitForReady: %v", err)
	}
}

func TestWaitForReady_OnDelete(t *testing.T) {
	opts := DeployOptions{WaitForReady: true, WaitTimeout: 100 * time.Millisecond, WaitPollInterval: 10 * time.Millisecond}
	cases := []struct {
		kind string
		obj  *unstructured.Unstructured
	}{
		{
			kind: "StatefulSet",
			obj: obj("StatefulSet",
				map[string]interface{}{"observedGeneration": int64(1), "readyReplicas": int64(3)},
				map[string]interface{}{"replicas": int64(3), "updateStrategy": map[string]interface{}{"type": "OnDelete"}}),
		},
		{
			kind: "DaemonSet",
			obj: obj("DaemonSet",
				map[string]interface{}{"observedGeneration": int64(1), "desiredNumberScheduled": int64(3), "numberReady": int64(3)},
				map[string]interface{}{"updateStrategy": map[string]interface{}{"type": "OnDelete"}}),
		},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			if err := waitForReady(context.Background(), sequence(tc.obj), tc.kind, "web", false, opts); err != nil {
				t.Fatalf("waitForReady(%s): %v", tc.kind, err)
			}
		})
	}
}

// A single transient read error (throttling, a briefly unreachable API
// server) must not fail the wait: polling continues and the ready object
// on the next read completes it.
func TestWaitForReady_TransientReadErrorThenReady(t *testing.T) {
	calls := 0
	get := func(ctx context.Context) (*unstructured.Unstructured, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("the server is currently unable to handle the request")
		}
		return deployment(2, nil), nil
	}
	if err := waitForReady(context.Background(), get, "Deployment", "web", false, fastOpts); err != nil {
		t.Fatalf("waitForReady: %v, want the transient read error retried", err)
	}
	if calls < 2 {
		t.Fatalf("waitForReady returned after %d read(s), want it to poll again after the error", calls)
	}
}

// Read errors that never clear are retried until the deadline, and the
// timeout then reports the last one instead of a bare timeout.
func TestWaitForReady_PersistentReadErrorReportsLastErrorAtDeadline(t *testing.T) {
	opts := DeployOptions{WaitForReady: true, WaitTimeout: 30 * time.Millisecond, WaitPollInterval: time.Millisecond}
	calls := 0
	get := func(ctx context.Context) (*unstructured.Unstructured, error) {
		calls++
		return nil, errors.New("connection refused")
	}
	err := waitForReady(context.Background(), get, "Deployment", "web", false, opts)
	if err == nil || !strings.Contains(err.Error(), "timed out") || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("waitForReady error = %v, want a timeout reporting the last read error", err)
	}
	if calls < 2 {
		t.Fatalf("waitForReady gave up after %d read(s), want retries until the deadline", calls)
	}
}

func TestWaitForReady_ProgressDeadlineFailsFast(t *testing.T) {
	cond := []interface{}{map[string]interface{}{
		"type": "Progressing", "status": "False", "reason": "ProgressDeadlineExceeded",
	}}
	err := waitForReady(context.Background(), sequence(deployment(0, cond)), "Deployment", "web", false, fastOpts)
	if err == nil || !strings.Contains(err.Error(), "progress deadline") {
		t.Fatalf("waitForReady error = %v, want progress deadline failure", err)
	}
}

func TestWaitForReady_Timeout(t *testing.T) {
	opts := DeployOptions{WaitForReady: true, WaitTimeout: 20 * time.Millisecond, WaitPollInterval: time.Millisecond}
	err := waitForReady(context.Background(), sequence(deployment(0, nil)), "Deployment", "web", false, opts)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("waitForReady error = %v, want timeout", err)
	}
}

func TestWaitForReady_UndeployWaitsForNotFound(t *testing.T) {
	calls := 0
	get := func(ctx context.Context) (*unstructured.Unstructured, error) {
		calls++
		if calls < 3 {
			return deployment(2, nil), nil
		}
		return nil, kubeerror.NewNotFound(schema.GroupResource{Resource: "deployments"}, "web")
	}
	if err := waitForReady(context.Background(), get, "Deployment", "web", true, fastOpts); err != nil {
		t.Fatalf("waitForReady undeploy: %v", err)
	}
	if calls < 3 {
		t.Fatalf("undeploy returned after %d polls, want it to wait for NotFound", calls)
	}
}

func TestWaitForReady_ContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := waitForReady(ctx, sequence(deployment(0, nil)), "Deployment", "web", false, fastOpts)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("waitForReady error = %v, want context.Canceled", err)
	}
}

func TestWaitForReady_DeadlineBoundsSlowGet(t *testing.T) {
	opts := DeployOptions{WaitForReady: true, WaitTimeout: 20 * time.Millisecond, WaitPollInterval: time.Millisecond}
	// A get that respects its context is cut off by the wait deadline and
	// reported as a timeout, not as caller cancellation.
	get := func(ctx context.Context) (*unstructured.Unstructured, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	start := time.Now()
	err := waitForReady(context.Background(), get, "Deployment", "web", false, opts)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("waitForReady error = %v, want timeout", err)
	}
	if errors.Is(err, context.Canceled) {
		t.Fatalf("waitForReady error = %v, must not look like caller cancellation", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("waitForReady took %s, want it bounded by the deadline", elapsed)
	}
}

func TestWaitForReady_ReadyAfterDeadlineDoesNotSucceed(t *testing.T) {
	opts := DeployOptions{WaitForReady: true, WaitTimeout: 20 * time.Millisecond, WaitPollInterval: time.Millisecond}
	// A get that ignores its context and only returns ready after the
	// deadline must not turn the wait into a success.
	get := func(ctx context.Context) (*unstructured.Unstructured, error) {
		time.Sleep(80 * time.Millisecond)
		return deployment(2, nil), nil
	}
	err := waitForReady(context.Background(), get, "Deployment", "web", false, opts)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("waitForReady error = %v, want timeout", err)
	}
}

func TestWaitForReady_StaleFailureConditionDoesNotFailNewRollout(t *testing.T) {
	cond := []interface{}{map[string]interface{}{
		"type": "Progressing", "status": "False", "reason": "ProgressDeadlineExceeded",
	}}
	stale := deployment(0, cond)
	stale.SetGeneration(2) // status still describes generation 1
	current := deployment(2, nil)
	current.SetGeneration(2)
	current.Object["status"].(map[string]interface{})["observedGeneration"] = int64(2)
	if err := waitForReady(context.Background(), sequence(stale, current), "Deployment", "web", false, fastOpts); err != nil {
		t.Fatalf("waitForReady: %v, want the stale failure condition ignored", err)
	}
}

func TestReadiness_Kinds(t *testing.T) {
	cases := []struct {
		name    string
		obj     *unstructured.Unstructured
		ready   bool
		failure bool
	}{
		{"statefulset ready", obj("StatefulSet", map[string]interface{}{"observedGeneration": int64(1), "readyReplicas": int64(1), "updatedReplicas": int64(1)}, nil), true, false},
		{"daemonset ready", obj("DaemonSet", map[string]interface{}{"observedGeneration": int64(1), "desiredNumberScheduled": int64(3), "numberReady": int64(3), "updatedNumberScheduled": int64(3)}, nil), true, false},
		{"daemonset not ready", obj("DaemonSet", map[string]interface{}{"observedGeneration": int64(1), "desiredNumberScheduled": int64(3), "numberReady": int64(2), "updatedNumberScheduled": int64(3)}, nil), false, false},
		{"job complete", obj("Job", map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Complete", "status": "True"}}}, nil), true, false},
		{"job failed", obj("Job", map[string]interface{}{"conditions": []interface{}{map[string]interface{}{"type": "Failed", "status": "True", "message": "backoff"}}}, nil), false, true},
		{"pod ready", obj("Pod", map[string]interface{}{"phase": "Running", "conditions": []interface{}{map[string]interface{}{"type": "Ready", "status": "True"}}}, nil), true, false},
		{"pod failed", obj("Pod", map[string]interface{}{"phase": "Failed"}, nil), false, true},
		{"configmap exists", obj("ConfigMap", nil, nil), true, false},
		{"stale generation", obj("Deployment", map[string]interface{}{"observedGeneration": int64(0), "updatedReplicas": int64(1), "readyReplicas": int64(1), "availableReplicas": int64(1)}, nil), false, false},
		{"deployment old replicas remain", obj("Deployment", map[string]interface{}{"observedGeneration": int64(1), "replicas": int64(3), "updatedReplicas": int64(2), "readyReplicas": int64(2), "availableReplicas": int64(2)}, map[string]interface{}{"replicas": int64(2)}), false, false},
		{"deployment rollout complete", obj("Deployment", map[string]interface{}{"observedGeneration": int64(1), "replicas": int64(2), "updatedReplicas": int64(2), "readyReplicas": int64(2), "availableReplicas": int64(2)}, map[string]interface{}{"replicas": int64(2)}), true, false},
		{"deployment stale progress deadline ignored", func() *unstructured.Unstructured {
			u := deployment(0, []interface{}{map[string]interface{}{"type": "Progressing", "status": "False", "reason": "ProgressDeadlineExceeded"}})
			u.SetGeneration(2)
			return u
		}(), false, false},
		{"deployment stale replica failure ignored", func() *unstructured.Unstructured {
			u := deployment(0, []interface{}{map[string]interface{}{"type": "ReplicaFailure", "status": "True", "message": "quota"}})
			u.SetGeneration(2)
			return u
		}(), false, false},
		{"deployment current replica failure", deployment(0, []interface{}{map[string]interface{}{"type": "ReplicaFailure", "status": "True", "message": "quota"}}), false, true},
		{"statefulset partitioned rollout complete", obj("StatefulSet", map[string]interface{}{"observedGeneration": int64(1), "readyReplicas": int64(3), "updatedReplicas": int64(1)}, map[string]interface{}{"replicas": int64(3), "updateStrategy": map[string]interface{}{"type": "RollingUpdate", "rollingUpdate": map[string]interface{}{"partition": int64(2)}}}), true, false},
		{"statefulset partitioned rollout pending", obj("StatefulSet", map[string]interface{}{"observedGeneration": int64(1), "readyReplicas": int64(3), "updatedReplicas": int64(0)}, map[string]interface{}{"replicas": int64(3), "updateStrategy": map[string]interface{}{"type": "RollingUpdate", "rollingUpdate": map[string]interface{}{"partition": int64(2)}}}), false, false},
		{"statefulset partition holds all replicas", obj("StatefulSet", map[string]interface{}{"observedGeneration": int64(1), "readyReplicas": int64(3), "updatedReplicas": int64(0)}, map[string]interface{}{"replicas": int64(3), "updateStrategy": map[string]interface{}{"type": "RollingUpdate", "rollingUpdate": map[string]interface{}{"partition": int64(3)}}}), true, false},
		{"statefulset default strategy pending", obj("StatefulSet", map[string]interface{}{"observedGeneration": int64(1), "readyReplicas": int64(3), "updatedReplicas": int64(1)}, map[string]interface{}{"replicas": int64(3)}), false, false},
		{"statefulset ondelete ready", obj("StatefulSet", map[string]interface{}{"observedGeneration": int64(1), "readyReplicas": int64(3)}, map[string]interface{}{"replicas": int64(3), "updateStrategy": map[string]interface{}{"type": "OnDelete"}}), true, false},
		{"statefulset ondelete not ready", obj("StatefulSet", map[string]interface{}{"observedGeneration": int64(1), "readyReplicas": int64(2)}, map[string]interface{}{"replicas": int64(3), "updateStrategy": map[string]interface{}{"type": "OnDelete"}}), false, false},
		{"statefulset ondelete unobserved", obj("StatefulSet", map[string]interface{}{"observedGeneration": int64(0), "readyReplicas": int64(3)}, map[string]interface{}{"replicas": int64(3), "updateStrategy": map[string]interface{}{"type": "OnDelete"}}), false, false},
		{"daemonset zero desired", obj("DaemonSet", map[string]interface{}{"observedGeneration": int64(1), "desiredNumberScheduled": int64(0), "numberReady": int64(0), "updatedNumberScheduled": int64(0)}, nil), true, false},
		{"daemonset zero desired unobserved", obj("DaemonSet", map[string]interface{}{"observedGeneration": int64(0), "desiredNumberScheduled": int64(0), "numberReady": int64(0), "updatedNumberScheduled": int64(0)}, nil), false, false},
		{"daemonset default strategy pending", obj("DaemonSet", map[string]interface{}{"observedGeneration": int64(1), "desiredNumberScheduled": int64(3), "numberReady": int64(3), "updatedNumberScheduled": int64(1)}, nil), false, false},
		{"daemonset ondelete ready", obj("DaemonSet", map[string]interface{}{"observedGeneration": int64(1), "desiredNumberScheduled": int64(3), "numberReady": int64(3)}, map[string]interface{}{"updateStrategy": map[string]interface{}{"type": "OnDelete"}}), true, false},
		{"daemonset ondelete not ready", obj("DaemonSet", map[string]interface{}{"observedGeneration": int64(1), "desiredNumberScheduled": int64(3), "numberReady": int64(2)}, map[string]interface{}{"updateStrategy": map[string]interface{}{"type": "OnDelete"}}), false, false},
		{"daemonset ondelete unobserved", obj("DaemonSet", map[string]interface{}{"observedGeneration": int64(0), "desiredNumberScheduled": int64(3), "numberReady": int64(3)}, map[string]interface{}{"updateStrategy": map[string]interface{}{"type": "OnDelete"}}), false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ready, failure := readiness(tc.obj)
			if ready != tc.ready || (failure != "") != tc.failure {
				t.Fatalf("readiness = (%v, %q), want ready=%v failure=%v", ready, failure, tc.ready, tc.failure)
			}
		})
	}
}

func TestDeployOptions_DefaultOff(t *testing.T) {
	var opts DeployOptions
	if opts.WaitForReady {
		t.Fatal("wait-for-ready must be off by default")
	}
	if opts.timeout() != DefaultWaitTimeout {
		t.Fatalf("default timeout = %v, want %v", opts.timeout(), DefaultWaitTimeout)
	}
}
