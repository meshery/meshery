package system

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestOperatorHealthChecksPodReadiness(t *testing.T) {
	previousFailure := failure
	t.Cleanup(func() { failure = previousFailure })
	const (
		operatorReplicaSet = "meshery-operator-75d8b57bbb"
		operatorName       = operatorReplicaSet + "-p8kj7"
		meshSyncName       = "meshery-meshsync-788f7d744f-s9dx4"
	)
	readyPod := func(name string) corev1.Pod {
		return corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: utils.MesheryNamespace},
			Status: corev1.PodStatus{
				Phase:      corev1.PodRunning,
				Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}},
			},
		}
	}
	crashingPod := func(name string) corev1.Pod {
		pod := readyPod(name)
		pod.Status.Conditions[0].Status = corev1.ConditionFalse
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{
			State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}},
		}}
		return pod
	}
	controller := true
	operatorOwner := metav1.OwnerReference{
		APIVersion: "apps/v1", Kind: "ReplicaSet", Name: operatorReplicaSet, Controller: &controller,
	}
	readyOperator := readyPod(operatorName)
	readyOperator.OwnerReferences = []metav1.OwnerReference{operatorOwner}
	readyOperator.Spec.Containers = []corev1.Container{{Name: "manager", Command: []string{"/manager"}}}
	crashingOperator := crashingPod(operatorName)
	crashingOperator.OwnerReferences = []metav1.OwnerReference{operatorOwner}
	crashingOperator.Spec.Containers = readyOperator.Spec.Containers
	crashingReplica := crashingOperator
	crashingReplica.Name = operatorReplicaSet + "-qpw49"
	readyHook := func(fullname string) corev1.Pod {
		job := fullname + "-crd-update"
		pod := readyPod(job + "-qml9r")
		pod.OwnerReferences = []metav1.OwnerReference{
			{APIVersion: "batch/v1", Kind: "Job", Name: job, Controller: &controller},
		}
		return pod
	}
	renamedReplicaSet := operatorOwner
	renamedReplicaSet.Name = "operator-prod-75d8b57bbb"
	renamedOperator := readyPod(renamedReplicaSet.Name + "-p8kj7")
	renamedOperator.Labels = map[string]string{"app.kubernetes.io/name": "meshery-operator"}
	renamedOperator.OwnerReferences = []metav1.OwnerReference{renamedReplicaSet}
	renamedOperator.Spec.Containers = readyOperator.Spec.Containers
	overriddenOperator := *renamedOperator.DeepCopy()
	overriddenOperator.Labels["app.kubernetes.io/name"] = "operator-manager"
	overriddenOperator.Spec.Containers = []corev1.Container{{
		Name:    "manager",
		Image:   "meshery/meshery-operator:v1.0.0",
		Command: []string{"/manager"},
		Env:     []corev1.EnvVar{{Name: "ENABLE_WEBHOOKS", Value: "true"}},
	}}
	unrelatedOperator := *overriddenOperator.DeepCopy()
	unrelatedOperator.Name = "other-operator-75d8b57bbb-p8kj7"
	unrelatedOperator.Labels["app.kubernetes.io/name"] = "other-operator"
	unrelatedOperator.OwnerReferences[0].Name = "other-operator-75d8b57bbb"
	unrelatedOperator.Spec.Containers[0].Image = "registry.example.com/other/operator:v1.0.0"
	legacyOverriddenOperator := *overriddenOperator.DeepCopy()
	legacyOverriddenOperator.Spec.Containers[0].Image = "meshery/meshery-operator:stable-latest"
	legacyOverriddenOperator.Spec.Containers[0].Env = nil
	qualifiedLegacyOperator := *legacyOverriddenOperator.DeepCopy()
	qualifiedLegacyOperator.Spec.Containers[0].Image = "docker.io/meshery/meshery-operator:stable-latest"
	mirroredOverriddenOperator := *legacyOverriddenOperator.DeepCopy()
	mirroredOverriddenOperator.Spec.Containers[0].Image = "registry.example.com:5000/meshery/meshery-operator:v1.0.0"
	customLegacyOperator := *readyOperator.DeepCopy()
	customLegacyOperator.Spec.Containers[0] = corev1.Container{
		Name:    "operator-manager",
		Command: []string{"/usr/local/bin/start-operator"},
		Image:   "meshery/meshery-operator:stable-latest",
	}
	mirroredLegacyOperator := *readyOperator.DeepCopy()
	mirroredLegacyOperator.Spec.Containers[0] = corev1.Container{
		Name:    "operator-manager",
		Command: []string{"/manager"},
		Image:   "registry.example.com:5000/meshery/meshery-operator:v1.0.0",
	}
	customMirrorOperator := *mirroredLegacyOperator.DeepCopy()
	customMirrorOperator.Spec.Containers[0].Image = "registry.example.com:5000/platform/operator:v1.0.0"
	crashingRenamedOperator := *overriddenOperator.DeepCopy()
	crashingRenamedOperator.Status = crashingPod(overriddenOperator.Name).Status
	readyServer := func(fullname, appLabel string) corev1.Pod {
		owner := operatorOwner
		owner.Name = fullname + "-75d8b57bbb"
		pod := readyPod(owner.Name + "-p8kj7")
		pod.Labels = map[string]string{"app.kubernetes.io/name": appLabel}
		pod.OwnerReferences = []metav1.OwnerReference{owner}
		pod.Spec.Containers = []corev1.Container{{Name: "meshery", Image: "meshery/meshery:stable"}}
		return pod
	}
	terminatingPod := readyOperator
	now := metav1.Now()
	terminatingPod.DeletionTimestamp = &now

	for _, tc := range []struct {
		name       string
		pods       []corev1.Pod
		wantError  string
		wantCode   string
		wantLogs   []string
		nilContext bool
	}{
		{
			name:     "ready pods with the NATS broker",
			pods:     []corev1.Pod{readyOperator, readyPod(meshSyncName), readyPod("meshery-nats-0")},
			wantLogs: []string{"Meshery Operator is running", "Meshsync is running", "Meshery Broker is running", "Meshery Broker CR contains Status.Endpoint"},
		},
		{
			name:       "ready pods with a nil context",
			pods:       []corev1.Pod{readyOperator, readyPod(meshSyncName), readyPod("meshery-nats-0")},
			wantLogs:   []string{"Meshery Operator is running", "Meshsync is running", "Meshery Broker is running", "Meshery Broker CR contains Status.Endpoint"},
			nilContext: true,
		},
		{
			name:     "ready replica still counts when another replica is crashing",
			pods:     []corev1.Pod{readyOperator, crashingReplica, readyPod("meshery-broker-0")},
			wantLogs: []string{"Meshery Operator is running", "Meshsync is not running", "Meshery Broker is running", "Meshery Broker CR contains Status.Endpoint"},
		},
		{
			name:     "unready dependencies only warn when the operator is ready",
			pods:     []corev1.Pod{readyOperator, crashingPod(meshSyncName), crashingPod("meshery-nats-0"), readyHook("meshery-nats-operator"), readyHook("meshery-meshsync-operator")},
			wantLogs: []string{"Meshery Operator is running", "!! Meshsync has no ready pods", "!! Meshery Broker has no ready pods"},
		},
		{
			name:     "ready operator with a Helm fullname override",
			pods:     []corev1.Pod{renamedOperator, readyHook("meshery-operator")},
			wantLogs: []string{"Meshery Operator is running"},
		},
		{
			name:     "ready operator with both Helm naming overrides",
			pods:     []corev1.Pod{overriddenOperator},
			wantLogs: []string{"Meshery Operator is running"},
		},
		{
			name:     "ready legacy operator with both Helm naming overrides",
			pods:     []corev1.Pod{legacyOverriddenOperator},
			wantLogs: []string{"Meshery Operator is running"},
		},
		{
			name:     "ready legacy operator with a qualified image and both Helm naming overrides",
			pods:     []corev1.Pod{qualifiedLegacyOperator},
			wantLogs: []string{"Meshery Operator is running"},
		},
		{
			name:     "ready legacy operator with a mirrored image and both Helm naming overrides",
			pods:     []corev1.Pod{mirroredOverriddenOperator},
			wantLogs: []string{"Meshery Operator is running"},
		},
		{
			name:     "ready legacy operator with a custom container name and command",
			pods:     []corev1.Pod{customLegacyOperator},
			wantLogs: []string{"Meshery Operator is running"},
		},
		{
			name:     "ready legacy operator with a mirrored image and custom container name",
			pods:     []corev1.Pod{mirroredLegacyOperator},
			wantLogs: []string{"Meshery Operator is running"},
		},
		{
			name:     "ready legacy operator with a custom mirror path and container name",
			pods:     []corev1.Pod{customMirrorOperator},
			wantLogs: []string{"Meshery Operator is running"},
		},
		{
			name:      "ready unrelated operator alongside a crash-looping Meshery Operator",
			pods:      []corev1.Pod{unrelatedOperator, crashingOperator},
			wantError: "Meshery Operator has no ready pods",
			wantCode:  ErrOperatorPodsUnreadyCode,
		},
		{
			name:      "ready Helm hook alongside crash-looping pods",
			pods:      []corev1.Pod{crashingOperator, readyHook("meshery-operator"), crashingPod(meshSyncName), crashingPod("meshery-nats-0")},
			wantError: "Meshery Operator has no ready pods",
			wantCode:  ErrOperatorPodsUnreadyCode,
		},
		{
			name:      "ready server with an operator pod-name prefix",
			pods:      []corev1.Pod{crashingRenamedOperator, readyServer("meshery-operator-console", "meshery-operator-console")},
			wantError: "Meshery Operator has no ready pods",
			wantCode:  ErrOperatorPodsUnreadyCode,
		},
		{
			name:      "ready server with the operator app label",
			pods:      []corev1.Pod{crashingRenamedOperator, readyServer("meshery-console", "meshery-operator")},
			wantError: "Meshery Operator has no ready pods",
			wantCode:  ErrOperatorPodsUnreadyCode,
		},
		{
			name:     "ready server with a meshery-meshsync prefix",
			pods:     []corev1.Pod{readyOperator, crashingPod(meshSyncName), readyServer("meshery-meshsync-console", "meshery-meshsync-console")},
			wantLogs: []string{"!! Meshsync has no ready pods"},
		},
		{
			name:     "ready server with a meshery-broker prefix",
			pods:     []corev1.Pod{readyOperator, crashingPod("meshery-broker-0"), readyServer("meshery-broker-console", "meshery-broker-console")},
			wantLogs: []string{"!! Meshery Broker has no ready pods"},
		},
		{
			name:     "ready server with a meshery-nats prefix",
			pods:     []corev1.Pod{readyOperator, crashingPod("meshery-nats-0"), readyServer("meshery-nats-console", "meshery-nats-console")},
			wantLogs: []string{"!! Meshery Broker has no ready pods"},
		},
		{
			name:      "missing pods",
			wantError: "Meshery Operator is not running",
			wantCode:  ErrOperatorPodsMissingCode,
		},
		{
			name:      "terminating operator pod",
			pods:      []corev1.Pod{terminatingPod},
			wantError: "Meshery Operator has no ready pods",
			wantCode:  ErrOperatorPodsUnreadyCode,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := utils.SetupMeshkitLoggerTesting(t, false)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v1/namespaces/" + utils.MesheryNamespace + "/pods":
					if err := json.NewEncoder(w).Encode(corev1.PodList{
						TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PodList"},
						Items:    tc.pods,
					}); err != nil {
						t.Errorf("encode pod list: %v", err)
					}
				case "/apis/meshery.io/v1alpha1/namespaces/" + utils.MesheryNamespace + "/brokers/meshery-broker":
					_, _ = w.Write([]byte(`{"apiVersion":"meshery.io/v1alpha1","kind":"Broker","status":{"endpoint":{"external":"external:4222","internal":"internal:4222"}}}`))
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)
			testKubeconfig(t, server.URL)

			ctx := context.Background()
			if tc.nilContext {
				ctx = nil
			}
			err := (&HealthChecker{Options: &HealthCheckOptions{}}).runOperatorHealthChecks(ctx)
			if tc.wantError == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantError)
				require.Equal(t, tc.wantCode, errors.GetCode(err))
				assert.NotContains(t, logs.String(), "Meshery Operator is running")
				assert.NotContains(t, logs.String(), "Meshsync")
				assert.NotContains(t, logs.String(), "Meshery Broker")
			}
			for _, message := range tc.wantLogs {
				assert.Contains(t, logs.String(), message)
			}
		})
	}
}

func TestIsMesheryOperatorPod(t *testing.T) {
	owner := &metav1.OwnerReference{APIVersion: "apps/v1", Kind: "ReplicaSet"}
	for _, tc := range []struct {
		name  string
		image string
		want  bool
	}{
		{"registry port without a tag", "registry.example.com:5000/meshery/meshery-operator", true},
		{"digest", "docker.io/meshery/meshery-operator@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", true},
		{"mirrored repository", "registry.example.com:5000/meshery/meshery-operator:v1.0.0", true},
		{"unrelated repository", "registry.example.com/other/operator:v1.0.0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pod := &corev1.Pod{Spec: corev1.PodSpec{Containers: []corev1.Container{{
				Name:    "manager",
				Image:   tc.image,
				Command: []string{"/manager"},
				Env:     []corev1.EnvVar{{Name: "ENABLE_WEBHOOKS", Value: "true"}},
			}}}}
			assert.Equal(t, tc.want, isMesheryOperatorPod(pod, owner, "custom-operator"))
		})
	}
}

func testKubeconfig(t *testing.T, serverURL string) {
	t.Helper()
	kubeconfig := filepath.Join(t.TempDir(), "config")
	require.NoError(t, os.WriteFile(kubeconfig, []byte(fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: %s
contexts:
- name: test
  context:
    cluster: test
    user: test
users:
- name: test
  user: {}
current-context: test
`, serverURL)), 0o600))
	t.Setenv("KUBECONFIG", kubeconfig)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
}

func TestKubernetesAPIHealthCheckNilContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/pods" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(corev1.PodList{
			TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PodList"},
		})
	}))
	t.Cleanup(server.Close)
	testKubeconfig(t, server.URL)

	hc := &HealthChecker{Options: &HealthCheckOptions{}, context: &config.Context{Platform: platformKubernetes}}
	err := hc.runKubernetesAPIHealthCheck(nil) //nolint:staticcheck // intentional nil context to exercise the nil-context guard
	require.NoError(t, err)
}

// TestKubernetesAPIHealthCheckCancelsPodList verifies the pod list runs with
// the caller's context: canceling it aborts the in-flight API request and
// surfaces context.Canceled rather than a generic list failure.
func TestKubernetesAPIHealthCheckCancelsPodList(t *testing.T) {
	previousFailure := failure
	t.Cleanup(func() { failure = previousFailure })
	failure = 0

	requestStarted := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/pods" {
			http.NotFound(w, r)
			return
		}
		select {
		case requestStarted <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(corev1.PodList{
				TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "PodList"},
			})
		}
	}))
	t.Cleanup(server.Close)
	testKubeconfig(t, server.URL)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-requestStarted
		cancel()
	}()

	hc := &HealthChecker{Options: &HealthCheckOptions{}, context: &config.Context{Platform: platformKubernetes}}
	err := hc.runKubernetesAPIHealthCheck(ctx)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, failure)
}
