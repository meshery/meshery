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

package model

import (
	"context"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
)

// runOutputFormatPreRun sets the output format, runs the command's real PreRunE
// with the flag validator in its context, and returns the normalized value and
// the PreRunE error.
func runOutputFormatPreRun(t *testing.T, cmd *cobra.Command, set func(string), get func() string, value string, args []string) (string, error) {
	t.Helper()
	cmd.SetContext(context.WithValue(context.Background(), mesheryctlflags.FlagValidatorKey, mesheryctlflags.GetFlagValidator()))
	set(value)
	err := cmd.PreRunE(cmd, args)
	return get(), err
}

// isOutputFormatError reports whether err is about --output-format; other
// required flags of a command may still fail and are not under test here.
func isOutputFormatError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "--output-format")
}

func TestModelExportOutputFormatIsCaseInsensitive(t *testing.T) {
	prev := exportModelFlagsProvided.OutputFormat
	t.Cleanup(func() { exportModelFlagsProvided.OutputFormat = prev })
	set := func(v string) { exportModelFlagsProvided.OutputFormat = v }
	get := func() string { return exportModelFlagsProvided.OutputFormat }

	for _, in := range []string{"JSON", "Json", " YAML "} {
		got, err := runOutputFormatPreRun(t, exportModelCmd, set, get, in, nil)
		if isOutputFormatError(err) {
			t.Fatalf("-o %q was rejected: %v", in, err)
		}
		if want := strings.ToLower(strings.TrimSpace(in)); got != want {
			t.Errorf("-o %q normalized to %q, want %q", in, got, want)
		}
	}

	// Control: an unsupported format must still be rejected, so the check bites.
	if _, err := runOutputFormatPreRun(t, exportModelCmd, set, get, "xml", nil); !isOutputFormatError(err) {
		t.Fatalf("-o xml should be rejected as an invalid --output-format, got %v", err)
	}
}

func TestModelViewOutputFormatIsCaseInsensitive(t *testing.T) {
	prev := modelViewFlags.OutputFormat
	t.Cleanup(func() { modelViewFlags.OutputFormat = prev })
	set := func(v string) { modelViewFlags.OutputFormat = v }
	get := func() string { return modelViewFlags.OutputFormat }

	for _, in := range []string{"JSON", "Json", " YAML "} {
		got, err := runOutputFormatPreRun(t, viewModelCmd, set, get, in, nil)
		if isOutputFormatError(err) {
			t.Fatalf("-o %q was rejected: %v", in, err)
		}
		if want := strings.ToLower(strings.TrimSpace(in)); got != want {
			t.Errorf("-o %q normalized to %q, want %q", in, got, want)
		}
	}

	// Control: an unsupported format must still be rejected, so the check bites.
	if _, err := runOutputFormatPreRun(t, viewModelCmd, set, get, "xml", nil); !isOutputFormatError(err) {
		t.Fatalf("-o xml should be rejected as an invalid --output-format, got %v", err)
	}
}

func TestModelInitOutputFormatIsCaseInsensitive(t *testing.T) {
	prev := modelInitFlags.OutputFormat
	t.Cleanup(func() { modelInitFlags.OutputFormat = prev })
	set := func(v string) { modelInitFlags.OutputFormat = v }
	get := func() string { return modelInitFlags.OutputFormat }

	for _, in := range []string{"JSON", "Json", " YAML "} {
		got, err := runOutputFormatPreRun(t, initModelCmd, set, get, in, nil)
		if isOutputFormatError(err) {
			t.Fatalf("-o %q was rejected: %v", in, err)
		}
		if want := strings.ToLower(strings.TrimSpace(in)); got != want {
			t.Errorf("-o %q normalized to %q, want %q", in, got, want)
		}
	}

	// Control: an unsupported format must still be rejected, so the check bites.
	if _, err := runOutputFormatPreRun(t, initModelCmd, set, get, "xml", nil); !isOutputFormatError(err) {
		t.Fatalf("-o xml should be rejected as an invalid --output-format, got %v", err)
	}
}
