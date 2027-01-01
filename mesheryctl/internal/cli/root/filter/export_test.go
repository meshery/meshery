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

package filter

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	exportKumaID    = "c0c6035a-b1b9-412d-aab2-4ed1f1d51f84"
	exportRolloutID = "d0e09134-acb6-4c71-b051-3d5611653f70"
)

func TestExportCmd(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	fixturesDir := filepath.Join(filepath.Dir(filename), "fixtures")
	testContext := utils.NewTestHelper(t)
	base := testContext.BaseURL

	wasm := utils.NewGoldenFile(t, "export.filter.wasm.golden", fixturesDir).Load()
	listURL := base + "/api/filter?pagesize=10000"

	type mock struct {
		url     string
		fixture string
		code    int
		rawBody *string
	}
	empty := ""
	notFound := "filter not found"

	tests := []struct {
		name string
		args []string
		// existing is written to existingFile before the command runs.
		existingFile string
		// danglingLink is a symlink to a missing file, made before the run.
		danglingLink string
		mocks        []mock
		wantErrCode  string
		wantErrText  string
		wantFile     string
		wantLog      string
	}{
		{
			name: "by ID writes <name>.wasm in the current directory",
			args: []string{"export", exportKumaID},
			mocks: []mock{
				{url: listURL, fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: base + "/api/filter/" + exportKumaID, fixture: "export.filter.id.api.response.golden", code: 200},
				{url: base + "/api/filter/download/" + exportKumaID, rawBody: &wasm, code: 200},
			},
			wantFile: "Kuma-Test.wasm",
			wantLog:  "Filter Kuma-Test exported to Kuma-Test.wasm",
		},
		{
			name: "by ID prefix",
			args: []string{"export", "c0c6035a"},
			mocks: []mock{
				{url: listURL, fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: base + "/api/filter/" + exportKumaID, fixture: "export.filter.id.api.response.golden", code: 200},
				{url: base + "/api/filter/download/" + exportKumaID, rawBody: &wasm, code: 200},
			},
			wantFile: "Kuma-Test.wasm",
		},
		{
			// No mock for /api/filter/{id}: the name lookup must be skipped.
			name: "by ID with --output-file does not look up the name",
			args: []string{"export", exportKumaID, "-o", "kuma.wasm"},
			mocks: []mock{
				{url: listURL, fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: base + "/api/filter/download/" + exportKumaID, rawBody: &wasm, code: 200},
			},
			wantFile: "kuma.wasm",
			wantLog:  "Filter " + exportKumaID + " exported to kuma.wasm",
		},
		{
			name: "by name with --output-file",
			args: []string{"export", "RolloutAndIstio", "--output-file", "out/rollout.wasm"},
			mocks: []mock{
				{url: listURL, fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: listURL + "&search=RolloutAndIstio", fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: base + "/api/filter/download/" + exportRolloutID, rawBody: &wasm, code: 200},
			},
			wantFile: "out/rollout.wasm",
			wantLog:  "Filter RolloutAndIstio exported to out/rollout.wasm",
		},
		{
			name:         "existing file is kept without --force",
			args:         []string{"export", "RolloutAndIstio", "-o", "taken.wasm"},
			existingFile: "taken.wasm",
			mocks: []mock{
				{url: listURL, fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: listURL + "&search=RolloutAndIstio", fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: base + "/api/filter/download/" + exportRolloutID, rawBody: &wasm, code: 200},
			},
			wantErrCode: ErrFilterFileExistsCode,
			wantErrText: "taken.wasm",
		},
		{
			name:         "existing file is replaced with --force",
			args:         []string{"export", "RolloutAndIstio", "-o", "taken.wasm", "--force"},
			existingFile: "taken.wasm",
			mocks: []mock{
				{url: listURL, fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: listURL + "&search=RolloutAndIstio", fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: base + "/api/filter/download/" + exportRolloutID, rawBody: &wasm, code: 200},
			},
			wantFile: "taken.wasm",
		},
		{
			name: "empty WASM body is an error, not an empty file",
			args: []string{"export", "RolloutAndIstio"},
			mocks: []mock{
				{url: listURL, fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: listURL + "&search=RolloutAndIstio", fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: base + "/api/filter/download/" + exportRolloutID, rawBody: &empty, code: 200},
			},
			wantErrCode: ErrEmptyFilterFileCode,
			wantErrText: "Meshery Server returned an empty WASM file for filter RolloutAndIstio",
		},
		{
			name: "download failure names the filter as given",
			args: []string{"export", "RolloutAndIstio"},
			mocks: []mock{
				{url: listURL, fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: listURL + "&search=RolloutAndIstio", fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: base + "/api/filter/download/" + exportRolloutID, rawBody: &notFound, code: 404},
			},
			wantErrCode: ErrExportFilterCode,
			wantErrText: "failed to download the WASM file of filter RolloutAndIstio: filter not found",
		},
		{
			name: "download failure names a name prefix as typed",
			args: []string{"export", "Rollout"},
			mocks: []mock{
				{url: listURL, fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: listURL + "&search=Rollout", fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: base + "/api/filter/download/" + exportRolloutID, rawBody: &notFound, code: 404},
			},
			wantErrCode: ErrExportFilterCode,
			wantErrText: "failed to download the WASM file of filter Rollout: filter not found",
		},
		{
			// The file is opened with O_EXCL, so not even a link is followed.
			name:         "a dangling symlink at the output path is not followed without --force",
			args:         []string{"export", "RolloutAndIstio", "-o", "link.wasm"},
			danglingLink: "link.wasm",
			mocks: []mock{
				{url: listURL, fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: listURL + "&search=RolloutAndIstio", fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: base + "/api/filter/download/" + exportRolloutID, rawBody: &wasm, code: 200},
			},
			wantErrCode: ErrFilterFileExistsCode,
			wantErrText: "link.wasm",
		},
		{
			name:        "blank --output-file is rejected",
			args:        []string{"export", "RolloutAndIstio", "--output-file", " "},
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "--output-file cannot be blank",
		},
		{
			name: "unknown name",
			args: []string{"export", "no-such-filter"},
			mocks: []mock{
				{url: listURL, fixture: "delete.filter.list.api.response.golden", code: 200},
			},
			wantErrCode: ErrFilterNotFoundCode,
			wantErrText: "no-such-filter",
		},
		{
			name: "padded name with --output-file",
			args: []string{"export", "  RolloutAndIstio  ", "--output-file", "out/rollout.wasm"},
			mocks: []mock{
				{url: listURL, fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: listURL + "&search=RolloutAndIstio", fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: base + "/api/filter/download/" + exportRolloutID, rawBody: &wasm, code: 200},
			},
			wantFile: "out/rollout.wasm",
			wantLog:  "Filter RolloutAndIstio exported to out/rollout.wasm",
		},
		{
			name: "padded ID with --output-file",
			args: []string{"export", "  " + exportKumaID + "  ", "-o", "kuma.wasm"},
			mocks: []mock{
				{url: listURL, fixture: "delete.filter.list.api.response.golden", code: 200},
				{url: base + "/api/filter/download/" + exportKumaID, rawBody: &wasm, code: 200},
			},
			wantFile: "kuma.wasm",
			wantLog:  "Filter " + exportKumaID + " exported to kuma.wasm",
		},
		{
			name: "unknown padded name is trimmed in error",
			args: []string{"export", "  no-such-filter  "},
			mocks: []mock{
				{url: listURL, fixture: "delete.filter.list.api.response.golden", code: 200},
			},
			wantErrCode: ErrFilterNotFoundCode,
			wantErrText: "prefix no-such-filter does not exist",
		},
		{
			name:        "empty argument",
			args:        []string{"export", ""},
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: errFilterNameOrIDNotProvided,
		},
		{
			name:        "whitespace-only argument",
			args:        []string{"export", "   "},
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: errFilterNameOrIDNotProvided,
		},
		{
			name:        "no argument",
			args:        []string{"export"},
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: errFilterNameOrIDNotProvided,
		},
		{
			name:        "too many arguments",
			args:        []string{"export", "a", "b"},
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "expected exactly one positional argument, got 2",
		},
	}

	_ = utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() { filterExportFlags.OutputFile, filterExportFlags.Force = "", false }()
			defer utils.ResetCommandFlags(FilterCmd, t)
			utils.TokenFlag = utils.GetToken(t)

			dir := t.TempDir()
			t.Chdir(dir)
			require.NoError(t, os.MkdirAll(filepath.Join(dir, "out"), 0o755))
			if tt.existingFile != "" {
				require.NoError(t, os.WriteFile(tt.existingFile, []byte("keep me"), 0o644))
			}
			if tt.danglingLink != "" {
				if runtime.GOOS == "windows" {
					t.Skip("symlinks need extra privileges on Windows")
				}
				require.NoError(t, os.Symlink("missing-target.wasm", tt.danglingLink))
			}

			httpmock.Reset()
			for _, m := range tt.mocks {
				body := ""
				if m.rawBody != nil {
					body = *m.rawBody
				} else {
					body = utils.NewGoldenFile(t, m.fixture, fixturesDir).Load()
				}
				httpmock.RegisterResponder("GET", m.url, httpmock.NewStringResponder(m.code, body))
			}

			buf := utils.SetupMeshkitLoggerTesting(t, false)
			FilterCmd.SetArgs(tt.args)
			FilterCmd.SetOut(buf)
			err := FilterCmd.Execute()

			if tt.wantErrCode != "" {
				require.Error(t, err)
				assert.Equal(t, tt.wantErrCode, meshkiterrors.GetCode(err))
				assert.Contains(t, err.Error(), tt.wantErrText)
				if tt.existingFile != "" {
					got, readErr := os.ReadFile(tt.existingFile)
					require.NoError(t, readErr)
					assert.Equal(t, "keep me", string(got), "existing file must not change")
				}
				entries, _ := os.ReadDir(dir)
				for _, e := range entries {
					if e.Name() != "out" && e.Name() != tt.existingFile && e.Name() != tt.danglingLink {
						t.Errorf("unexpected file %q written on error", e.Name())
					}
				}
				return
			}

			require.NoError(t, err)
			got, err := os.ReadFile(tt.wantFile)
			require.NoError(t, err)
			assert.Equal(t, wasm, string(got))
			if tt.wantLog != "" {
				assert.Contains(t, buf.String(), tt.wantLog)
			}
		})
	}
}

func TestExportFileName(t *testing.T) {
	tests := []struct{ name, id, want string }{
		{"Kuma-Test", "id", "Kuma-Test.wasm"},
		{"my filter v1.2", "id", "my-filter-v1.2.wasm"},
		{"../../etc/passwd", "id", "etc-passwd.wasm"},
		{`dir\file`, "id", "dir-file.wasm"},
		{"already.wasm", "id", "already.wasm"},
		{"  ", "c0c6035a", "c0c6035a.wasm"},
		{"...", "c0c6035a", "c0c6035a.wasm"},
		{strings.Repeat("a", 250), "c0c6035a", strings.Repeat("a", 250) + ".wasm"},
		{strings.Repeat("a", 251), "c0c6035a", "c0c6035a.wasm"},
	}
	for _, tt := range tests {
		got := exportFileName(tt.name, tt.id)
		assert.Equal(t, tt.want, got, "exportFileName(%q)", tt.name)
		assert.False(t, strings.ContainsAny(got, `/\`), "file name %q must not contain a path separator", got)
	}
}

func TestExportErrorsKeepSpacing(t *testing.T) {
	err := ErrExportFilter(assert.AnError, "abc", "export")
	assert.Equal(t, "failed to download the WASM file of filter abc: "+assert.AnError.Error(), meshkiterrors.GetLDescription(err))
	assert.Equal(t, "Meshery Server returned an empty WASM file for filter abc", meshkiterrors.GetLDescription(ErrEmptyFilterFile("abc", "export")))
	assert.Equal(t, "refusing to overwrite existing file x.wasm", meshkiterrors.GetLDescription(ErrFilterFileExists("x.wasm", "export")))
	assert.Contains(t, meshkiterrors.GetRemedy(ErrFilterFileExists("x.wasm", "export")), "reference/mesheryctl/filter/export")
}
