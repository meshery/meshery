package selector

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/meshmodel/registry"
)

// TestGetDefinitionSurfacesRegistryErrors pins that a datastore failure while
// looking a component up is reported as such. Discarding it turned every
// registry error into "could not find component", which is indistinguishable
// from a design that references an unregistered kind.
func TestGetDefinitionSurfacesRegistryErrors(t *testing.T) {
	db, err := database.New(database.Options{
		Engine:   database.SQLITE,
		Filename: filepath.Join(t.TempDir(), "registry.db"),
	})
	if err != nil {
		t.Fatalf("failed to open a database: %v", err)
	}

	reg, err := registry.NewRegistryManager(&db)
	if err != nil {
		t.Fatalf("failed to build a registry manager: %v", err)
	}

	// Closing the datastore makes every following registry read fail, the way
	// a locked or shut-down database does in production.
	if err := db.DBClose(); err != nil {
		t.Fatalf("failed to close the database: %v", err)
	}

	s := New(reg)
	_, err = s.GetDefinition("Pod", "v1.32.0", "kubernetes", "v1", true)
	if err == nil {
		t.Fatal("expected an error from a closed registry")
	}
	if !strings.Contains(err.Error(), "failed to look up component") {
		t.Fatalf("error does not name the lookup that failed: %v", err)
	}
	if !strings.Contains(err.Error(), "database is closed") {
		t.Fatalf("registry error was lost; got: %v", err)
	}
}

// TestGetDefinitionDoesNotWriteToStdout ensures component lookups stay silent:
// this runs for every component in every design, so debug output would flood
// server logs. An empty model name returns before the registry is consulted.
func TestGetDefinitionDoesNotWriteToStdout(t *testing.T) {
	s := New(nil)

	out := captureSelectorStdout(t, func() {
		_, _ = s.GetDefinition("Pod", "v1.32.0", "", "v1", false)
	})

	if out != "" {
		t.Fatalf("GetDefinition wrote to stdout: %q", out)
	}
}

// captureSelectorStdout replaces the process-wide os.Stdout. Tests that use it
// must not call t.Parallel, or the capture can pick up unrelated output.
func captureSelectorStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Errorf("close pipe reader: %v", err)
		}
	}()
	os.Stdout = w
	defer func() { os.Stdout = old }()

	fn()
	if err := w.Close(); err != nil {
		t.Fatalf("close pipe: %v", err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read pipe: %v", err)
	}
	return string(out)
}
