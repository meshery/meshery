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

package design

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const testDesignV1 = `
id: 00000000-0000-4000-8000-000000000010
name: web-app
schemaVersion: designs.meshery.io/v1beta1
version: 0.1.0
components:
  - id: 11111111-1111-4111-8111-111111111111
    displayName: web
    modelReference:
      name: kubernetes
    component:
      kind: Deployment
      version: apps/v1
    configuration:
      metadata:
        namespace: default
      spec:
        replicas: 2
relationships: []
`

const testDesignV2 = `
id: 00000000-0000-4000-8000-000000000010
name: web-app
schemaVersion: designs.meshery.io/v1beta1
version: 0.1.0
components:
  - id: 11111111-1111-4111-8111-111111111111
    displayName: web
    modelReference:
      name: kubernetes
    component:
      kind: Deployment
      version: apps/v1
    configuration:
      metadata:
        namespace: default
      spec:
        replicas: 4
relationships: []
`

func writeTempDesign(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

func resetDiffFlags(t *testing.T) {
	t.Helper()
	prev := *diffFlags
	prevExit := diffExit
	prevCtx := DesignCmd.Context()
	t.Cleanup(func() {
		*diffFlags = prev
		diffExit = prevExit
		DesignCmd.SetContext(prevCtx)
	})
	*diffFlags = diffDesignFlags{OutputFormat: "text"}
	DesignCmd.SetContext(context.WithValue(context.Background(), mesheryctlflags.FlagValidatorKey, mesheryctlflags.GetFlagValidator()))
}

func TestDesignDiff_LocalOfflineAndFormats(t *testing.T) {
	dir := t.TempDir()
	v1 := writeTempDesign(t, dir, "v1.yaml", testDesignV1)
	v2 := writeTempDesign(t, dir, "v2.yaml", testDesignV2)

	t.Run("text diff shows changed replicas", func(t *testing.T) {
		resetDiffFlags(t)
		defer utils.ResetCommandFlags(DesignCmd, t)
		var out bytes.Buffer
		DesignCmd.SetOut(&out)
		DesignCmd.SetArgs([]string{"diff", v1, v2})

		require.NoError(t, DesignCmd.Execute())
		assert.Contains(t, out.String(), "configuration.spec.replicas: 2 -> 4")
	})

	t.Run("json output parses cleanly", func(t *testing.T) {
		resetDiffFlags(t)
		defer utils.ResetCommandFlags(DesignCmd, t)
		var out bytes.Buffer
		DesignCmd.SetOut(&out)
		DesignCmd.SetArgs([]string{"diff", v1, v2, "--output-format", "json"})

		require.NoError(t, DesignCmd.Execute())
		var decoded DesignDiff
		require.NoError(t, json.Unmarshal(out.Bytes(), &decoded))
		assert.True(t, decoded.HasChanges)
		assert.Equal(t, 1, decoded.Summary.ComponentsModified)
	})

	t.Run("yaml output parses cleanly", func(t *testing.T) {
		resetDiffFlags(t)
		defer utils.ResetCommandFlags(DesignCmd, t)
		var out bytes.Buffer
		DesignCmd.SetOut(&out)
		DesignCmd.SetArgs([]string{"diff", v1, v2, "--output-format", "yaml"})

		require.NoError(t, DesignCmd.Execute())
		var decoded DesignDiff
		require.NoError(t, yaml.Unmarshal(out.Bytes(), &decoded))
		assert.True(t, decoded.HasChanges)
		assert.Equal(t, 1, decoded.Summary.ComponentsModified)
	})

	t.Run("exit-code exits 1 when diffs exist and 0 when identical", func(t *testing.T) {
		resetDiffFlags(t)
		defer utils.ResetCommandFlags(DesignCmd, t)
		exitCode := 0
		diffExit = func(code int) { exitCode = code }
		var out bytes.Buffer
		DesignCmd.SetOut(&out)
		DesignCmd.SetArgs([]string{"diff", v1, v2, "--exit-code"})
		require.NoError(t, DesignCmd.Execute())
		assert.Equal(t, 1, exitCode)

		exitCode = 0
		out.Reset()
		DesignCmd.SetArgs([]string{"diff", v1, v1, "--exit-code"})
		require.NoError(t, DesignCmd.Execute())
		assert.Equal(t, 0, exitCode)
	})
}

func TestDesignDiff_AgainstAndEvaluated(t *testing.T) {
	dir := t.TempDir()
	v1 := writeTempDesign(t, dir, "v1.yaml", testDesignV1)
	v2Design, err := readDesignFromFile(writeTempDesign(t, dir, "v2.yaml", testDesignV2))
	require.NoError(t, err)

	base := utils.NewTestHelper(t).BaseURL
	_ = utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)

	t.Run("against saved design by ID", func(t *testing.T) {
		resetDiffFlags(t)
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)
		httpmock.Reset()

		id := "00000000-0000-4000-8000-000000000010"
		respBody, err := json.Marshal(models.MesheryPattern{
			Name:        "web-app",
			PatternFile: testDesignV2,
		})
		require.NoError(t, err)
		httpmock.RegisterResponder(http.MethodGet, base+"/api/pattern/"+id, httpmock.NewBytesResponder(http.StatusOK, respBody))

		var out bytes.Buffer
		DesignCmd.SetOut(&out)
		DesignCmd.SetArgs([]string{"diff", "-f", v1, "--against", id})
		require.NoError(t, DesignCmd.Execute())
		assert.Contains(t, out.String(), "server:"+id)
		assert.Contains(t, out.String(), "configuration.spec.replicas: 2 -> 4")
	})

	t.Run("against saved design by exact name", func(t *testing.T) {
		resetDiffFlags(t)
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)
		httpmock.Reset()

		listBody, err := json.Marshal(models.PatternsAPIResponse{
			Page:       0,
			PageSize:   10,
			TotalCount: 2,
			Patterns: []models.MesheryPattern{
				{Name: "web-app-staging", PatternFile: testDesignV1},
				{Name: "web-app", PatternFile: testDesignV2},
			},
		})
		require.NoError(t, err)
		httpmock.RegisterResponder(
			http.MethodGet,
			base+"/api/pattern?populate=pattern_file&search=web-app",
			httpmock.NewBytesResponder(http.StatusOK, listBody),
		)

		var out bytes.Buffer
		DesignCmd.SetOut(&out)
		DesignCmd.SetArgs([]string{"diff", "-f", v1, "--against", "web-app"})
		require.NoError(t, DesignCmd.Execute())
		assert.Contains(t, out.String(), "server:web-app")
		assert.Contains(t, out.String(), "configuration.spec.replicas: 2 -> 4")
	})

	t.Run("evaluated policy preview", func(t *testing.T) {
		resetDiffFlags(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)
		httpmock.Reset()

		evalBody, err := json.Marshal(pattern.EvaluationResponse{Design: v2Design})
		require.NoError(t, err)
		httpmock.RegisterResponder(
			http.MethodPost,
			base+"/api/registry/relationships/evaluate",
			httpmock.NewBytesResponder(http.StatusOK, evalBody),
		)

		var out bytes.Buffer
		DesignCmd.SetOut(&out)
		DesignCmd.SetArgs([]string{"diff", "-f", v1, "--evaluated"})
		require.NoError(t, DesignCmd.Execute())
		assert.Contains(t, out.String(), "(evaluated)")
		assert.Contains(t, out.String(), "configuration.spec.replicas: 2 -> 4")
	})
}

func TestDesignDiff_InvalidFlagCombinations(t *testing.T) {
	tests := []struct {
		name  string
		args  []string
		flags diffDesignFlags
	}{
		{"only one positional file", []string{"a.yaml"}, diffDesignFlags{OutputFormat: "text"}},
		{"against without file", nil, diffDesignFlags{Against: "web", OutputFormat: "text"}},
		{"evaluated without file", nil, diffDesignFlags{Evaluated: true, OutputFormat: "text"}},
		{"both against and evaluated", nil, diffDesignFlags{File: "a.yaml", Against: "web", Evaluated: true, OutputFormat: "text"}},
		{"file without mode flag", nil, diffDesignFlags{File: "a.yaml", OutputFormat: "text"}},
		{"positional args with evaluated", []string{"b.yaml"}, diffDesignFlags{File: "a.yaml", Evaluated: true, OutputFormat: "text"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateDiffMode(tt.args, &tt.flags)
			require.Error(t, err)
		})
	}
}

func TestDesignDiffOutputFormatIsCaseInsensitive(t *testing.T) {
	prev := *diffFlags
	t.Cleanup(func() { *diffFlags = prev })
	set := func(v string) { diffFlags.OutputFormat = v }
	get := func() string { return diffFlags.OutputFormat }

	for _, in := range []string{"TEXT", "JSON", " Yaml "} {
		got, err := runOutputFormatPreRun(t, diffCmd, set, get, in, []string{"a.yaml", "b.yaml"})
		require.NoError(t, err)
		assert.Equal(t, strings.ToLower(strings.TrimSpace(in)), got)
	}

	if _, err := runOutputFormatPreRun(t, diffCmd, set, get, "xml", []string{"a.yaml", "b.yaml"}); !isOutputFormatError(err) {
		t.Fatalf("xml should be rejected as invalid --output-format, got %v", err)
	}
}

type failingWriter struct{ err error }

func (f failingWriter) Write(_ []byte) (int, error) { return 0, f.err }

func TestWriteDiffOutput_PropagatesTextWriteError(t *testing.T) {
	want := errors.New("disk full")
	for _, format := range []string{"text", "json", "yaml"} {
		err := writeDiffOutput(failingWriter{err: want}, &DesignDiff{LeftSource: "a", RightSource: "b"}, format)
		assert.ErrorIs(t, err, want)
		assert.Equal(t, "None", meshkiterrors.GetCode(err), "write error for %s must not be wrapped as ErrMarshal", format)
	}
}

func TestDesignDiff_AmbiguousNameFailsCleanlyForStructuredOutput(t *testing.T) {
	dir := t.TempDir()
	v1 := writeTempDesign(t, dir, "v1.yaml", testDesignV1)

	base := utils.NewTestHelper(t).BaseURL
	_ = utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)

	resetDiffFlags(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.ResetCommandFlags(DesignCmd, t)
	utils.TokenFlag = utils.GetToken(t)
	httpmock.Reset()

	id1 := uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111")
	id2 := uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222")
	listBody, err := json.Marshal(models.PatternsAPIResponse{
		Page:       0,
		PageSize:   10,
		TotalCount: 2,
		Patterns: []models.MesheryPattern{
			{ID: &id1, Name: "web-app", PatternFile: testDesignV1},
			{ID: &id2, Name: "web-app", PatternFile: testDesignV2},
		},
	})
	require.NoError(t, err)
	httpmock.RegisterResponder(
		http.MethodGet,
		base+"/api/pattern?populate=pattern_file&search=web-app",
		httpmock.NewBytesResponder(http.StatusOK, listBody),
	)

	var out bytes.Buffer
	prevSilence := DesignCmd.SilenceUsage
	DesignCmd.SilenceUsage = true
	t.Cleanup(func() { DesignCmd.SilenceUsage = prevSilence })
	DesignCmd.SetOut(&out)
	DesignCmd.SetArgs([]string{"diff", "-f", v1, "--against", "web-app", "--output-format", "json"})
	err = DesignCmd.Execute()
	require.Error(t, err)
	assert.Contains(t, err.Error(), id1.String())
	assert.Contains(t, err.Error(), id2.String())
	assert.Empty(t, out.String(), "stdout must stay clean on structured-output ambiguity error")
}
