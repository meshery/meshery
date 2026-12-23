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
