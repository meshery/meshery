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
	"testing"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
)

// TestStartCmdArgs verifies that system start rejects unexpected positional arguments upfront.
func TestStartCmdArgs(t *testing.T) {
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
			Name:          "invalid with unexpected positional arguments",
			Args:          []string{"unexpected-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", startUsageMsg)),
		},
		{
			Name:          "invalid with multiple positional arguments",
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", startUsageMsg)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := startCmd.Args(startCmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestStartUsesEmptyConfigVersionInDockerImageTag(t *testing.T) {
	setupContextTestEnv(t)

	oldTempContext := tempContext
	oldProviderFlag := providerFlag
	oldPlatformFlag := utils.PlatformFlag
	oldResetFlag := utils.ResetFlag

	t.Cleanup(func() {
		tempContext = oldTempContext
		providerFlag = oldProviderFlag
		utils.PlatformFlag = oldPlatformFlag
		utils.ResetFlag = oldResetFlag
	})

	tempContext = ""
	providerFlag = ""
	utils.PlatformFlag = ""
	utils.ResetFlag = false

	oldMeshery := utils.Services["meshery"]
	oldMeshery.Environment = append([]string(nil), oldMeshery.Environment...)
	oldComponent := utils.Services["meshery-istio"]

	t.Cleanup(func() {
		utils.Services["meshery"] = oldMeshery
		utils.Services["meshery-istio"] = oldComponent
	})

	viper.Set("contexts.local.version", "")

	if err := viper.WriteConfig(); err != nil {
		t.Fatalf("failed to write temporary config: %v", err)
	}

	cfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		t.Fatalf("failed to load config: %v", err)
	}

	ctx, err := cfg.GetCurrentContext()
	if err != nil {
		t.Fatalf("failed to get current context: %v", err)
	}

	if err := ctx.ValidateVersion(); err != nil {
		t.Fatalf("failed to validate context version: %v", err)
	}

	assert.Equal(t, "latest", ctx.GetVersion())

	_, currCtx, imageVersion, callbackURL, _, err := prepareStartContext()
	if err != nil {
		t.Fatalf("prepareStartContext failed: %v", err)
	}

	assert.Empty(t, currCtx.GetVersion())
	assert.Equal(t, "latest", imageVersion)
	services, err := buildAllowedDockerServices(currCtx, imageVersion, callbackURL)
	if err != nil {
		t.Fatalf("buildAllowedDockerServices failed: %v", err)
	}

	assert.Equal(t, "meshery/meshery:stable-latest", services["meshery"].Image)
}
