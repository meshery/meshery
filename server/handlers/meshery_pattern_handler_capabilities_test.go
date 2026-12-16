package handlers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/meshery/schemas/models/v1beta1/connection"
	"github.com/meshery/schemas/models/v1beta3/component"
	design "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// registerShippedComponent registers a component definition from the repository's
// models directory. clearCapabilities drops its capabilities first, so the
// definition reaches the registry without them.
func registerShippedComponent(t *testing.T, rm *registry.RegistryManager, relPath string, clearCapabilities bool) component.ComponentDefinition {
	t.Helper()

	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok)
	content, err := os.ReadFile(filepath.Join(filepath.Dir(filename), "..", "..", "models", relPath))
	require.NoError(t, err)

	var comp component.ComponentDefinition
	require.NoError(t, json.Unmarshal(content, &comp))
	if clearCapabilities {
		comp.Capabilities = nil
	}
	id, err := comp.GenerateID()
	require.NoError(t, err)
	comp.ID = id

	conn := connection.Connection{
		Name:   comp.Model.Name,
		Kind:   comp.Model.Name,
		Type:   "registry",
		Status: connection.ConnectionStatusConnected,
	}
	_, _, err = rm.RegisterEntity(registry.RegistrantHostToV1beta3(conn), &comp)
	require.NoError(t, err, "registering %s", relPath)
	return comp
}

// TestMapModelRelatedData_TemplateCapabilitiesStayWithKubernetes converts two design
// components that carry no capabilities in their registry definitions. A Kubernetes
// component takes the template's capabilities. A meshery-core component stays without
// them, since the template describes Kubernetes components only.
func TestMapModelRelatedData_TemplateCapabilitiesStayWithKubernetes(t *testing.T) {
	require.NotEmpty(t, models.K8sMeshModelMetadata.Capabilities, "the shipped template must carry capabilities")

	rm, _ := newTestRegistryDB(t)
	pen := registerShippedComponent(t, rm, "meshery-core/0.7.2/v1.0.0/components/Pen.json", false)
	apiGroup := registerShippedComponent(t, rm, "kubernetes/v1.37.1/v1.0.0/components/APIGroup.json", true)

	// The design is decoded from its wire form, the way an imported design reaches the converter.
	raw, err := json.Marshal(map[string]any{"components": []component.ComponentDefinition{pen, apiGroup}})
	require.NoError(t, err)
	var pf design.PatternFile
	require.NoError(t, json.Unmarshal(raw, &pf))
	require.Len(t, pf.Components, 2)
	require.NoError(t, mapModelRelatedData(rm, &pf))

	assert.Nil(t, pf.Components[0].Capabilities, "a meshery-core component must not inherit the kubernetes template's capabilities")
	assert.Equal(t, models.K8sMeshModelMetadata.Capabilities, pf.Components[1].Capabilities, "a kubernetes component without capabilities takes the template's")
}
