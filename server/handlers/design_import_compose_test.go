package handlers

import (
	"testing"

	"github.com/meshery/schemas/models/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestConvertFileToDesign_DockerCompose pins issue #10478: a Docker Compose
// source goes through the existing design import converter instead of being
// rejected as an unknown manifest, so `mesheryctl design import -f
// docker-compose.yaml` can import a Compose application as a design.
func TestConvertFileToDesign_DockerCompose(t *testing.T) {
	// The Compose converter writes scratch files under the user's home
	// directory; keep them out of the real one.
	t.Setenv("HOME", t.TempDir())

	rm, _ := newTestRegistryDB(t)
	// Kompose renders the single web service below as a Deployment, a
	// Service and a NetworkPolicy.
	for _, component := range []struct{ kind, apiVersion string }{
		{"Deployment", "apps/v1"},
		{"Service", "v1"},
		{"NetworkPolicy", "networking.k8s.io/v1"},
	} {
		seedTestComponentOfKind(t, rm, component.kind, component.apiVersion)
	}

	// The smallest Docker Compose application from the issue: one service.
	compose := []byte(`services:
  web:
    image: nginx:alpine
    ports:
      - "8080:80"
`)

	design, sourceType, err := ConvertFileToDesign(FileToImport{
		FileName: "docker-compose.yaml",
		Data:     compose,
	}, rm, newTestLogger(t))

	require.NoError(t, err)
	assert.Equal(t, core.DockerCompose, sourceType)

	// A partial conversion still returns a design as long as one component
	// survives, so assert the full expected set instead of just non-empty:
	// dropping any of the three resources must fail the test.
	gotKinds := make([]string, 0, len(design.Components))
	for _, component := range design.Components {
		require.NotNil(t, component)
		gotKinds = append(gotKinds, component.Component.Kind)
	}
	assert.ElementsMatch(t, []string{"Deployment", "Service", "NetworkPolicy"}, gotKinds)
}
