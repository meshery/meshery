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

func TestModelExportOutputFormatIsCaseInsensitive(t *testing.T) {
	// PreRunE may change other fields too, so the whole flag struct is restored.
	prev := exportModelFlagsProvided
	t.Cleanup(func() { exportModelFlagsProvided = prev })
	exportModelFlagsProvided.OutputLocation = t.TempDir()
	exportModelFlagsProvided.OutputType = "oci"
	set := func(v string) { exportModelFlagsProvided.OutputFormat = v }
	get := func() string { return exportModelFlagsProvided.OutputFormat }

	for _, in := range []string{"JSON", "Json", " YAML "} {
		got, err := runOutputFormatPreRun(t, exportModelCmd, set, get, in, nil)
		if err != nil {
			t.Fatalf("-o %q: PreRunE failed: %v", in, err)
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

func TestModelExportOutputTypeIsCaseInsensitive(t *testing.T) {
	// PreRunE may change other fields too, so the whole flag struct is restored.
	prev := exportModelFlagsProvided
	t.Cleanup(func() { exportModelFlagsProvided = prev })
	exportModelFlagsProvided.OutputLocation = t.TempDir()
	exportModelFlagsProvided.OutputFormat = "yaml"
	set := func(v string) { exportModelFlagsProvided.OutputType = v }
	get := func() string { return exportModelFlagsProvided.OutputType }

	for _, in := range []string{"OCI", "Oci", " TAR "} {
		got, err := runOutputFormatPreRun(t, exportModelCmd, set, get, in, nil)
		if err != nil {
			t.Fatalf("--output-type %q: PreRunE failed: %v", in, err)
		}
		if want := strings.ToLower(strings.TrimSpace(in)); got != want {
			t.Errorf("--output-type %q normalized to %q, want %q", in, got, want)
		}
	}

	// Control: an unsupported output type must still be rejected.
	if _, err := runOutputFormatPreRun(t, exportModelCmd, set, get, "zip", nil); err == nil || !strings.Contains(err.Error(), "--output-type") {
		t.Fatalf("--output-type zip should be rejected as an invalid --output-type, got %v", err)
	}
}

func TestModelViewOutputFormatIsCaseInsensitive(t *testing.T) {
	// PreRunE may change other fields too, so the whole flag struct is restored.
	prev := modelViewFlags
	t.Cleanup(func() { modelViewFlags = prev })
	set := func(v string) { modelViewFlags.OutputFormat = v }
	get := func() string { return modelViewFlags.OutputFormat }

	for _, in := range []string{"JSON", "Json", " YAML "} {
		got, err := runOutputFormatPreRun(t, viewModelCmd, set, get, in, nil)
		if err != nil {
			t.Fatalf("-o %q: PreRunE failed: %v", in, err)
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
	// PreRunE may change other fields too, so the whole flag struct is restored.
	prev := modelInitFlags
	t.Cleanup(func() { modelInitFlags = prev })
	set := func(v string) { modelInitFlags.OutputFormat = v }
	get := func() string { return modelInitFlags.OutputFormat }

	for _, in := range []string{"JSON", "Json", " YAML "} {
		got, err := runOutputFormatPreRun(t, initModelCmd, set, get, in, nil)
		if err != nil {
			t.Fatalf("-o %q: PreRunE failed: %v", in, err)
		}
		if want := strings.ToLower(strings.TrimSpace(in)); got != want {
			t.Errorf("-o %q normalized to %q, want %q", in, got, want)
		}
	}

	// Control: unsupported formats must still be rejected, so the check bites.
	for _, unsupported := range []string{"xml", "csv"} {
		if _, err := runOutputFormatPreRun(t, initModelCmd, set, get, unsupported, nil); !isOutputFormatError(err) {
			t.Fatalf("-o %s should be rejected as an invalid --output-format, got %v", unsupported, err)
		}
	}
}

func TestGetTemplateInOutputFormatReportsUnsupportedFormat(t *testing.T) {
	for _, unsupported := range []string{"csv", "xml"} {
		_, err := getTemplateInOutputFormat("unused-template", unsupported)
		if err == nil {
			t.Fatalf("unsupported format %q should return an error", unsupported)
		}
		if !strings.Contains(err.Error(), "unsupported output format: "+unsupported) {
			t.Fatalf("unsupported format %q should appear in fallback error, got %v", unsupported, err)
		}
	}
}
