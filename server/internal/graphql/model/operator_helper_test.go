package model_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/controllers"
	mesherykube "github.com/meshery/meshkit/utils/kubernetes"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// MockMesheryController is a mock implementation of controllers.IMesheryController
type MockMesheryController struct {
	Name    string
	Version string
	Status  controllers.MesheryControllerStatus
	Err     error // To simulate errors for methods that return error
}

func (m *MockMesheryController) GetName() string {
	return m.Name
}

func (m *MockMesheryController) GetVersion() (string, error) {
	return m.Version, m.Err
}

func (m *MockMesheryController) GetStatus() controllers.MesheryControllerStatus {
	return m.Status
}

func (m *MockMesheryController) GetEndpointForPort(portName string) (string, error) {
	return "", m.Err
}

func (m *MockMesheryController) GetPublicEndpoint() (string, error) {
	return "", m.Err
}

func (m *MockMesheryController) Deploy(force bool) error {
	return m.Err
}

func (m *MockMesheryController) Undeploy() error {
	return m.Err
}

func TestGetMeshSyncInfo_NilBroker(t *testing.T) {
	// Create a mock meshsync controller
	mockMeshsync := &MockMesheryController{
		Name:   "meshsync",
		Status: controllers.Connected, // Initial status for meshsync
	}

	// Create a logger
	// Assuming logger.SyslogLogFormat is a valid constant in the logger package.
	// If not, this might need adjustment (e.g., to logger.JSONLogFormat or leaving it default if possible)
	// For tests, sending output to io.Discard is common.
	log, err := logger.New("test", logger.Options{
		Format:   logger.SyslogLogFormat, // This might need to be logger.JSONLogFormat or another valid one
		LogLevel: int(logrus.ErrorLevel),
		Output:   io.Discard,
	})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	// Call GetMeshSyncInfo with a nil broker
	statusResult := model.GetMeshSyncInfo(mockMeshsync, nil, log)

	// Assert that the status is Unknown
	assert.Equal(t, model.Status(controllers.Unknown.String()), statusResult.Status)
	assert.Equal(t, "meshsync", statusResult.Name) // Also check if the name is correctly propagated
}

func TestGetMeshSyncInfo_BrokerEndpointError(t *testing.T) {
	// Create a mock meshsync controller
	mockMeshsync := &MockMesheryController{
		Name:   "meshsync",
		Status: controllers.Connected,
	}

	// Create a mock broker controller that will return an error for GetPublicEndpoint
	mockBroker := &MockMesheryController{
		Name:   "broker",
		Status: controllers.Connected,
		Err:    fmt.Errorf("mock public endpoint error"), // Configure GetPublicEndpoint to return this error
	}

	// Create a logger
	log, err := logger.New("test-broker-error", logger.Options{
		Format:   logger.SyslogLogFormat,
		LogLevel: int(logrus.ErrorLevel),
		Output:   io.Discard,
	})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	// Call GetMeshSyncInfo with the mock broker
	statusResult := model.GetMeshSyncInfo(mockMeshsync, mockBroker, log)

	// Assert that the status is Connected (without any endpoint appended)
	assert.Equal(t, model.Status(controllers.Connected.String()), statusResult.Status)
	assert.Equal(t, "meshsync", statusResult.Name) // Name should still be meshsync's name
	// Optionally, verify that no error was logged to t.Log or similar if the logger was configured for that
}

func TestGetMeshSyncInfo_NilMeshsync(t *testing.T) {
	// Create a logger
	// Assuming logger.SyslogLogFormat is a valid constant in the logger package.
	// If not, this might need adjustment (e.g., to logger.JSONLogFormat or leaving it default if possible)
	// For tests, sending output to io.Discard is common.
	log, err := logger.New("test", logger.Options{
		Format:   logger.SyslogLogFormat, // This might need to be logger.JSONLogFormat or another valid one
		LogLevel: int(logrus.ErrorLevel),
		Output:   io.Discard,
	})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}

	// Call GetMeshSyncInfo with a nil meshsync controller
	statusResult := model.GetMeshSyncInfo(nil, nil, log)

	// Assert that the status is Unknown and the name is empty
	assert.Equal(t, model.StatusUnknown, statusResult.Status)
	assert.Empty(t, statusResult.Name)
}

func TestGetOperator(t *testing.T) {
	newClient := func(t *testing.T, handler http.HandlerFunc) *mesherykube.Client {
		t.Helper()
		srv := httptest.NewServer(handler)
		t.Cleanup(srv.Close)
		cs, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL})
		if err != nil {
			t.Fatalf("failed to create clientset: %v", err)
		}
		return &mesherykube.Client{KubeClient: cs}
	}

	newDeployment := func(containers ...corev1.Container) *appsv1.Deployment {
		return &appsv1.Deployment{
			TypeMeta: metav1.TypeMeta{
				APIVersion: "apps/v1",
				Kind:       "Deployment",
			},
			ObjectMeta: metav1.ObjectMeta{
				Name:      "meshery-operator",
				Namespace: "meshery",
			},
			Spec: appsv1.DeploymentSpec{
				Template: corev1.PodTemplateSpec{
					Spec: corev1.PodSpec{
						Containers: containers,
					},
				},
			},
		}
	}

	t.Run("nil kubeclient returns error", func(t *testing.T) {
		name, version, err := model.GetOperator(nil)
		assert.Error(t, err)
		assert.Empty(t, name)
		assert.Empty(t, version)
	})

	t.Run("nil inner KubeClient returns error", func(t *testing.T) {
		name, version, err := model.GetOperator(&mesherykube.Client{})
		assert.Error(t, err)
		assert.Empty(t, name)
		assert.Empty(t, version)
	})

	t.Run("deployment not found returns empty without panic", func(t *testing.T) {
		client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(metav1.Status{
				TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"},
				Status:   metav1.StatusFailure,
				Reason:   metav1.StatusReasonNotFound,
				Code:     http.StatusNotFound,
			})
		})
		name, version, err := model.GetOperator(client)
		assert.NoError(t, err)
		assert.Empty(t, name)
		assert.Empty(t, version)
	})

	t.Run("non-NotFound API error is returned", func(t *testing.T) {
		client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(w).Encode(metav1.Status{
				TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"},
				Status:   metav1.StatusFailure,
				Reason:   metav1.StatusReasonInternalError,
				Code:     http.StatusInternalServerError,
				Message:  "apiserver unavailable",
			})
		})
		name, version, err := model.GetOperator(client)
		assert.Error(t, err)
		assert.Empty(t, name)
		assert.Empty(t, version)
	})

	imageTests := []struct {
		name        string
		containers  []corev1.Container
		wantVersion string
	}{
		{
			name:        "standard image with tag",
			containers:  []corev1.Container{{Name: "manager", Image: "meshery/meshery-operator:v0.7.0"}},
			wantVersion: "v0.7.0",
		},
		{
			name:        "untagged image does not panic",
			containers:  []corev1.Container{{Name: "manager", Image: "meshery/meshery-operator"}},
			wantVersion: "",
		},
		{
			name:        "empty image does not panic",
			containers:  []corev1.Container{{Name: "manager", Image: ""}},
			wantVersion: "",
		},
		{
			name:        "private registry with port and tag",
			containers:  []corev1.Container{{Name: "manager", Image: "localhost:5000/meshery/meshery-operator:v0.7.0"}},
			wantVersion: "v0.7.0",
		},
		{
			name:        "private registry with port and no tag",
			containers:  []corev1.Container{{Name: "manager", Image: "localhost:5000/meshery/meshery-operator"}},
			wantVersion: "",
		},
		{
			name:        "tag and digest",
			containers:  []corev1.Container{{Name: "manager", Image: "meshery/meshery-operator:v0.7.0@sha256:deadbeef"}},
			wantVersion: "v0.7.0",
		},
		{
			name:        "digest-only image",
			containers:  []corev1.Container{{Name: "manager", Image: "meshery/meshery-operator@sha256:deadbeef"}},
			wantVersion: "",
		},
		{
			name:        "private registry port with digest-only",
			containers:  []corev1.Container{{Name: "manager", Image: "localhost:5000/meshery/meshery-operator@sha256:deadbeef"}},
			wantVersion: "",
		},
		{
			name:        "trailing colon without tag",
			containers:  []corev1.Container{{Name: "manager", Image: "meshery/meshery-operator:"}},
			wantVersion: "",
		},
		{
			name:        "no manager container",
			containers:  []corev1.Container{{Name: "sidecar", Image: "meshery/sidecar:v1.0.0"}},
			wantVersion: "",
		},
	}

	for _, tt := range imageTests {
		t.Run(tt.name, func(t *testing.T) {
			dep := newDeployment(tt.containers...)
			client := newClient(t, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/apis/apps/v1/namespaces/meshery/deployments/meshery-operator", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(dep)
			})
			name, version, err := model.GetOperator(client)
			assert.NoError(t, err)
			assert.Equal(t, "meshery-operator", name)
			assert.Equal(t, tt.wantVersion, version)
		})
	}
}
