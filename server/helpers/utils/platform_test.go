package utils

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetPlatform(t *testing.T) {
	dir := t.TempDir()
	serviceAccountPath := filepath.Join(dir, "serviceaccount")
	require.NoError(t, os.Mkdir(serviceAccountPath, 0o755))
	dockerMarker := filepath.Join(dir, "dockerenv")
	require.NoError(t, os.WriteFile(dockerMarker, nil, 0o644))

	missing := filepath.Join(dir, "missing")

	cases := []struct {
		name           string
		serviceAccount bool
		host           string
		port           string
		dockerMarker   bool
		want           string
	}{
		{name: "no markers", want: "local"},
		{name: "kubernetes only", serviceAccount: true, host: "10.0.0.1", port: "443", want: "kubernetes"},
		{name: "docker only", dockerMarker: true, want: "docker"},
		{name: "kubernetes and docker", serviceAccount: true, host: "10.0.0.1", port: "443", dockerMarker: true, want: "kubernetes"},
		{name: "service account without host", serviceAccount: true, port: "443", want: "local"},
		{name: "service account without port", serviceAccount: true, host: "10.0.0.1", want: "local"},
		{name: "service account without host but in container", serviceAccount: true, dockerMarker: true, want: "docker"},
	}

	previousServiceAccount := kubernetesServiceAccountPath
	previousDockerMarker := dockerMarkerPath
	t.Cleanup(func() {
		kubernetesServiceAccountPath = previousServiceAccount
		dockerMarkerPath = previousDockerMarker
	})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kubernetesServiceAccountPath = missing
			if tc.serviceAccount {
				kubernetesServiceAccountPath = serviceAccountPath
			}
			dockerMarkerPath = missing
			if tc.dockerMarker {
				dockerMarkerPath = dockerMarker
			}
			t.Setenv("KUBERNETES_SERVICE_HOST", tc.host)
			t.Setenv("KUBERNETES_SERVICE_PORT", tc.port)

			assert.Equal(t, tc.want, GetPlatform())
		})
	}
}
