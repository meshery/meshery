package utils

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/docker/compose/v2/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/spf13/viper"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/version"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
)

var versionCheck = []struct {
	version  string // input
	expected [3]int // expected output
}{
	{"1.12.0", [3]int{1, 12, 0}},
	{"1.12.1", [3]int{1, 12, 1}},
	{"1.12.2", [3]int{1, 12, 2}},
	{"1.12.3", [3]int{1, 12, 3}},
	{"1.12.4", [3]int{1, 12, 4}},
	{"1.12.5", [3]int{1, 12, 5}},
	{"1.12.6", [3]int{1, 12, 6}},
	{"1.12.7", [3]int{1, 12, 7}},
	{"1.12.8", [3]int{1, 12, 8}},
	{"1.12.9", [3]int{1, 12, 9}},
	{"1.12.10", [3]int{1, 12, 10}},
	{"1.28.2.1", [3]int{1, 28, 2}},
	{"v1.28.2-eks-ba43c7", [3]int{1, 28, 2}},
	{"v1.27.3-gke.100", [3]int{1, 27, 3}},
}

func TestGetK8sVersion(t *testing.T) {
	for _, tt := range versionCheck {
		t.Run(tt.version, func(t *testing.T) {
			if got, _ := getK8sVersion(tt.version); got != tt.expected {
				t.Errorf("getK8sVersion() = %v, want %v", got, tt.expected)
			}
		})
	}

	t.Run("invalid version formats return error", func(t *testing.T) {
		invalidVersions := []string{
			"",
			"1",
			"1.2",
			"1.2.abc",
			"not-a-version",
		}
		for _, v := range invalidVersions {
			if _, err := getK8sVersion(v); err == nil {
				t.Errorf("expected error for invalid version %q, got nil", v)
			}
		}
	})
}

func TestCheckKubectlVersion(t *testing.T) {
	tests := []struct {
		version  string // input
		expected [3]int // expected output
	}{
		{
			version:  "v1.12.0",
			expected: [3]int{1, 12, 0},
		},
		{
			version:  "v1.12.1",
			expected: [3]int{1, 12, 1},
		},
		{
			version:  "v1.12.2",
			expected: [3]int{1, 12, 2},
		},
		{
			version:  "v1.12.3",
			expected: [3]int{1, 12, 3},
		},
		{
			version:  "v1.12.4",
			expected: [3]int{1, 12, 4},
		},
		{
			version:  "v1.12.5",
			expected: [3]int{1, 12, 5},
		},
		{
			version:  "v1.12.6",
			expected: [3]int{1, 12, 6},
		},
		{
			version:  "v1.12.7",
			expected: [3]int{1, 12, 7},
		},
		{
			version:  "v1.12.8",
			expected: [3]int{1, 12, 8},
		},
		{
			version:  "v1.12.9",
			expected: [3]int{1, 12, 9},
		},
		{
			version:  "v1.12.10",
			expected: [3]int{1, 12, 10},
		},
	}

	_, err := parseKubectlShortVersion("Not really a version")
	if err == nil {
		t.Fatalf("Expected to get an error")
	}

	_, err = parseKubectlShortVersion("v1a2b3")
	if err == nil {
		t.Errorf("Expected error for non-semver string with invalid dot separators, got nil")
	}

	for _, tt := range tests {
		t.Run(tt.version, func(t *testing.T) {
			if got, _ := parseKubectlShortVersion(tt.version); got != tt.expected {
				t.Errorf("checkKubectlVersion() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestCheckK8sVersion(t *testing.T) {
	tests := []struct {
		version  *version.Info
		expected [3]int
	}{
		{
			version: &version.Info{
				Major:        "1",
				Minor:        "2",
				GitVersion:   "v1.12.0",
				GitCommit:    "abcdefg",
				GitTreeState: "clean",
				BuildDate:    "2023-06-20",
				GoVersion:    "go1.16",
				Compiler:     "gc",
				Platform:     "linux/amd64",
			},
			expected: [3]int{1, 12, 0},
		},
	}

	for _, tt := range tests {
		t.Run("Check K8s Version", func(t *testing.T) {
			if got := CheckK8sVersion(tt.version); got != nil {
				t.Errorf("getK8sVersion() = %v, want %v", got, tt.expected)
			}
		})
	}

	t.Run("nil version info returns error without panicking", func(t *testing.T) {
		err := CheckK8sVersion(nil)
		if err == nil {
			t.Errorf("expected error for nil versionInfo, got nil")
		}
	})

	t.Run("four-segment version string does not panic", func(t *testing.T) {
		vInfo := &version.Info{
			GitVersion: "v1.28.2.1",
		}
		if err := CheckK8sVersion(vInfo); err != nil {
			t.Errorf("unexpected error for four-segment version: %v", err)
		}
	})

	t.Run("incompatible old version returns error", func(t *testing.T) {
		vInfo := &version.Info{
			GitVersion: "v1.10.0",
		}
		if err := CheckK8sVersion(vInfo); err == nil {
			t.Errorf("expected error for incompatible version, got nil")
		}
	})
}

func TestIsCompatibleVersion(t *testing.T) {
	tests := []struct {
		minimum  [3]int
		current  [3]int
		expected bool
	}{
		{
			minimum:  [3]int{1, 12, 0},
			current:  [3]int{1, 12, 0},
			expected: true,
		},
		{
			minimum:  [3]int{1, 11, 0},
			current:  [3]int{2, 13, 2},
			expected: true,
		},
		{
			minimum:  [3]int{2, 13, 2},
			current:  [3]int{1, 11, 0},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run("Check compatible Version", func(t *testing.T) {
			if got := isCompatibleVersion(tt.minimum, tt.current); got != tt.expected {
				t.Errorf("Version not compatible got %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestAreMesheryComponentsRunning(t *testing.T) {
	tests := []struct {
		platform string
		expected bool
	}{
		{
			platform: "docker",
			expected: false,
		},
		{
			platform: "kubernetes",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run("Meshery Components Running", func(t *testing.T) {
			if got, _ := AreMesheryComponentsRunning(tt.platform); got != tt.expected {
				t.Errorf("Meshery Components Running got %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestAreAllPodsRunning(t *testing.T) {
	tests := []struct {
		expected bool
	}{
		{
			expected: false,
		},
	}
	for _, tt := range tests {
		t.Run("Are All Pods Running", func(t *testing.T) {
			if got, _ := AreAllPodsRunning(); got != tt.expected {
				t.Errorf("Are all pods running got %v want %v", got, tt.expected)
			}
		})
	}
}

func TestCheckMesheryNsDelete(t *testing.T) {
	expected := false
	t.Run("Test Existing Meshery Namespace", func(t *testing.T) {
		if got, _ := CheckMesheryNsDelete(); got != expected {
			t.Errorf("Namespace not deleted got %v want %v ", got, expected)
		}
	})
}

func TestIsMesheryRunning(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	t.Run("Returns true and closes body when Meshery server is reachable with 200 OK", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/system/version" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"build":"v0.7.0"}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer server.Close()

		transport := &trackingTransport{base: http.DefaultTransport}
		previousTransport := http.DefaultClient.Transport
		http.DefaultClient.Transport = transport
		t.Cleanup(func() { http.DefaultClient.Transport = previousTransport })

		running, err := IsMesheryRunning(&config.Context{Endpoint: server.URL, Platform: "docker"})
		if err != nil {
			t.Fatalf("unexpected error from IsMesheryRunning: %v", err)
		}
		if !running {
			t.Errorf("expected running to be true, got false")
		}
		if transport.body == nil || !transport.body.closed {
			t.Fatal("expected the health-check response body to be closed")
		}
	})

	t.Run("Closes response body before entering fallback platform checks on non-200 response", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer server.Close()

		transport := &trackingTransport{base: http.DefaultTransport}
		previousTransport := http.DefaultClient.Transport
		http.DefaultClient.Transport = transport
		t.Cleanup(func() { http.DefaultClient.Transport = previousTransport })

		_, _ = IsMesheryRunning(&config.Context{Endpoint: server.URL, Platform: "invalid-platform"})

		if transport.body == nil || !transport.body.closed {
			t.Fatal("expected the health-check response body to be closed on non-200 response")
		}
	})
	t.Run("Checks the given context, not the saved current-context", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		viper.Reset()
		t.Cleanup(func() { viper.Reset() })
		viper.Set("contexts.local.endpoint", "http://127.0.0.1:1")
		viper.Set("current-context", "local")

		running, err := IsMesheryRunning(&config.Context{Endpoint: server.URL, Platform: "invalid-platform"})
		if err != nil {
			t.Fatalf("unexpected error from IsMesheryRunning: %v", err)
		}
		if !running {
			t.Error("expected the given context's endpoint to be checked")
		}
	})
}

func TestIsMesheryRunningContextRespectsCancelledContext(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	running, err := IsMesheryRunningContext(ctx, &config.Context{Endpoint: server.URL, Platform: "invalid-platform"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if running {
		t.Fatal("expected running=false when context is cancelled")
	}
	if called {
		t.Fatal("cancelled context still reached server endpoint")
	}
}

type cancelCheckingCompose struct {
	api.Compose
	endpoint string
}

func (c cancelCheckingCompose) Ps(ctx context.Context, _ string, _ api.PsOptions) ([]api.ContainerSummary, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint+"/containers/json", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	SafeClose(resp.Body)
	return nil, nil
}

func TestIsMesheryRunningContextRespectsCancelledContextDocker(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)
	endpointCalled := false
	endpointSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		endpointCalled = true
		w.WriteHeader(http.StatusOK)
	}))
	defer endpointSrv.Close()

	dockerCalled := false
	dockerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dockerCalled = true
		w.WriteHeader(http.StatusOK)
	}))
	defer dockerSrv.Close()

	composePath := filepath.Join(t.TempDir(), "docker-compose.yaml")
	if err := os.WriteFile(composePath, []byte("services:\n  meshery:\n    image: meshery/meshery:latest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	origComposeFile := DockerComposeFile
	DockerComposeFile = composePath
	t.Cleanup(func() { DockerComposeFile = origComposeFile })

	origNewCompose := newComposeClientFunc
	newComposeClientFunc = func() (*ComposeClient, error) {
		return &ComposeClient{service: cancelCheckingCompose{endpoint: dockerSrv.URL}}, nil
	}
	t.Cleanup(func() { newComposeClientFunc = origNewCompose })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	running, err := IsMesheryRunningContext(ctx, &config.Context{Endpoint: endpointSrv.URL, Platform: "docker"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if running {
		t.Fatal("expected running=false when context is cancelled")
	}
	if endpointCalled {
		t.Fatal("cancelled context reached Meshery endpoint")
	}
	if dockerCalled {
		t.Fatal("cancelled context reached Docker fallback endpoint")
	}
}

type listedContainersCompose struct {
	api.Compose
	containers []api.ContainerSummary
}

func (c listedContainersCompose) Ps(context.Context, string, api.PsOptions) ([]api.ContainerSummary, error) {
	return c.containers, nil
}

func TestIsMesheryRunningChecksDockerContainerState(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)

	endpointSrv := httptest.NewServer(http.NotFoundHandler())
	endpointSrv.Close()

	composePath := filepath.Join(t.TempDir(), "docker-compose.yaml")
	if err := os.WriteFile(composePath, []byte("services:\n  meshery:\n    image: meshery/meshery:latest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	origComposeFile := DockerComposeFile
	DockerComposeFile = composePath
	t.Cleanup(func() { DockerComposeFile = origComposeFile })
	origNewCompose := newComposeClientFunc
	t.Cleanup(func() { newComposeClientFunc = origNewCompose })

	meshery := func(state string) api.ContainerSummary {
		return api.ContainerSummary{Name: "meshery-meshery-1", Service: "meshery", State: state}
	}
	watchtower := func(state string) api.ContainerSummary {
		return api.ContainerSummary{Name: "meshery-watchtower-1", Service: "watchtower", State: state}
	}

	tests := []struct {
		name       string
		containers []api.ContainerSummary
		want       bool
	}{
		{name: "running", containers: []api.ContainerSummary{watchtower("running"), meshery("running")}, want: true},
		{name: "running next to a stopped one-off container", containers: []api.ContainerSummary{meshery("exited"), meshery("running")}, want: true},
		{name: "stopped", containers: []api.ContainerSummary{meshery("exited"), watchtower("exited")}},
		{name: "only another service is running", containers: []api.ContainerSummary{meshery("exited"), watchtower("running")}},
		{name: "no containers"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newComposeClientFunc = func() (*ComposeClient, error) {
				return &ComposeClient{service: listedContainersCompose{containers: tt.containers}}, nil
			}

			got, err := IsMesheryRunning(&config.Context{Endpoint: endpointSrv.URL, Platform: "docker"})
			if err != nil {
				t.Fatalf("unexpected error from IsMesheryRunning: %v", err)
			}
			if got != tt.want {
				t.Errorf("IsMesheryRunning() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIsMesheryRunningContextRespectsCancelledContextKubernetes(t *testing.T) {
	_ = SetupMeshkitLoggerTesting(t, false)
	endpointCalled := false
	endpointSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		endpointCalled = true
		w.WriteHeader(http.StatusOK)
	}))
	defer endpointSrv.Close()

	kubeCalled := false
	kubeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kubeCalled = true
		w.WriteHeader(http.StatusOK)
	}))
	defer kubeSrv.Close()

	origNewKube := newKubeClientFunc
	newKubeClientFunc = func() (*meshkitkube.Client, error) {
		cs, err := kubernetes.NewForConfig(&rest.Config{Host: kubeSrv.URL})
		if err != nil {
			return nil, err
		}
		return &meshkitkube.Client{KubeClient: cs}, nil
	}
	t.Cleanup(func() { newKubeClientFunc = origNewKube })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	running, err := IsMesheryRunningContext(ctx, &config.Context{Endpoint: endpointSrv.URL, Platform: "kubernetes"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if running {
		t.Fatal("expected running=false when context is cancelled")
	}
	if endpointCalled {
		t.Fatal("cancelled context reached Meshery endpoint")
	}
	if kubeCalled {
		t.Fatal("cancelled context reached Kubernetes fallback endpoint")
	}
}

func TestWaitForDeploymentRollout(t *testing.T) {
	int32Ptr := func(v int32) *int32 { return &v }
	makeDeployment := func(gen, observedGen int64, specReplicas, statusReplicas, updated, ready, available int32, conditions ...appsv1.DeploymentCondition) *appsv1.Deployment {
		return &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:       "meshery",
				Namespace:  MesheryNamespace,
				Generation: gen,
			},
			Spec: appsv1.DeploymentSpec{
				Replicas: int32Ptr(specReplicas),
			},
			Status: appsv1.DeploymentStatus{
				ObservedGeneration: observedGen,
				Replicas:           statusReplicas,
				UpdatedReplicas:    updated,
				ReadyReplicas:      ready,
				AvailableReplicas:  available,
				Conditions:         conditions,
			},
		}
	}

	t.Run("returns nil when deployment rollout is complete", func(t *testing.T) {
		cs := fake.NewSimpleClientset(makeDeployment(1, 1, 1, 1, 1, 1, 1))
		err := waitForDeploymentRollout(context.Background(), cs, "meshery", MesheryNamespace, 10*time.Millisecond, 200*time.Millisecond)
		if err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
	})

	t.Run("times out when old replica is running during incomplete upgrade", func(t *testing.T) {
		cs := fake.NewSimpleClientset(makeDeployment(2, 2, 1, 2, 1, 1, 1))
		err := waitForDeploymentRollout(context.Background(), cs, "meshery", MesheryNamespace, 10*time.Millisecond, 60*time.Millisecond)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected context.DeadlineExceeded, got %v", err)
		}
	})

	t.Run("waits until ObservedGeneration catches up and rollout finishes", func(t *testing.T) {
		cs := fake.NewSimpleClientset()
		attempts := 0
		cs.PrependReactor("get", "deployments", func(action k8stesting.Action) (bool, runtime.Object, error) {
			attempts++
			if attempts < 3 {
				return true, makeDeployment(2, 1, 1, 1, 1, 1, 1), nil
			}
			return true, makeDeployment(2, 2, 1, 1, 1, 1, 1), nil
		})

		err := waitForDeploymentRollout(context.Background(), cs, "meshery", MesheryNamespace, 10*time.Millisecond, 200*time.Millisecond)
		if err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
		if attempts < 3 {
			t.Fatalf("expected at least 3 polls, got %d", attempts)
		}
	})

	t.Run("fails fast on ProgressDeadlineExceeded", func(t *testing.T) {
		dep := makeDeployment(2, 2, 1, 2, 1, 1, 1, appsv1.DeploymentCondition{
			Type:    appsv1.DeploymentProgressing,
			Status:  v1.ConditionFalse,
			Reason:  "ProgressDeadlineExceeded",
			Message: "ReplicaSet has timed out progressing.",
		})
		cs := fake.NewSimpleClientset(dep)
		err := waitForDeploymentRollout(context.Background(), cs, "meshery", MesheryNamespace, 10*time.Millisecond, time.Second)
		if err == nil {
			t.Fatal("expected progress deadline error, got nil")
		}
		if !strings.Contains(err.Error(), "progress deadline") {
			t.Fatalf("expected progress deadline error, got %v", err)
		}
	})

	t.Run("waits while deployment is not found and succeeds once ready", func(t *testing.T) {
		cs := fake.NewSimpleClientset()
		attempts := 0
		cs.PrependReactor("get", "deployments", func(action k8stesting.Action) (bool, runtime.Object, error) {
			attempts++
			if attempts < 3 {
				return true, nil, apierrors.NewNotFound(appsv1.Resource("deployments"), "meshery")
			}
			return true, makeDeployment(1, 1, 1, 1, 1, 1, 1), nil
		})

		err := waitForDeploymentRollout(context.Background(), cs, "meshery", MesheryNamespace, 10*time.Millisecond, 200*time.Millisecond)
		if err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
	})

	t.Run("returns error for nil client without panicking", func(t *testing.T) {
		if err := waitForDeploymentRollout(context.Background(), nil, "meshery", MesheryNamespace, 10*time.Millisecond, 50*time.Millisecond); err == nil {
			t.Fatal("expected error for nil client, got nil")
		}
	})
}
