package helpers

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/gofrs/uuid"
	_models "github.com/meshery/meshkit/models/meshmodel/core/v1beta1"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/v1alpha3/relationship"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta1/model"
	modelv1beta2 "github.com/meshery/schemas/models/v1beta2/model"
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
		Model: &modelv1beta2.ModelDefinition{
			Name:  "kubernetes",
			Model: modelv1beta2.Model{Version: "v1.32.0"},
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

	logFile := filepath.Join(t.TempDir(), "registry.log")
	viper.Set("REGISTRY_LOG_FILE", logFile)
	t.Cleanup(func() {
		viper.Set("REGISTRY_LOG_FILE", "")
	})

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

	if err := WriteLogsToFiles(); err != nil {
		t.Fatalf("WriteLogsToFiles: %v", err)
	}
	logContent, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	log := string(logContent)
	if !strings.Contains(log, host+" failed to register") {
		t.Fatalf("log missing host header, got:\n%s", log)
	}
	if !strings.Contains(log, componentName+" (Attempt 2): register failed") {
		t.Fatalf("log missing component attempt count, got:\n%s", log)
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

	if err := WriteLogsToFiles(); err != nil {
		t.Fatalf("WriteLogsToFiles: %v", err)
	}

	componentName := "[ kubernetes v1.32.0 ]( Pod )"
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
		if attempts.Component[componentName].Attempt != workers {
			t.Fatalf("host %s component attempts = %d, want %d", host, attempts.Component[componentName].Attempt, workers)
		}
		if attempts.Model["kubernetes"].Attempt != workers {
			t.Fatalf("host %s model attempts = %d, want %d", host, attempts.Model["kubernetes"].Attempt, workers)
		}

		msg, err := FailedMsgCompute("", host)
		if err != nil {
			t.Fatalf("FailedMsgCompute for %s: %v", host, err)
		}
		want := "Failed to import 1 models 1 components"
		if msg != want {
			t.Fatalf("FailedMsgCompute(%s) = %q, want %q", host, msg, want)
		}
	}

	logContent, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	log := string(logContent)
	for _, kind := range hosts {
		host := registry.HostnameToPascalCase(kind)
		if !strings.Contains(log, host+" failed to register") {
			t.Fatalf("log missing host %s header, got:\n%s", host, log)
		}
		wantLine := componentName + " (Attempt " + strconv.Itoa(workers) + "): register failed"
		if !strings.Contains(log, wantLine) {
			t.Fatalf("log missing attempt count for %s, want %q in:\n%s", host, wantLine, log)
		}
	}
}

func TestWriteLogsToFilesIncludesModelFailures(t *testing.T) {
	resetLogHandler(t)

	logFile := filepath.Join(t.TempDir(), "registry.log")
	viper.Set("REGISTRY_LOG_FILE", logFile)
	t.Cleanup(func() {
		viper.Set("REGISTRY_LOG_FILE", "")
	})

	registryLogMu.Lock()
	LogHandler.RegisterAttempts = map[string]*EntityTypeCountWithErrors{
		"registry.example": {
			Model: map[string]EntityErrorCount{
				"bad-model": {Attempt: 1, Error: errors.New("model rejected")},
			},
		},
	}
	registryLogMu.Unlock()

	if err := WriteLogsToFiles(); err != nil {
		t.Fatalf("WriteLogsToFiles: %v", err)
	}

	logContent, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	log := string(logContent)
	if !strings.Contains(log, "registry.example failed to register") {
		t.Fatalf("log missing host header, got:\n%s", log)
	}
	if !strings.Contains(log, "  Models:\n") {
		t.Fatalf("log missing Models header, got:\n%s", log)
	}
	if !strings.Contains(log, "bad-model (Attempt 1): model rejected") {
		t.Fatalf("log dropped the model failure, got:\n%s", log)
	}
	for _, header := range []string{"Components", "Relationships", "Policies", "Registry"} {
		if strings.Contains(log, "  "+header+":\n") {
			t.Fatalf("log has an empty %s header for a host that only failed on models, got:\n%s", header, log)
		}
	}
}

func TestWriteLogsToFilesWritesEveryEntityType(t *testing.T) {
	resetLogHandler(t)

	logFile := filepath.Join(t.TempDir(), "registry.log")
	viper.Set("REGISTRY_LOG_FILE", logFile)
	t.Cleanup(func() {
		viper.Set("REGISTRY_LOG_FILE", "")
	})

	relationshipID := uuid.Must(uuid.NewV4())
	registryLogMu.Lock()
	LogHandler.RegisterAttempts = map[string]*EntityTypeCountWithErrors{
		"registry.example": {
			Model: map[string]EntityErrorCount{
				"bad-model": {Attempt: 2, Error: errors.New("model rejected")},
			},
			Component: map[string]EntityErrorCount{
				"bad-component": {Attempt: 1, Error: errors.New("component rejected")},
			},
			Relationship: map[uuid.UUID]EntityErrorCount{
				relationshipID: {Attempt: 1, Error: errors.New("relationship rejected")},
			},
			Registry: map[string]EntityErrorCount{
				"registry.example": {Attempt: 1},
			},
		},
	}
	registryLogMu.Unlock()

	if err := WriteLogsToFiles(); err != nil {
		t.Fatalf("WriteLogsToFiles: %v", err)
	}

	logContent, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	log := string(logContent)
	for _, want := range []string{
		"  Components:\n",
		"bad-component (Attempt 1): component rejected",
		"  Models:\n",
		"bad-model (Attempt 2): model rejected",
		"  Relationships:\n",
		relationshipID.String() + " (Attempt 1): relationship rejected",
		"  Registry:\n",
		"registry.example (Attempt 1): no error recorded",
	} {
		if !strings.Contains(log, want) {
			t.Fatalf("log is missing %q, got:\n%s", want, log)
		}
	}
	if strings.Contains(log, "  Policies:\n") {
		t.Fatalf("log has a Policies header for an entity type that did not fail, got:\n%s", log)
	}
}
