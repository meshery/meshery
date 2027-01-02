// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package system

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidatePlatform(t *testing.T) {
	assert.NoError(t, validatePlatform(platformDocker))
	assert.NoError(t, validatePlatform(platformKubernetes))
	for _, platform := range []string{"podman", "Docker", ""} {
		assert.Equal(t, ErrUnsupportedPlatformCode, meshkiterrors.GetCode(validatePlatform(platform)), "platform %q", platform)
	}
}

// This test changes the global viper instance and package-level flags, so it
// must not run in parallel with other tests.
func TestCommandsRejectUnsupportedPlatform(t *testing.T) {
	oldCurrentContext, oldContexts := viper.Get("current-context"), viper.Get("contexts")
	oldTemp, oldForce, oldReset, oldLogger := tempContext, forceDelete, utils.ResetFlag, utils.Log
	t.Cleanup(func() {
		viper.Set("current-context", oldCurrentContext)
		viper.Set("contexts", oldContexts)
		tempContext, forceDelete, utils.ResetFlag, utils.Log = oldTemp, oldForce, oldReset, oldLogger
	})
	viper.Set("current-context", "test")
	viper.Set("contexts", map[string]any{"test": map[string]string{"platform": "podman"}})
	tempContext, forceDelete, utils.ResetFlag = "", false, false

	for name, cmd := range map[string]*cobra.Command{
		"stop":   stopCmd,
		"status": statusCmd,
		"logs":   logsCmd,
		"update": updateCmd,
	} {
		t.Run(name, func(t *testing.T) {
			buf := utils.SetupMeshkitLoggerTesting(t, false)
			err := cmd.RunE(&cobra.Command{}, nil)
			require.Error(t, err)

			// system stop wraps the error, so look for it in the chain.
			var meshkitErr *meshkiterrors.Error
			require.True(t, errors.As(err, &meshkitErr), "expected a MeshKit error, got %v", err)
			assert.Equal(t, ErrUnsupportedPlatformCode, meshkiterrors.GetCode(meshkitErr))
			assert.NotContains(t, buf.String(), "not running")
		})
	}
}

// system update checks the platform before it asks to replace a pinned version.
//
// This test changes the global viper instance and package-level flags, so it
// must not run in parallel with other tests.
func TestUpdateRejectsUnsupportedPlatformBeforePinnedVersion(t *testing.T) {
	oldCurrentContext, oldContexts := viper.Get("current-context"), viper.Get("contexts")
	oldTemp, oldSilent, oldLogger := tempContext, utils.SilentFlag, utils.Log
	t.Cleanup(func() {
		viper.Set("current-context", oldCurrentContext)
		viper.Set("contexts", oldContexts)
		tempContext, utils.SilentFlag, utils.Log = oldTemp, oldSilent, oldLogger
	})
	viper.Set("current-context", "test")
	viper.Set("contexts", map[string]any{"test": map[string]string{"platform": "podman", "version": "v1.0.0"}})
	tempContext, utils.SilentFlag = "", true

	buf := utils.SetupMeshkitLoggerTesting(t, false)
	err := updateCmd.RunE(&cobra.Command{}, nil)
	require.Error(t, err)
	assert.Equal(t, ErrUnsupportedPlatformCode, meshkiterrors.GetCode(err))
	assert.NotContains(t, buf.String(), "pinned version")
	assert.NotContains(t, buf.String(), "up-to-date")
}

// system stop --reset and --force are not a way out of an unsupported platform:
// a reset keeps the platform of the context. Both return the error, which says
// how to fix the platform, and leave the meshconfig as it is.
//
// This test changes the global viper instance and package-level flags, so it
// must not run in parallel with other tests.
func TestStopFlagsKeepMeshconfigForUnsupportedPlatform(t *testing.T) {
	const meshconfig = `contexts:
    local:
        endpoint: http://custom-local:9081
        token: default
        platform: podman
        channel: edge
        version: v0.8.0
current-context: local
tokens:
    - location: auth.json
      name: default
`
	tests := []struct {
		name  string
		reset bool
		force bool
	}{
		{name: "--reset", reset: true},
		{name: "--force", force: true},
		{name: "--force --reset", reset: true, force: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "config.yaml")
			require.NoError(t, os.WriteFile(configPath, []byte(meshconfig), 0o600))

			oldCfgFile, oldDefaultPath := utils.CfgFile, utils.DefaultConfigPath
			oldReset, oldSilent, oldForce := utils.ResetFlag, utils.SilentFlag, forceDelete
			oldTemp, oldLogger := tempContext, utils.Log
			t.Cleanup(func() {
				utils.CfgFile, utils.DefaultConfigPath = oldCfgFile, oldDefaultPath
				utils.ResetFlag, utils.SilentFlag, forceDelete = oldReset, oldSilent, oldForce
				tempContext, utils.Log = oldTemp, oldLogger
				viper.Reset()
			})
			utils.CfgFile, utils.DefaultConfigPath = configPath, configPath
			utils.ResetFlag, utils.SilentFlag, forceDelete = tt.reset, true, tt.force
			tempContext = ""
			viper.Reset()
			viper.SetConfigFile(configPath)
			require.NoError(t, viper.ReadInConfig())
			utils.SetupMeshkitLoggerTesting(t, false)

			err := stopContext(context.Background())
			assert.Equal(t, ErrUnsupportedPlatformCode, meshkiterrors.GetCode(err))
			assert.Contains(t, meshkiterrors.GetRemedy(err), configPath)

			got, err := os.ReadFile(configPath)
			require.NoError(t, err)
			assert.Equal(t, meshconfig, string(got))
		})
	}
}
