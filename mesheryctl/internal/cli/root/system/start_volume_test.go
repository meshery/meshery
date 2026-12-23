package system

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

// TestConfigureDockerServicesKeepsMesheryData verifies that the compose file
// mesheryctl writes on start is valid and mounts the meshery-config volume, so
// the database file is stored outside the container that stop removes.
func TestConfigureDockerServicesKeepsMesheryData(t *testing.T) {
	originalServices, originalCompose := maps.Clone(utils.Services), utils.ViperCompose
	t.Cleanup(func() {
		utils.Services, utils.ViperCompose = originalServices, originalCompose
	})

	composeFile := filepath.Join(t.TempDir(), "meshery.yaml")
	require.NoError(t, os.WriteFile(composeFile, []byte(`services:
  meshery:
    image: meshery/meshery:stable-latest
volumes:
  meshery-config:
`), 0o600))

	utils.ViperCompose = viper.New()
	utils.ViperCompose.SetConfigFile(composeFile)
	require.NoError(t, utils.ViperCompose.ReadInConfig())

	_, err := configureDockerServices(&config.Context{
		Endpoint: "http://localhost:9081",
		Channel:  "stable",
	}, "latest", "")
	require.NoError(t, err)

	project, err := utils.LoadProject(context.Background(), composeFile)
	require.NoError(t, err)
	require.Contains(t, project.Volumes, "meshery-config")

	mounts := map[string]string{}
	for _, volume := range project.Services["meshery"].Volumes {
		mounts[volume.Target] = volume.Source
	}
	require.Equal(t, "meshery-config", mounts["/home/appuser/.meshery/config"])
}
