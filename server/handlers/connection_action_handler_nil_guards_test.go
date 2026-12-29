package handlers

import (
	stderrors "errors"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/errors"
)

// TestHandlerFlushMeshSyncForContext_NilPersisterReturnsErrObtainDatabaseHandler
// pins the nil-persister guard inside the flush helper used by the
// flushMeshsync connection action. Without the guard,
// FlushMeshSyncResourcesForCluster would panic on a gorm call against a nil
// DB handle instead of returning a clean meshkit error.
func TestHandlerFlushMeshSyncForContext_NilPersisterReturnsErrObtainDatabaseHandler(t *testing.T) {
	h := &Handler{}
	provider := &mockNilPersisterProvider{}
	serverID := uuid.Must(uuid.NewV4())
	k8sCtx := models.K8sContext{
		ID:                 "test-context",
		KubernetesServerID: &serverID,
	}

	err := h.flushMeshSyncForContext(provider, k8sCtx)
	if err == nil {
		t.Fatal("expected error from nil persister, got nil")
	}

	var mkErr *errors.Error
	if !stderrors.As(err, &mkErr) {
		t.Fatalf("expected a meshkit error, got: %T %v", err, err)
	}
	if mkErr.Code != ErrObtainDatabaseHandlerCode {
		t.Errorf("code = %q, want %q", mkErr.Code, ErrObtainDatabaseHandlerCode)
	}
}

// TestHandlerFlushMeshSyncForContext_NilServerIDReturnsNil pins that a context
// with no cluster identifier is a no-op rather than an error - the pre-guard
// scope matches the original handler closure.
func TestHandlerFlushMeshSyncForContext_NilServerIDReturnsNil(t *testing.T) {
	h := &Handler{}
	provider := &mockNilPersisterProvider{}
	k8sCtx := models.K8sContext{ID: "test-context"} // KubernetesServerID nil

	if err := h.flushMeshSyncForContext(provider, k8sCtx); err != nil {
		t.Fatalf("expected nil, got: %v", err)
	}
}
