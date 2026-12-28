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
	"errors"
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
