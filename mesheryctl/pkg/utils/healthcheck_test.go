package utils

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/spf13/viper"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/apimachinery/pkg/version"
	k8sfake "k8s.io/client-go/kubernetes/fake"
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

// TestCheckNamespaceDeletedWithClient pins the namespace wait used when a
// client is already in hand: it polls the given clientset until the namespace
// is gone, and reports a timeout or an API failure as not deleted.
func TestCheckNamespaceDeletedWithClient(t *testing.T) {
	previousInterval, previousTimeout := namespaceDeletionPollInterval, namespaceDeletionTimeout
	t.Cleanup(func() {
		namespaceDeletionPollInterval, namespaceDeletionTimeout = previousInterval, previousTimeout
	})
	namespaceDeletionPollInterval = time.Millisecond

	terminating := corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: MesheryNamespace},
		Status:     corev1.NamespaceStatus{Phase: corev1.NamespaceTerminating},
	}

	t.Run("keeps polling the given client until the namespace is gone", func(t *testing.T) {
		namespaceDeletionTimeout = 5 * time.Second
		kube := k8sfake.NewClientset()
		polls := 0
		kube.PrependReactor("list", "namespaces", func(k8stesting.Action) (bool, runtime.Object, error) {
			polls++
			if polls < 3 {
				return true, &corev1.NamespaceList{Items: []corev1.Namespace{terminating}}, nil
			}
			return true, &corev1.NamespaceList{}, nil
		})

		deleted, err := CheckNamespaceDeletedWithClient(kube, MesheryNamespace)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !deleted {
			t.Fatal("expected the namespace to be reported deleted")
		}
		if polls != 3 {
			t.Fatalf("expected 3 polls through the given client, got %d", polls)
		}
	})

	t.Run("reports a namespace that outlives the timeout as not deleted", func(t *testing.T) {
		namespaceDeletionTimeout = 20 * time.Millisecond
		kube := k8sfake.NewClientset(terminating.DeepCopy())

		deleted, err := CheckNamespaceDeletedWithClient(kube, MesheryNamespace)
		if !wait.Interrupted(err) {
			t.Fatalf("expected a timeout error, got %v", err)
		}
		if deleted {
			t.Fatal("a namespace still present must not be reported deleted")
		}
	})

	t.Run("returns the API error", func(t *testing.T) {
		namespaceDeletionTimeout = 5 * time.Second
		listErr := errors.New("connection refused")
		kube := k8sfake.NewClientset()
		kube.PrependReactor("list", "namespaces", func(k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, listErr
		})

		deleted, err := CheckNamespaceDeletedWithClient(kube, MesheryNamespace)
		if !errors.Is(err, listErr) {
			t.Fatalf("expected the list error, got %v", err)
		}
		if deleted {
			t.Fatal("a failed wait must not report the namespace deleted")
		}
	})

	t.Run("returns an error instead of panicking on a nil client", func(t *testing.T) {
		namespaceDeletionTimeout = 5 * time.Second

		var (
			deleted bool
			err     error
		)
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("expected an error for a nil client, got panic: %v", r)
				}
			}()
			deleted, err = CheckNamespaceDeletedWithClient(nil, MesheryNamespace)
		}()

		if err == nil {
			t.Fatal("expected an error for a nil client")
		}
		if deleted {
			t.Fatal("a nil client must not report the namespace deleted")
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
