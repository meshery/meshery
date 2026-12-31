package handlers

import (
	stderrors "errors"
	"testing"

	"github.com/meshery/meshkit/errors"
)

// TestLoadExtensionPlugin_NilPersisterReturnsErrObtainDatabaseHandler pins the
// fail-fast nil-persister guard added to loadExtensionPlugin. Without the
// guard, a nil GenericPersister would be handed to the plugin as DBHandler and
// panic inside the plugin binary on its first DB call.
func TestLoadExtensionPlugin_NilPersisterReturnsErrObtainDatabaseHandler(t *testing.T) {
	h := &Handler{}
	provider := &mockNilPersisterProvider{}

	err := h.loadExtensionPlugin("/nonexistent/path/not-a-plugin.so", provider)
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
