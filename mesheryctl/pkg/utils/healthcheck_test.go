package utils

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"k8s.io/apimachinery/pkg/version"
)

// useFakeKubeconfig isolates Kubernetes client discovery to a temporary kubeconfig
// pointing at serverURL (or a closed local endpoint if serverURL is empty).
func useFakeKubeconfig(t *testing.T, serverURL string) {
	t.Helper()
	if serverURL == "" {
		serverURL = "http://127.0.0.1:1"
	}
	kubeconfig := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- cluster:
    server: %s
  name: fake-cluster
contexts:
- context:
    cluster: fake-cluster
    user: fake-user
  name: fake-context
current-context: fake-context
users:
- name: fake-user
  user:
    token: fake-token
`, serverURL)

	kubeconfigPath := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(kubeconfigPath, []byte(kubeconfig), 0o600); err != nil {
		t.Fatalf("failed to write fake kubeconfig: %v", err)
	}
	t.Setenv("KUBECONFIG", kubeconfigPath)
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	t.Setenv("KUBERNETES_SERVICE_PORT", "")
}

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
}

func TestGetK8sVersion(t *testing.T) {
	for _, tt := range versionCheck {
		t.Run(tt.version, func(t *testing.T) {
			if got, _ := getK8sVersion(tt.version); got != tt.expected {
				t.Errorf("getK8sVersion() = %v, want %v", got, tt.expected)
			}
		})
	}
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
	useFakeKubeconfig(t, "")
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")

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
	useFakeKubeconfig(t, "")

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
	useFakeKubeconfig(t, "")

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

		tempConfig := filepath.Join(t.TempDir(), "config.yaml")
		viper.Reset()
		t.Cleanup(func() { viper.Reset() })
		viper.SetConfigFile(tempConfig)
		viper.Set("contexts.local.endpoint", server.URL)
		viper.Set("current-context", "local")

		transport := &trackingTransport{base: http.DefaultTransport}
		previousTransport := http.DefaultClient.Transport
		http.DefaultClient.Transport = transport
		t.Cleanup(func() { http.DefaultClient.Transport = previousTransport })

		running, err := IsMesheryRunning("docker")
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

		tempConfig := filepath.Join(t.TempDir(), "config.yaml")
		viper.Reset()
		t.Cleanup(func() { viper.Reset() })
		viper.SetConfigFile(tempConfig)
		viper.Set("contexts.local.endpoint", server.URL)
		viper.Set("current-context", "local")

		transport := &trackingTransport{base: http.DefaultTransport}
		previousTransport := http.DefaultClient.Transport
		http.DefaultClient.Transport = transport
		t.Cleanup(func() { http.DefaultClient.Transport = previousTransport })

		_, _ = IsMesheryRunning("invalid-platform")

		if transport.body == nil || !transport.body.closed {
			t.Fatal("expected the health-check response body to be closed on non-200 response")
		}
	})
}
