package handlers

import (
	"testing"

	"github.com/meshery/schemas/models/v1beta2/component"
	"github.com/meshery/schemas/models/v1beta2/model"
	design "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/stretchr/testify/require"
)

// TestMapModelRelatedDataSurfacesRegistryErrors pins that a registry failure in
// the name-only fallback lookup is returned, rather than being treated as "not
// found" and overwriting the component's metadata with zero values.
func TestMapModelRelatedDataSurfacesRegistryErrors(t *testing.T) {
	rm, db := newTestRegistryDB(t)
	// Closing the datastore makes every following registry read fail.
	require.NoError(t, db.DBClose())

	newComponent := func() *component.ComponentDefinition {
		comp := &component.ComponentDefinition{}
		comp.Component.Kind = "Comment"
		comp.Component.Version = "core.meshery.io/v1alpha1"
		comp.Format = component.JSON
		comp.Version = "v1.0.0"
		status := component.Enabled
		comp.Status = &status
		comp.Model = &model.ModelDefinition{Name: "meshery-core"}
		comp.Model.Model.Version = "v0.7.0"
		return comp
	}

	comp := newComponent()
	err := mapModelRelatedData(rm, &design.PatternFile{
		Components: []*component.ComponentDefinition{comp},
	})

	require.ErrorContains(t, err, "database is closed")
	require.Equal(t, newComponent(), comp)
}
