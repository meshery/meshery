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

package workspaces

import (
	"context"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
)

// runOutputFormatPreRun sets the output format, runs the command's real PreRunE
// with the flag validator in its context, and returns the normalized value and
// the PreRunE error. The command context is restored when the test ends.
func runOutputFormatPreRun(t *testing.T, cmd *cobra.Command, set func(string), get func() string, value string, args []string) (string, error) {
	t.Helper()
	prevCtx := cmd.Context()
	t.Cleanup(func() { cmd.SetContext(prevCtx) })
	cmd.SetContext(context.WithValue(context.Background(), mesheryctlflags.FlagValidatorKey, mesheryctlflags.GetFlagValidator()))
	set(value)
	err := cmd.PreRunE(cmd, args)
	return get(), err
}

// isOutputFormatError reports whether err is about --output-format.
func isOutputFormatError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "--output-format")
}

func TestWorkspaceViewOutputFormatIsCaseInsensitive(t *testing.T) {
	// PreRunE may change other fields too, so the whole flag struct is restored.
	prev := workspaceViewFlagsProvided
	t.Cleanup(func() { workspaceViewFlagsProvided = prev })
	workspaceViewFlagsProvided.OrgID = "6a1f0b2c-3d4e-4f5a-8b6c-7d8e9f0a1b2c"
	set := func(v string) { workspaceViewFlagsProvided.OutputFormat = v }
	get := func() string { return workspaceViewFlagsProvided.OutputFormat }

	for _, in := range []string{"JSON", "Json", " YAML "} {
		got, err := runOutputFormatPreRun(t, viewWorkspaceCmd, set, get, in, nil)
		if err != nil {
			t.Fatalf("-o %q: PreRunE failed: %v", in, err)
		}
		if want := strings.ToLower(strings.TrimSpace(in)); got != want {
			t.Errorf("-o %q normalized to %q, want %q", in, got, want)
		}
	}

	// Control: an unsupported format must still be rejected, so the check bites.
	if _, err := runOutputFormatPreRun(t, viewWorkspaceCmd, set, get, "xml", nil); !isOutputFormatError(err) {
		t.Fatalf("-o xml should be rejected as an invalid --output-format, got %v", err)
	}
}
