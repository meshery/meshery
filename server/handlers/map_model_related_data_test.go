package handlers

import (
	"testing"

	"github.com/meshery/schemas/models/v1beta2/component"
	modelv1beta2 "github.com/meshery/schemas/models/v1beta2/model"
	design "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMapModelRelatedDataSurfacesFallbackRegistryError(t *testing.T) {
	tests := []struct {
		name       string
		modelName  string
		kind       string
		apiVersion string
		wantLookup string
	}{
		{
			name:       "legacy meshery model fallback",
			modelName:  "meshery",
			kind:       "Comment",
			apiVersion: "core.meshery.io/v1alpha1",
			wantLookup: "Comment",
		},
		{
			name:       "kubernetes Connection fallback",
			modelName:  "kubernetes",
			kind:       "Connection",
			apiVersion: "v1",
			wantLookup: "KubernetesConnection",
		},
		{
			name:       "aws prefix fallback",
			modelName:  "aws",
			kind:       "S3",
			apiVersion: "v1alpha1",
			wantLookup: "AWS S3",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rm, db := newTestRegistryDB(t)
			require.NoError(t, db.DBClose())

			originalStatus := component.Enabled
			originalModel := &modelv1beta2.ModelDefinition{
				Name: tt.modelName,
				Model: modelv1beta2.Model{
					Version: "v1.0.0",
				},
			}
			comp := &component.ComponentDefinition{
				Component: component.Component{
					Kind:    tt.kind,
					Version: tt.apiVersion,
				},
				Format:  component.JSON,
				Version: "1.0.0",
				Status:  &originalStatus,
				Model:   originalModel,
			}
			patternFile := &design.PatternFile{
				Components: []*component.ComponentDefinition{comp},
			}

			err := mapModelRelatedData(rm, patternFile)

			require.Error(t, err)
			assert.Contains(t, err.Error(), "failed to look up component")
			assert.Contains(t, err.Error(), tt.wantLookup)
			assert.Contains(t, err.Error(), "database is closed")

			// Existing component fields must remain untouched when the registry lookup fails.
			assert.Equal(t, tt.kind, comp.Component.Kind)
			assert.Equal(t, originalModel, comp.Model)
			assert.Equal(t, component.JSON, comp.Format)
			assert.EqualValues(t, "1.0.0", comp.Version)
			require.NotNil(t, comp.Status)
			assert.Equal(t, component.Enabled, *comp.Status)
		})
	}
}

func TestMapModelRelatedDataFallbackMissOnHealthyRegistry(t *testing.T) {
	rm, _ := newTestRegistryDB(t)

	status := component.Enabled
	comp := &component.ComponentDefinition{
		Component: component.Component{
			Kind:    "Comment",
			Version: "core.meshery.io/v1alpha1",
		},
		Format:  component.JSON,
		Version: "1.0.0",
		Status:  &status,
		Model: &modelv1beta2.ModelDefinition{
			Name: "meshery",
			Model: modelv1beta2.Model{
				Version: "v1.0.0",
			},
		},
	}
	patternFile := &design.PatternFile{
		Components: []*component.ComponentDefinition{comp},
	}

	err := mapModelRelatedData(rm, patternFile)
	require.NoError(t, err)
	assert.Equal(t, "Comment", comp.Component.Kind)
	assert.Equal(t, "meshery", comp.Model.Name)
	assert.Equal(t, component.JSON, comp.Format)
	assert.EqualValues(t, "1.0.0", comp.Version)
	require.NotNil(t, comp.Status)
	assert.Equal(t, component.Enabled, *comp.Status)
}
