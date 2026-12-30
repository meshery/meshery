package selector

import (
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
