package system

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

// isolateComposeGlobals lets a test change utils.Services and utils.ViperCompose
// without affecting other tests. configureDockerServices writes to the services'
// slices in place, so the test gets its own copies of those as well.
func isolateComposeGlobals(t *testing.T) {
	t.Helper()
	originalServices, originalCompose := utils.Services, utils.ViperCompose
	t.Cleanup(func() {
		utils.Services, utils.ViperCompose = originalServices, originalCompose
	})

	utils.Services = maps.Clone(originalServices)
	for name, service := range utils.Services {
		service.Ports = slices.Clone(service.Ports)
		service.Environment = slices.Clone(service.Environment)
		utils.Services[name] = service
	}
	utils.ViperCompose = viper.New()
}

// TestConfigureDockerServicesKeepsMesheryData verifies that the compose file
// mesheryctl writes on start is valid and mounts the meshery-config volume, so
// the database file is stored outside the container that stop removes. A volume
// that is already configured must keep its settings.
func TestConfigureDockerServicesKeepsMesheryData(t *testing.T) {
	tests := []struct {
		name           string
		volume         string
		wantDriver     string
		wantDriverOpts map[string]string
		wantExternal   bool
	}{
		{
			name:       "empty volume gets the default driver",
			volume:     "",
			wantDriver: "local",
		},
		{
			name:         "external volume is left alone",
			volume:       "    external: true\n",
			wantExternal: true,
		},
		{
			name:           "custom driver is left alone",
			volume:         "    driver: custom\n    driver_opts:\n      share: data\n",
			wantDriver:     "custom",
			wantDriverOpts: map[string]string{"share": "data"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateComposeGlobals(t)

			composeFile := filepath.Join(t.TempDir(), "meshery.yaml")
			require.NoError(t, os.WriteFile(composeFile, []byte(`services:
  meshery:
    image: meshery/meshery:stable-latest
volumes:
  meshery-config:
`+tt.volume), 0o600))

			utils.ViperCompose.SetConfigFile(composeFile)
			require.NoError(t, utils.ViperCompose.ReadInConfig())

			_, _, err := configureDockerServices(&config.Context{
				Endpoint: "http://localhost:9081",
				Channel:  "stable",
			}, "latest", "")
			require.NoError(t, err)

			project, err := utils.LoadProject(context.Background(), composeFile)
			require.NoError(t, err)
			require.Contains(t, project.Volumes, "meshery-config")

			volume := project.Volumes["meshery-config"]
			require.Equal(t, tt.wantDriver, volume.Driver)
			require.Equal(t, tt.wantDriverOpts, map[string]string(volume.DriverOpts))
			require.Equal(t, tt.wantExternal, bool(volume.External))

			mounts := map[string]string{}
			for _, mount := range project.Services["meshery"].Volumes {
				mounts[mount.Target] = mount.Source
			}
			require.Equal(t, "meshery-config", mounts["/home/appuser/.meshery/config"])
		})
	}
}

// TestConfigureDockerServicesMountsKubeconfig verifies that the compose file
// mesheryctl writes on start mounts the user's .kube folder. Windows normally
// has no HOME, but some shells there set it, so both are covered.
func TestConfigureDockerServicesMountsKubeconfig(t *testing.T) {
	for _, homeSet := range []bool{true, false} {
		name := "HOME set"
		if !homeSet {
			name = "HOME not set"
		}
		t.Run(name, func(t *testing.T) {
			if !homeSet && runtime.GOOS != "windows" {
				t.Skip("only Windows finds the home folder without HOME")
			}
			isolateComposeGlobals(t)

			home := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(home, ".kube"), 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(home, ".kube", "config"), nil, 0o600))
			t.Setenv("HOMEDRIVE", "")
			t.Setenv("HOMEPATH", "")
			t.Setenv("USERPROFILE", home)
			t.Setenv("HOME", home)
			if !homeSet {
				require.NoError(t, os.Unsetenv("HOME"))
			}

			composeFile := filepath.Join(t.TempDir(), "meshery.yaml")
			require.NoError(t, os.WriteFile(composeFile, []byte("services:\n  meshery:\n    image: meshery/meshery:stable-latest\n"), 0o600))
			utils.ViperCompose.SetConfigFile(composeFile)
			require.NoError(t, utils.ViperCompose.ReadInConfig())

			_, _, err := configureDockerServices(&config.Context{
				Endpoint: "http://localhost:9081",
				Channel:  "stable",
			}, "latest", "")
			require.NoError(t, err)

			project, err := utils.LoadProject(context.Background(), composeFile)
			require.NoError(t, err)

			mounts := map[string]string{}
			for _, mount := range project.Services["meshery"].Volumes {
				mounts[mount.Target] = filepath.Clean(mount.Source)
			}
			want := map[string]string{
				"/home/appuser/.kube":           filepath.Join(home, ".kube"),
				"/home/appuser/.meshery/config": "meshery-config",
				"/var/run/docker.sock":          filepath.Clean("/var/run/docker.sock"),
			}
			if runtime.GOOS != "windows" {
				want[filepath.Join(home, ".minikube")] = filepath.Join(home, ".minikube")
			}
			require.Equal(t, want, mounts)
		})
	}
}
