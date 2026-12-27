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

package root

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDesignDiff_RootConfigExemptionAndTrimmedFormat(t *testing.T) {
	t.Run("local diff is config-free while server modes require config", func(t *testing.T) {
		cmd, _, err := RootCmd.Find([]string{"design", "diff", "a.yaml", "b.yaml"})
		require.NoError(t, err)
		require.NoError(t, cmd.Flags().Parse([]string{"a.yaml", "b.yaml"}))
		assert.True(t, isLocalDesignDiffCommand(cmd))
		assert.True(t, configFreeCommand(cmd))

		prev := cfgFile
		t.Cleanup(func() { cfgFile = prev })
		cfgFile = "/nonexistent/path/meshconfig.yaml"
		assert.NoError(t, checkExplicitConfig(cmd))

		require.NoError(t, cmd.Flags().Set("against", "my-design"))
		t.Cleanup(func() { cmd.Flags().Lookup("against").Changed = false })
		assert.False(t, isLocalDesignDiffCommand(cmd))
		assert.Error(t, checkExplicitConfig(cmd))
	})

	t.Run("whitespace-padded output-format triggers structured log routing", func(t *testing.T) {
		cmd, _, err := RootCmd.Find([]string{"design", "diff"})
		require.NoError(t, err)
		outFlag := cmd.Flags().Lookup("output-format")
		require.NotNil(t, outFlag)
		prevVal := outFlag.Value.String()
		prevChanged := outFlag.Changed
		t.Cleanup(func() {
			_ = outFlag.Value.Set(prevVal)
			outFlag.Changed = prevChanged
		})

		require.NoError(t, outFlag.Value.Set(" JSON "))
		outFlag.Changed = true
		assert.True(t, structuredOutputRequested([]string{"design", "diff"}))
	})
}
