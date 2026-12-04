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

func TestUpsertServiceEnvVar(t *testing.T) {
	tests := []struct {
		name     string
		env      []string
		key      string
		value    string
		expected []string
	}{
		{
			name:     "appends when key is absent",
			env:      []string{"OTHER=1"},
			key:      "PROVIDER",
			value:    "Meshery",
			expected: []string{"OTHER=1", "PROVIDER=Meshery"},
		},
		{
			name:     "updates existing KEY=VALUE entry in place",
			env:      []string{"PROVIDER=Meshery", "OTHER=1"},
			key:      "PROVIDER",
			value:    "None",
			expected: []string{"PROVIDER=None", "OTHER=1"},
		},
		{
			name:     "updates bare KEY entry in place",
			env:      []string{"PROVIDER", "OTHER=1"},
			key:      "PROVIDER",
			value:    "Meshery",
			expected: []string{"PROVIDER=Meshery", "OTHER=1"},
		},
		{
			name:     "preserves existing entry when value is empty",
			env:      []string{"MESHERY_SERVER_CALLBACK_URL=https://custom.example.com"},
			key:      "MESHERY_SERVER_CALLBACK_URL",
			value:    "",
			expected: []string{"MESHERY_SERVER_CALLBACK_URL=https://custom.example.com"},
		},
		{
			name:     "does not match unrelated keys sharing a prefix",
			env:      []string{"PROVIDER_BASE_URLS=https://cloud.layer5.io"},
			key:      "PROVIDER",
			value:    "Meshery",
			expected: []string{"PROVIDER_BASE_URLS=https://cloud.layer5.io", "PROVIDER=Meshery"},
		},
		{
			name:     "updates duplicate entries in place",
			env:      []string{"PROVIDER=Old1", "OTHER=1", "PROVIDER=Old2"},
			key:      "PROVIDER",
			value:    "None",
			expected: []string{"PROVIDER=None", "OTHER=1", "PROVIDER=None"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := upsertServiceEnvVar(tt.env, tt.key, tt.value)
			assert.Equal(t, tt.expected, got)
		})
	}
}
