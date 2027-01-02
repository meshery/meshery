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
	"fmt"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateCmdArgs(t *testing.T) {
	tests := []struct {
		Name          string
		Args          []string
		ExpectError   bool
		ExpectedError error
	}{
		{
			Name:        "valid with no positional arguments",
			Args:        []string{},
			ExpectError: false,
		},
		{
			Name:          "invalid with unexpected positional argument",
			Args:          []string{"unexpected-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", updateUsageMsg)),
		},
		{
			Name:          "invalid with multiple unexpected positional arguments",
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", updateUsageMsg)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := updateCmd.Args(updateCmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestUpdateSkipResetUnsupportedOnKubernetesDoesNotSaveLatest(t *testing.T) {
	configPath := utils.CopyMeshconfigFixture(t, filepath.Join("testdata", "update", "kubernetes.yaml"))
	oldCfgFile, oldDefaultConfigPath := utils.CfgFile, utils.DefaultConfigPath
	oldSilent, oldSkipReset, oldTempContext, oldMeshconfig := utils.SilentFlag, utils.SkipResetFlag, tempContext, utils.ViperMeshconfig
	t.Cleanup(func() {
		utils.CfgFile, utils.DefaultConfigPath = oldCfgFile, oldDefaultConfigPath
		utils.SilentFlag, utils.SkipResetFlag, tempContext, utils.ViperMeshconfig = oldSilent, oldSkipReset, oldTempContext, oldMeshconfig
		viper.Reset()
	})

	utils.SetupCustomContextEnv(t, configPath)
	output := utils.SetupMeshkitLoggerTesting(t, false)
	utils.SilentFlag = true
	utils.SkipResetFlag = true

	err := updateCmd.RunE(updateCmd, nil)
	require.ErrorContains(t, err, "--skip-reset is not supported on Kubernetes")
	require.NotContains(t, output.String(), "Meshery is now up-to-date")

	saved := viper.New()
	saved.SetConfigFile(configPath)
	require.NoError(t, saved.ReadInConfig())
	require.Equal(t, "v1.0.80", saved.GetString("contexts.pinned.version"))
}
