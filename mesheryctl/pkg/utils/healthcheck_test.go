package utils

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/docker/compose/v2/pkg/api"
	dockerclient "github.com/docker/docker/client"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	meshkitkube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/spf13/viper"
	"k8s.io/apimachinery/pkg/version"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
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

// startFakeKubeAPI serves each Kubernetes API path in routes with its JSON
// body, answers any other path with 404, and points KUBECONFIG at the server.
// The checks below would otherwise read the machine's current kube context
// and query whatever cluster it names, so their result would depend on the
// machine and they would send requests to a developer's real cluster.
func startFakeKubeAPI(t *testing.T, routes map[string]string) *atomic.Int32 {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[r.URL.Path]
		if !ok || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	UseFakeKubeconfig(t, server.URL)
	return &requests
}

// useUnreachableKubeAPI points KUBECONFIG at a closed port, so every
// Kubernetes request fails the way it does on a machine with no cluster.
func useUnreachableKubeAPI(t *testing.T) {
	t.Helper()
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	UseFakeKubeconfig(t, server.URL)
}

const (
	mesheryPodsPath        = "/api/v1/namespaces/meshery/pods"
	mesheryDeploymentsPath = "/apis/apps/v1/namespaces/meshery/deployments"
	namespacesPath         = "/api/v1/namespaces"
)

// Verify all healthcheck scenarios are isolated even with a working ambient
// kubeconfig. The ambient fixture is independent of UseFakeKubeconfig.
func TestUseFakeKubeconfigIsolatesAmbientConfig(t *testing.T) {
	var ambientRequests atomic.Int32
	ambient := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ambientRequests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case mesheryPodsPath:
			_, _ = io.WriteString(w, `{"apiVersion":"v1","kind":"PodList","items":[{"status":{"phase":"Running"}}]}`)
		case mesheryDeploymentsPath:
			_, _ = io.WriteString(w, `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[{"metadata":{"name":"meshery-operator"}}]}`)
		case namespacesPath:
			_, _ = io.WriteString(w, `{"apiVersion":"v1","kind":"NamespaceList","items":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ambient.Close)

	ambientConfig := filepath.Join(t.TempDir(), "ambient-kubeconfig")
	if err := os.WriteFile(ambientConfig, []byte(`apiVersion: v1
kind: Config
clusters:
- name: ambient
  cluster:
    server: `+ambient.URL+`
contexts:
- name: ambient
  context:
    cluster: ambient
    user: ambient
current-context: ambient
users:
- name: ambient
  user: {}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KUBECONFIG", ambientConfig)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")

	// Positive control: the ambient cluster is usable and really receives a request.
	if running, err := AreAllPodsRunning(); err != nil || !running || ambientRequests.Load() == 0 {
		t.Fatalf("ambient control did not reach the running cluster: running=%v, err=%v, requests=%d", running, err, ambientRequests.Load())
	}
	ambientRequests.Store(0)
	t.Setenv("KUBERNETES_SERVICE_HOST", "127.0.0.1")
	t.Setenv("KUBERNETES_SERVICE_PORT", "1")

	for _, tc := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"pods", TestAreAllPodsRunning},
		{"components", TestAreMesheryComponentsRunning},
		{"namespace", TestCheckMesheryNsDelete},
	} {
		t.Run(tc.name, tc.run)
		if got := ambientRequests.Load(); got != 0 {
			t.Fatalf("%s: ambient API received %d requests, want zero", tc.name, got)
		}
		if os.Getenv("KUBECONFIG") != ambientConfig || os.Getenv("KUBERNETES_SERVICE_HOST") != "127.0.0.1" || os.Getenv("KUBERNETES_SERVICE_PORT") != "1" {
			t.Fatalf("%s: ambient configuration was not restored after the subtest", tc.name)
		}
	}
}

func TestAreMesheryComponentsRunning(t *testing.T) {
	t.Run("docker without a reachable daemon reports not running", func(t *testing.T) {
		IsolateMesheryHome(t)
		t.Setenv("DOCKER_CONTEXT", "")
		t.Setenv("DOCKER_CONFIG", t.TempDir())
		// Not under t.TempDir: past the platform's unix socket path limit (about
		// 104 to 108 bytes) the Docker CLI library calls os.Exit, which kills the
		// whole test binary without naming a test.
		t.Setenv("DOCKER_HOST", "unix:///nonexistent/no-docker.sock")
		// Ps loads the compose file before it contacts Docker, so a missing
		// file would fail the check without ever trying the socket.
		composeFile := filepath.Join(t.TempDir(), "meshery.yaml")
		if err := os.WriteFile(composeFile, []byte("services:\n  meshery:\n    image: meshery/meshery:stable-latest\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		previousComposeFile := DockerComposeFile
		DockerComposeFile = composeFile
		t.Cleanup(func() { DockerComposeFile = previousComposeFile })

		running, err := AreMesheryComponentsRunning("docker")
		if running {
			t.Error("expected Meshery components not to be running")
		}
		if !dockerclient.IsErrConnectionFailed(err) {
			t.Errorf("expected a Docker connection failure, got %v", err)
		}
	})

	t.Run("kubernetes without a reachable cluster reports not running", func(t *testing.T) {
		useUnreachableKubeAPI(t)

		running, err := AreMesheryComponentsRunning("kubernetes")
		if running {
			t.Error("expected Meshery components not to be running")
		}
		if err == nil {
			t.Error("expected an error when the cluster is unreachable")
		}
	})

	t.Run("kubernetes reads the cluster named by KUBECONFIG", func(t *testing.T) {
		requests := startFakeKubeAPI(t, map[string]string{
			mesheryDeploymentsPath: `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[{"metadata":{"name":"meshery-operator","namespace":"meshery"}}]}`,
		})

		running, err := AreMesheryComponentsRunning("kubernetes")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !running {
			t.Error("expected a deployment named meshery-operator to be reported running")
		}
		if requests.Load() == 0 {
			t.Error("expected a request to reach the cluster selected by KUBECONFIG")
		}
	})

	t.Run("kubernetes without Meshery installed reports not running", func(t *testing.T) {
		startFakeKubeAPI(t, map[string]string{
			mesheryDeploymentsPath: `{"apiVersion":"apps/v1","kind":"DeploymentList","items":[]}`,
		})

		running, err := AreMesheryComponentsRunning("kubernetes")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if running {
			t.Error("expected a cluster with no Meshery deployments to be reported not running")
		}
	})
}

func TestAreAllPodsRunning(t *testing.T) {
	t.Run("without a reachable cluster", func(t *testing.T) {
		useUnreachableKubeAPI(t)

		running, err := AreAllPodsRunning()
		if running {
			t.Error("expected pods not to be reported running")
		}
		if err == nil {
			t.Error("expected an error when the cluster is unreachable")
		}
	})

	t.Run("every pod running", func(t *testing.T) {
		startFakeKubeAPI(t, map[string]string{
			mesheryPodsPath: `{"apiVersion":"v1","kind":"PodList","items":[
				{"metadata":{"name":"meshery-7d9c6b5f4-x2k8p","namespace":"meshery"},"status":{"phase":"Running"}},
				{"metadata":{"name":"meshery-operator-5f6d8c7b9-q4w7r","namespace":"meshery"},"status":{"phase":"Running"}}]}`,
		})

		running, err := AreAllPodsRunning()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !running {
			t.Error("expected all pods to be reported running")
		}
	})

	t.Run("one pod pending", func(t *testing.T) {
		startFakeKubeAPI(t, map[string]string{
			mesheryPodsPath: `{"apiVersion":"v1","kind":"PodList","items":[
				{"metadata":{"name":"meshery-7d9c6b5f4-x2k8p","namespace":"meshery"},"status":{"phase":"Running"}},
				{"metadata":{"name":"meshery-operator-5f6d8c7b9-q4w7r","namespace":"meshery"},"status":{"phase":"Pending"}}]}`,
		})

		running, err := AreAllPodsRunning()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if running {
			t.Error("expected a pending pod to stop all pods being reported running")
		}
	})
}

func TestCheckMesheryNsDelete(t *testing.T) {
	t.Run("without a reachable cluster", func(t *testing.T) {
		useUnreachableKubeAPI(t)

		deleted, err := CheckMesheryNsDelete()
		if deleted {
			t.Error("expected the namespace not to be reported deleted")
		}
		if err == nil {
			t.Error("expected an error when the cluster is unreachable")
		}
	})

	t.Run("meshery namespace absent", func(t *testing.T) {
		startFakeKubeAPI(t, map[string]string{
			namespacesPath: `{"apiVersion":"v1","kind":"NamespaceList","items":[
				{"metadata":{"name":"default"}},{"metadata":{"name":"kube-system"}}]}`,
		})

		deleted, err := CheckMesheryNsDelete()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !deleted {
			t.Error("expected the namespace to be reported deleted")
		}
	})

	t.Run("namespace is deleted while the public check waits", func(t *testing.T) {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != namespacesPath {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if requests.Add(1) == 1 {
				_, _ = io.WriteString(w, `{"apiVersion":"v1","kind":"NamespaceList","items":[{"metadata":{"name":"meshery"}}]}`)
				return
			}
			_, _ = io.WriteString(w, `{"apiVersion":"v1","kind":"NamespaceList","items":[]}`)
		}))
		t.Cleanup(server.Close)
		UseFakeKubeconfig(t, server.URL)

		deleted, err := CheckMesheryNsDelete()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !deleted {
			t.Error("expected the public check to report the deleted namespace")
		}
		if got := requests.Load(); got != 2 {
			t.Errorf("expected one request while present and one after deletion, got %d", got)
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
