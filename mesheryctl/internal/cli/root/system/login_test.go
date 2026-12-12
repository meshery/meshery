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
	"github.com/stretchr/testify/assert"
)

// TestLoginCmdArgs pins the argument validator of `system login`: the command
// takes no positional arguments, so any supplied argument must be rejected
// with a structured utils.ErrInvalidArgument naming the rejected arguments and
// carrying usage guidance, before the browser-based login handler runs. The
// validator is exercised directly so the test stays offline and deterministic.
func TestLoginCmdArgs(t *testing.T) {
	expectedUsage := "Usage: mesheryctl system login [flags]\nRun 'mesheryctl system login --help' to see detailed help message"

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
			Args:          []string{"extra_arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s): %q\n\n%s", []string{"extra_arg"}, expectedUsage)),
		},
		{
			Name:          "invalid with multiple unexpected positional arguments",
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s): %q\n\n%s", []string{"arg1", "arg2"}, expectedUsage)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := loginCmd.Args(loginCmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

// TestLoginCmdFlags verifies that the provider flag remains registered
// and supported by loginCmd and is not affected by argument validation changes.
func TestLoginCmdFlags(t *testing.T) {
	flag := loginCmd.PersistentFlags().Lookup("provider")
	if flag == nil {
		t.Fatal("expected 'provider' flag to be registered on loginCmd, got nil")
	}
	if flag.Shorthand != "p" {
		t.Errorf("expected shorthand for 'provider' flag to be 'p', got %q", flag.Shorthand)
	}
}
