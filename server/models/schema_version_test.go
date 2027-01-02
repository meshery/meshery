package models

import (
	"testing"

	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/schemas/models/v1beta3"
	"github.com/meshery/schemas/models/v1beta3/environment"
)

// The schema version is not stored, so an update has to set it on what it
// returns. The API contract suite cannot check this for environments: the spec
// documents a page as the response of PUT /api/environments/{environmentId}.
func TestUpdatesReturnTheSchemaVersion(t *testing.T) {
	db := newMigratedDB(t)

	t.Run("environment", func(t *testing.T) {
		ep := &EnvironmentPersister{DB: db}
		env := &environment.Environment{Name: "staging", OrganizationID: mustUUID(t)}
		if _, err := ep.SaveEnvironment(env); err != nil {
			t.Fatalf("SaveEnvironment: %v", err)
		}
		provider := &DefaultLocalProvider{EnvironmentPersister: ep}
		updated, err := provider.UpdateEnvironment(nil, &environment.EnvironmentPayload{Name: "production"}, env.ID.String())
		if err != nil {
			t.Fatalf("UpdateEnvironment: %v", err)
		}
		if updated.Name != "production" || updated.SchemaVersion != environmentSchemaVersion {
			t.Errorf("updated environment = %q with schemaVersion %q, want %q with %q", updated.Name, updated.SchemaVersion, "production", environmentSchemaVersion)
		}
	})

	t.Run("connection", func(t *testing.T) {
		cp := &ConnectionPersister{DB: db}
		conn, err := cp.SaveConnection(&connections.Connection{Name: "grafana", Kind: "grafana", Status: connections.REGISTERED})
		if err != nil {
			t.Fatalf("SaveConnection: %v", err)
		}
		provider := &DefaultLocalProvider{ConnectionPersister: cp}
		updated, err := provider.UpdateConnectionById("", &connections.ConnectionPayload{Status: connections.CONNECTED}, conn.ID.String())
		if err != nil {
			t.Fatalf("UpdateConnectionById: %v", err)
		}
		if updated.Status != connections.CONNECTED || updated.SchemaVersion != v1beta3.ConnectionSchemaVersion {
			t.Errorf("updated connection = %q with schemaVersion %q, want %q with %q", updated.Status, updated.SchemaVersion, connections.CONNECTED, v1beta3.ConnectionSchemaVersion)
		}
	})
}
