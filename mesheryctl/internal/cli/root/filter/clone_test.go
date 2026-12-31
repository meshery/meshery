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
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const cloneNewFilterID = "e1f2a3b4-c5d6-4e7f-8a9b-0c1d2e3f4a5b"

func TestCloneCmd(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	fixturesDir := filepath.Join(filepath.Dir(filename), "fixtures")
	base := utils.NewTestHelper(t).BaseURL
	list := utils.NewGoldenFile(t, "delete.filter.list.api.response.golden", fixturesDir).Load()
	kuma := utils.NewGoldenFile(t, "export.filter.id.api.response.golden", fixturesDir).Load()

	listURL := base + "/api/filter?pagesize=10000"

	type get struct{ url, body string }
	tests := []struct {
		name        string
		args        []string
		gets        []get
		sourceID    string // filter the clone request is sent for
		cloneCode   int
		cloneResp   string // empty: one-element array with the requested name
		wantName    string // name sent in the clone body
		wantLog     string
		wantErrCode string
		wantErrText string
		noClone     bool
	}{
		{
			name:      "by name uses the UI's default copy name",
			args:      []string{"clone", "RolloutAndIstio"},
			gets:      []get{{listURL, list}, {listURL + "&search=RolloutAndIstio", list}},
			sourceID:  exportRolloutID,
			cloneCode: 200,
			wantName:  "RolloutAndIstio (Copy)",
			wantLog:   `Filter RolloutAndIstio cloned as "RolloutAndIstio (Copy)" (ID ` + cloneNewFilterID + ")",
		},
		{
			name:      "by ID reads the source name for the default",
			args:      []string{"clone", exportKumaID},
			gets:      []get{{listURL, list}, {base + "/api/filter/" + exportKumaID, kuma}},
			sourceID:  exportKumaID,
			cloneCode: 200,
			wantName:  "Kuma-Test (Copy)",
		},
		{
			name:      "by ID prefix with --name does not read the source",
			args:      []string{"clone", "c0c6035a", "--name", "  kuma-staging  "},
			gets:      []get{{listURL, list}},
			sourceID:  exportKumaID,
			cloneCode: 200,
			wantName:  "kuma-staging",
			wantLog:   `cloned as "kuma-staging" (ID ` + cloneNewFilterID + ")",
		},
		{
			name:      "an object response is accepted too",
			args:      []string{"clone", exportKumaID, "-n", "copy"},
			gets:      []get{{listURL, list}},
			sourceID:  exportKumaID,
			cloneCode: 200,
			cloneResp: `{"id": "` + cloneNewFilterID + `", "name": "copy"}`,
			wantName:  "copy",
			wantLog:   `cloned as "copy" (ID ` + cloneNewFilterID + ")",
		},
		{
			name:      "an unreadable response still reports the clone",
			args:      []string{"clone", exportKumaID, "-n", "copy"},
			gets:      []get{{listURL, list}},
			sourceID:  exportKumaID,
			cloneCode: 200,
			cloneResp: `ok`,
			wantName:  "copy",
			wantLog:   `Filter ` + exportKumaID + ` cloned as "copy"`,
		},
		{
			name:        "server failure keeps its message",
			args:        []string{"clone", "RolloutAndIstio", "-n", "copy"},
			gets:        []get{{listURL, list}, {listURL + "&search=RolloutAndIstio", list}},
			sourceID:    exportRolloutID,
			cloneCode:   500,
			cloneResp:   "database is locked",
			wantName:    "copy",
			wantErrCode: ErrCloneFilterCode,
			wantErrText: "Meshery Server could not clone filter RolloutAndIstio: database is locked",
		},
		{
			name:        "unknown name",
			args:        []string{"clone", "no-such-filter"},
			gets:        []get{{listURL, list}, {listURL + "&search=no-such-filter", list}},
			noClone:     true,
			wantErrCode: ErrFilterNotFoundCode,
			wantErrText: "no-such-filter",
		},
		{
			name:      "by padded name trims whitespace",
			args:      []string{"clone", "  RolloutAndIstio  "},
			gets:      []get{{listURL, list}, {listURL + "&search=RolloutAndIstio", list}},
			sourceID:  exportRolloutID,
			cloneCode: 200,
			wantName:  "RolloutAndIstio (Copy)",
			wantLog:   `Filter RolloutAndIstio cloned as "RolloutAndIstio (Copy)" (ID ` + cloneNewFilterID + ")",
		},
		{
			name:      "by padded ID trims whitespace",
			args:      []string{"clone", "  " + exportKumaID + "  "},
			gets:      []get{{listURL, list}, {base + "/api/filter/" + exportKumaID, kuma}},
			sourceID:  exportKumaID,
			cloneCode: 200,
			wantName:  "Kuma-Test (Copy)",
			wantLog:   `Filter ` + exportKumaID + ` cloned as "Kuma-Test (Copy)" (ID ` + cloneNewFilterID + ")",
		},
		{
			name:        "unknown padded name trims error output",
			args:        []string{"clone", "  no-such-filter  "},
			gets:        []get{{listURL, list}, {listURL + "&search=no-such-filter", list}},
			noClone:     true,
			wantErrCode: ErrFilterNotFoundCode,
			wantErrText: "filter with name or ID having prefix no-such-filter does not exist",
		},
		{
			name:        "blank --name is rejected before any request",
			args:        []string{"clone", "RolloutAndIstio", "--name", " "},
			noClone:     true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "--name cannot be empty",
		},
		{
			name:        "missing argument shows clone's usage",
			args:        []string{"clone"},
			noClone:     true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "Usage: mesheryctl filter clone [filter-name | ID] [--name new-name]",
		},
		{
			name:        "empty argument shows clone's usage",
			args:        []string{"clone", ""},
			noClone:     true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "Usage: mesheryctl filter clone [filter-name | ID] [--name new-name]",
		},
		{
			name:        "whitespace-only argument shows clone's usage",
			args:        []string{"clone", "   \t  "},
			noClone:     true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "Usage: mesheryctl filter clone [filter-name | ID] [--name new-name]",
		},
		{
			name:        "unquoted multi-word name",
			args:        []string{"clone", "Rollout", "AndIstio"},
			noClone:     true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "quote names that contain spaces",
		},
	}

	_ = utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer utils.ResetCommandFlags(FilterCmd, t)
			utils.TokenFlag = utils.GetToken(t)
			httpmock.Reset()

			for _, g := range tt.gets {
				httpmock.RegisterResponder(http.MethodGet, g.url, httpmock.NewStringResponder(200, g.body))
			}
			var sent map[string]any
			calls := 0
			for _, id := range []string{exportKumaID, exportRolloutID} {
				id := id
				httpmock.RegisterResponder(http.MethodPost, base+"/api/filter/clone/"+id, func(req *http.Request) (*http.Response, error) {
					calls++
					assert.Equal(t, tt.sourceID, id, "clone sent for the wrong filter")
					raw, err := io.ReadAll(req.Body)
					if err != nil {
						return nil, err
					}
					require.NoError(t, json.Unmarshal(raw, &sent))
					assert.Equal(t, "application/json", req.Header.Get("Content-Type"))
					resp := tt.cloneResp
					if resp == "" {
						name, err := json.Marshal(sent["name"])
						require.NoError(t, err)
						resp = `[{"id": "` + cloneNewFilterID + `", "name": ` + string(name) + `}]`
					}
					return httpmock.NewStringResponse(tt.cloneCode, resp), nil
				})
			}

			buf := utils.SetupMeshkitLoggerTesting(t, false)
			FilterCmd.SetArgs(tt.args)
			FilterCmd.SetOut(buf)
			err := FilterCmd.Execute()

			if tt.noClone {
				assert.Zero(t, calls, "no clone request may be sent")
			} else {
				assert.Equal(t, 1, calls)
				assert.Equal(t, map[string]any{"name": tt.wantName}, sent)
			}
			if tt.wantErrCode != "" {
				require.Error(t, err)
				assert.Equal(t, tt.wantErrCode, meshkiterrors.GetCode(err))
				assert.Contains(t, err.Error(), tt.wantErrText)
				return
			}
			require.NoError(t, err)
			if tt.wantLog != "" {
				assert.Contains(t, buf.String(), tt.wantLog)
			}
		})
	}
}

func TestErrCloneFilterKeepsAPlainCause(t *testing.T) {
	err := ErrCloneFilter(assert.AnError, "RolloutAndIstio", "clone")
	assert.Equal(t, "Meshery Server could not clone filter RolloutAndIstio: "+assert.AnError.Error(), meshkiterrors.GetLDescription(err))
	assert.Equal(t, ErrCloneFilterCode, meshkiterrors.GetCode(err))
}
