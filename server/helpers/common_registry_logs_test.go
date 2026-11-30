package helpers

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/gofrs/uuid"
	_models "github.com/meshery/meshkit/models/meshmodel/core/v1beta1"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta3/component"
	"github.com/spf13/viper"
)

func resetLogHandler(t *testing.T) {
	t.Helper()
	registryLogMu.Lock()
	previous := LogHandler
	LogHandler = logRegistryHandler{
		NonImportModel:   make(map[string]_models.EntitySummary),
		RegisterAttempts: make(map[string]*EntityTypeCountWithErrors),
	}
	registryLogMu.Unlock()
	t.Cleanup(func() {
		registryLogMu.Lock()
		LogHandler = previous
		registryLogMu.Unlock()
	})
}

func testComponent(name string) *component.ComponentDefinition {
	return &component.ComponentDefinition{
		DisplayName: name,
		Model: &model.ModelDefinition{
			Name:  "kubernetes",
			Model: model.Model{Version: "v1.32.0"},
		},
		Component: component.Component{Schema: "{}"},
	}
}

func testRelationship(name string) *relationship.RelationshipDefinition {
	return &relationship.RelationshipDefinition{
		ID:    uuid.Must(uuid.NewV4()),
		Model: model.ModelReference{Name: name},
	}
}

func TestHandleErrorCountsFirstFailureOnce(t *testing.T) {
	resetLogHandler(t)

	conn := connection.Connection{Kind: "kubernetes"}
	regErr := errors.New("register failed")
	comp := testComponent("Pod")
	rel := testRelationship("kubernetes")
	host := registry.HostnameToPascalCase(conn.Kind)

	HandleError(conn, comp, regErr, true, false)
	HandleError(conn, comp, regErr, true, false)
	HandleError(conn, rel, regErr, false, false)
	HandleError(conn, rel, regErr, false, false)
	HandleError(conn, testComponent("Service"), regErr, false, true)

	summary := LogHandler.NonImportModel[host]
	if summary.Components != 2 {
		t.Fatalf("component summary = %d, want 2", summary.Components)
	}
	if summary.Relationships != 1 {
		t.Fatalf("relationship summary = %d, want 1", summary.Relationships)
	}
	if summary.Models != 1 {
		t.Fatalf("model summary = %d, want 1", summary.Models)
	}

	attempts := LogHandler.RegisterAttempts[host]
	componentName := "[ kubernetes v1.32.0 ]( Pod )"
	if attempts.Component[componentName].Attempt != 2 {
		t.Fatalf("component attempts = %d, want 2", attempts.Component[componentName].Attempt)
	}
	if attempts.Relationship[rel.GetID()].Attempt != 2 {
		t.Fatalf("relationship attempts = %d, want 2", attempts.Relationship[rel.GetID()].Attempt)
	}
	if attempts.Model["kubernetes"].Attempt != 2 {
		t.Fatalf("model attempts = %d, want 2", attempts.Model["kubernetes"].Attempt)
	}
	if attempts.Registry[host].Attempt != 1 {
		t.Fatalf("registry attempts = %d, want 1", attempts.Registry[host].Attempt)
	}

	msg, err := FailedMsgCompute("", host)
	if err != nil {
		t.Fatalf("FailedMsgCompute: %v", err)
	}
	want := "Failed to import 1 models 2 components 1 relationships"
	if msg != want {
		t.Fatalf("FailedMsgCompute() = %q, want %q", msg, want)
	}
}

func TestHandleErrorConcurrentRegistration(t *testing.T) {
	resetLogHandler(t)

	logFile := filepath.Join(t.TempDir(), "registry.log")
	viper.Set("REGISTRY_LOG_FILE", logFile)
	t.Cleanup(func() {
		viper.Set("REGISTRY_LOG_FILE", "")
	})

	const workers = 32
	var wg sync.WaitGroup
	regErr := errors.New("register failed")
	hosts := []string{"kubernetes", "artifacthub.meshery.io"}

	for _, kind := range hosts {
		kind := kind
		conn := connection.Connection{Kind: kind}
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				HandleError(conn, testComponent("Pod"), regErr, true, false)
				if err := WriteLogsToFiles(); err != nil {
					t.Errorf("WriteLogsToFiles: %v", err)
				}
				if _, err := FailedMsgCompute("", registry.HostnameToPascalCase(kind)); err != nil {
					t.Errorf("FailedMsgCompute: %v", err)
				}
			}()
		}
	}
	wg.Wait()

	for _, kind := range hosts {
		host := registry.HostnameToPascalCase(kind)
		summary := LogHandler.NonImportModel[host]
		if summary.Components != 1 {
			t.Fatalf("host %s component summary = %d, want 1", host, summary.Components)
		}
		if summary.Models != 1 {
			t.Fatalf("host %s model summary = %d, want 1", host, summary.Models)
		}
		attempts := LogHandler.RegisterAttempts[host]
		if attempts.Component["[ kubernetes v1.32.0 ]( Pod )"].Attempt != workers {
			t.Fatalf("host %s component attempts = %d, want %d", host, attempts.Component["[ kubernetes v1.32.0 ]( Pod )"].Attempt, workers)
		}
		if attempts.Model["kubernetes"].Attempt != workers {
			t.Fatalf("host %s model attempts = %d, want %d", host, attempts.Model["kubernetes"].Attempt, workers)
		}
	}
}
