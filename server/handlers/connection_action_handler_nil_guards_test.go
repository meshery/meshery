package handlers

import (
	stderrors "errors"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/errors"
)

// TestFlushMeshSyncForContext_NilPersisterReturnsErrObtainDatabaseHandler pins
// the nil-persister guard inside the flush helper used by the flushMeshsync
// connection action. Without the guard, FlushMeshSyncResourcesForCluster would
// panic on a gorm call against a nil DB handle instead of returning a clean
// meshkit error that names the k8s context and server. Regression for #27464.
func TestFlushMeshSyncForContext_NilPersisterReturnsErrObtainDatabaseHandler(t *testing.T) {
	provider := &mockNilPersisterProvider{}
	serverID := uuid.Must(uuid.NewV4())
	k8sCtx := models.K8sContext{
		Name:               "prod-east",
		Server:             "https://api.prod.example.com",
		ID:                 "test-context",
		KubernetesServerID: &serverID,
	}

	err := flushMeshSyncForContext(provider, k8sCtx)
	if err == nil {
		t.Fatal("expected error from nil persister, got nil")
	}

	var mkErr *errors.Error
	if !stderrors.As(err, &mkErr) {
		t.Fatalf("expected a meshkit error in the chain, got: %T %v", err, err)
	}
	if mkErr.Code != ErrObtainDatabaseHandlerCode {
		t.Errorf("code = %q, want %q", mkErr.Code, ErrObtainDatabaseHandlerCode)
	}
	if !strings.Contains(err.Error(), k8sCtx.Name) {
		t.Errorf("expected error to name k8s context %q, got: %s", k8sCtx.Name, err.Error())
	}
	if !strings.Contains(err.Error(), k8sCtx.Server) {
		t.Errorf("expected error to name server %q, got: %s", k8sCtx.Server, err.Error())
	}
}

// TestFlushMeshSyncForContext_NilServerIDReturnsNil pins that a context with
// no cluster identifier is a no-op rather than an error - the pre-guard scope
// matches the original handler closure.
func TestFlushMeshSyncForContext_NilServerIDReturnsNil(t *testing.T) {
	provider := &mockNilPersisterProvider{}
	k8sCtx := models.K8sContext{ID: "test-context"} // KubernetesServerID nil

	if err := flushMeshSyncForContext(provider, k8sCtx); err != nil {
		t.Fatalf("expected nil, got: %v", err)
	}
}
