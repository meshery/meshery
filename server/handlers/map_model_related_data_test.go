package handlers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/meshery/meshkit/models/meshmodel/registry"
	connv1beta1 "github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta2/component"
	modelv1beta2 "github.com/meshery/schemas/models/v1beta2/model"
	componentv1beta3 "github.com/meshery/schemas/models/v1beta3/component"
	design "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadCommentFixture(t *testing.T) componentv1beta3.ComponentDefinition {
	t.Helper()
	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok)
	path := filepath.Join(filepath.Dir(filename), "..", "..", "models", "meshery-core", "0.7.2", "v1.0.0", "components", "Comment.json")
	content, err := os.ReadFile(path)
	require.NoError(t, err)

	var comp componentv1beta3.ComponentDefinition
	require.NoError(t, json.Unmarshal(content, &comp))
	return comp
}

func registerFallbackFixtureComponent(t *testing.T, rm *registry.RegistryManager, comp componentv1beta3.ComponentDefinition) {
	t.Helper()
	id, err := comp.GenerateID()
	require.NoError(t, err)
	comp.ID = id
	if comp.Model != nil {
		modelID, err := comp.Model.GenerateID()
		require.NoError(t, err)
		comp.Model.ID = modelID
	}

	conn := connv1beta1.Connection{
		Name:   "meshery",
		Kind:   "meshery",
		Type:   "registry",
		Status: connv1beta1.ConnectionStatusConnected,
	}
	_, _, err = rm.RegisterEntity(registry.RegistrantHostToV1beta3(conn), &comp)
	require.NoError(t, err)
}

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
			assert.Contains(t, err.Error(), "initial lookup:")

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
	tests := []struct {
		name       string
		modelName  string
		kind       string
		apiVersion string
	}{
		{
			name:       "legacy meshery model miss",
			modelName:  "meshery",
			kind:       "Comment",
			apiVersion: "core.meshery.io/v1alpha1",
		},
		{
			name:       "kubernetes Connection miss preserves original kind",
			modelName:  "kubernetes",
			kind:       "Connection",
			apiVersion: "v1",
		},
		{
			name:       "aws prefix miss preserves original kind",
			modelName:  "aws",
			kind:       "S3",
			apiVersion: "v1alpha1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rm, _ := newTestRegistryDB(t)

			status := component.Enabled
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
				Status:  &status,
				Model:   originalModel,
			}
			patternFile := &design.PatternFile{
				Components: []*component.ComponentDefinition{comp},
			}

			err := mapModelRelatedData(rm, patternFile)
			require.NoError(t, err)
			assert.Equal(t, tt.kind, comp.Component.Kind)
			assert.Equal(t, originalModel, comp.Model)
			assert.Equal(t, component.JSON, comp.Format)
			assert.EqualValues(t, "1.0.0", comp.Version)
			require.NotNil(t, comp.Status)
			assert.Equal(t, component.Enabled, *comp.Status)
		})
	}
}

func TestMapModelRelatedDataFallbackSuccess(t *testing.T) {
	t.Run("updates transformed kubernetes Connection kind and metadata", func(t *testing.T) {
		rm, _ := newTestRegistryDB(t)

		k8sConn := loadCommentFixture(t)
		k8sConn.DisplayName = "Kubernetes Connection"
		k8sConn.Component.Kind = "KubernetesConnection"
		k8sConn.Component.Version = "v1"
		k8sConn.Model.Name = "kubernetes"
		k8sConn.Model.DisplayName = "Kubernetes"
		k8sConn.Model.Model.Version = "v1.32.0"
		registerFallbackFixtureComponent(t, rm, k8sConn)

		initialStatus := component.Ignored
		comp := &component.ComponentDefinition{
			Component: component.Component{
				Kind:    "Connection",
				Version: "v1",
			},
			Status: &initialStatus,
			Model: &modelv1beta2.ModelDefinition{
				Name: "kubernetes",
				Model: modelv1beta2.Model{
					Version: "v1.32.0",
				},
			},
		}
		patternFile := &design.PatternFile{
			Components: []*component.ComponentDefinition{comp},
		}

		err := mapModelRelatedData(rm, patternFile)
		require.NoError(t, err)
		assert.Equal(t, "KubernetesConnection", comp.Component.Kind)
		require.NotNil(t, comp.Model)
		assert.Equal(t, "kubernetes", comp.Model.Name)
		assert.Equal(t, "v1.32.0", comp.Model.Model.Version)
		require.NotNil(t, comp.Status)
		assert.Equal(t, component.Enabled, *comp.Status)
		require.NotNil(t, comp.Capabilities)
		require.NotNil(t, k8sConn.Capabilities)
		assert.Len(t, *comp.Capabilities, len(*k8sConn.Capabilities))
	})

	t.Run("continues processing valid component after a fallback miss", func(t *testing.T) {
		rm, _ := newTestRegistryDB(t)

		commentFixture := loadCommentFixture(t)
		registerFallbackFixtureComponent(t, rm, commentFixture)

		missStatus := component.Ignored
		missModel := &modelv1beta2.ModelDefinition{
			Name: "aws",
			Model: modelv1beta2.Model{
				Version: "v1.0.0",
			},
		}
		missingComp := &component.ComponentDefinition{
			Component: component.Component{
				Kind:    "S3",
				Version: "v1alpha1",
			},
			Format:  component.JSON,
			Version: "1.0.0",
			Status:  &missStatus,
			Model:   missModel,
		}

		validStatus := component.Ignored
		validComp := &component.ComponentDefinition{
			Component: component.Component{
				Kind:    "Comment",
				Version: "core.meshery.io/v1alpha1",
			},
			Status: &validStatus,
			Model: &modelv1beta2.ModelDefinition{
				Name: "meshery",
				Model: modelv1beta2.Model{
					Version: "0.7.2",
				},
			},
		}

		patternFile := &design.PatternFile{
			Components: []*component.ComponentDefinition{missingComp, validComp},
		}

		err := mapModelRelatedData(rm, patternFile)
		require.NoError(t, err)

		// First component missed: left untouched.
		assert.Equal(t, "S3", missingComp.Component.Kind)
		assert.Equal(t, missModel, missingComp.Model)
		assert.Equal(t, component.JSON, missingComp.Format)
		assert.EqualValues(t, "1.0.0", missingComp.Version)
		require.NotNil(t, missingComp.Status)
		assert.Equal(t, component.Ignored, *missingComp.Status)

		// Second component matched via fallback: upgraded from meshery -> meshery-core.
		assert.Equal(t, "Comment", validComp.Component.Kind)
		require.NotNil(t, validComp.Model)
		assert.Equal(t, "meshery-core", validComp.Model.Name)
		require.NotNil(t, validComp.Status)
		assert.Equal(t, component.Enabled, *validComp.Status)
		require.NotNil(t, validComp.Capabilities)
		require.NotNil(t, commentFixture.Capabilities)
		assert.Len(t, *validComp.Capabilities, len(*commentFixture.Capabilities))
	})
}
