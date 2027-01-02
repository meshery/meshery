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

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
)

func TestRestartCmdArgs(t *testing.T) {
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
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", restartUsageMsg)),
		},
		{
			Name:          "invalid with multiple unexpected positional arguments",
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", restartUsageMsg)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := restartCmd.Args(restartCmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestRestartCmdFlags(t *testing.T) {
	skipUpdateFlag := restartCmd.Flags().Lookup("skip-update")
	assert.NotNil(t, skipUpdateFlag)
	assert.Equal(t, "false", skipUpdateFlag.DefValue)

	providerFlag := restartCmd.Flags().Lookup("provider")
	assert.NotNil(t, providerFlag)
	assert.Equal(t, "", providerFlag.DefValue)
}

func TestErrRestartMeshery(t *testing.T) {
	cause := fmt.Errorf("underlying failure")
	err := ErrRestartMeshery(cause)
	assert.Error(t, err)
	assert.Equal(t, ErrRestartMesheryCode, errors.GetCode(err))
	assert.ErrorContains(t, err, cause.Error())
	assert.Contains(t, err.Error(), "Error restarting Meshery")
}

func TestRestartScopesStartFlags(t *testing.T) {
	previousSystemStart, previousRestartFlags := systemStart, systemRestartFlags
	t.Cleanup(func() {
		systemStart, systemRestartFlags = previousSystemStart, previousRestartFlags
	})

	tests := []struct {
		name   string
		runErr error
	}{
		{name: "restores flags after start succeeds"},
		{name: "restores flags after start fails", runErr: fmt.Errorf("start failed")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			systemStart.SkipUpdate, systemStart.Provider = false, "saved-provider"
			systemRestartFlags.SkipUpdate, systemRestartFlags.Provider = true, "restart-provider"

			var startedWithSkipUpdate bool
			var startedWithProvider string
			err := withRestartStartFlags(func() error {
				startedWithSkipUpdate = systemStart.SkipUpdate
				startedWithProvider = systemStart.Provider
				return tt.runErr
			})
			assert.Equal(t, tt.runErr, err)
			assert.True(t, startedWithSkipUpdate)
			assert.Equal(t, "restart-provider", startedWithProvider)
			assert.False(t, systemStart.SkipUpdate)
			assert.Equal(t, "saved-provider", systemStart.Provider)
		})
	}
}
