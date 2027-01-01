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

const (
	cloneNginxID = "a12b3c4d-5e6f-4890-abcd-ef1234567890"
	cloneNewID   = "c9d8e7f6-5a4b-4c3d-9e2f-1a0b9c8d7e6f"
)

func TestCloneDesign(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	fixturesDir := filepath.Join(filepath.Dir(filename), "fixtures")
	base := utils.NewTestHelper(t).BaseURL
	list := utils.NewGoldenFile(t, "clone.design.list.response.golden", fixturesDir).Load()
	view := utils.NewGoldenFile(t, "clone.design.view.response.golden", fixturesDir).Load()

	idListURL := base + "/api/pattern?populate=pattern_file&pagesize=10000"
	nameListURL := base + "/api/pattern?pagesize=10000"
	cloneURL := base + "/api/pattern/clone/" + cloneNginxID

	type get struct{ url, body string }
	tests := []struct {
		name        string
		args        []string
		gets        []get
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
			args:      []string{"clone", "nginx-demo"},
			gets:      []get{{idListURL, list}, {nameListURL, list}, {nameListURL + "&search=nginx-demo", list}},
			cloneCode: 200,
			wantName:  "nginx-demo (Copy)",
			wantLog:   `Design nginx-demo cloned as "nginx-demo (Copy)" (ID ` + cloneNewID + ")",
		},
		{
			name:      "by ID reads the source name for the default",
			args:      []string{"clone", cloneNginxID},
			gets:      []get{{idListURL, list}, {base + "/api/pattern/" + cloneNginxID, view}},
			cloneCode: 200,
			wantName:  "nginx-demo (Copy)",
		},
		{
			name:      "by ID prefix with --name does not read the source",
			args:      []string{"clone", "a12b3c4d", "--name", "  nginx-staging  "},
			gets:      []get{{idListURL, list}},
			cloneCode: 200,
			wantName:  "nginx-staging",
			wantLog:   `cloned as "nginx-staging" (ID ` + cloneNewID + ")",
		},
		{
			name:      "an object response is accepted too",
			args:      []string{"clone", cloneNginxID, "-n", "copy"},
			gets:      []get{{idListURL, list}},
			cloneCode: 200,
			cloneResp: `{"id": "` + cloneNewID + `", "name": "copy"}`,
			wantName:  "copy",
			wantLog:   `cloned as "copy" (ID ` + cloneNewID + ")",
		},
		{
			name:      "an unreadable response still reports the clone",
			args:      []string{"clone", cloneNginxID, "-n", "copy"},
			gets:      []get{{idListURL, list}},
			cloneCode: 200,
			cloneResp: `ok`,
			wantName:  "copy",
			wantLog:   `Design ` + cloneNginxID + ` cloned as "copy"`,
		},
		{
			name:        "server failure keeps its message",
			args:        []string{"clone", cloneNginxID, "-n", "copy"},
			gets:        []get{{idListURL, list}},
			cloneCode:   500,
			cloneResp:   "database is locked",
			wantName:    "copy",
			wantErrCode: ErrCloneDesignCode,
			wantErrText: "Meshery Server could not clone design " + cloneNginxID + ": database is locked",
		},
		{
			name:        "unknown name",
			args:        []string{"clone", "no-such-design"},
			gets:        []get{{idListURL, list}, {nameListURL, list}},
			noClone:     true,
			wantErrCode: ErrDesignsNotFoundCode,
			wantErrText: "no-such-design",
		},
		{
			name:      "by padded name trims whitespace",
			args:      []string{"clone", "  nginx-demo  "},
			gets:      []get{{idListURL, list}, {nameListURL, list}, {nameListURL + "&search=nginx-demo", list}},
			cloneCode: 200,
			wantName:  "nginx-demo (Copy)",
			wantLog:   `Design nginx-demo cloned as "nginx-demo (Copy)" (ID ` + cloneNewID + ")",
		},
		{
			name:      "by padded ID trims whitespace",
			args:      []string{"clone", "  " + cloneNginxID + "  "},
			gets:      []get{{idListURL, list}, {base + "/api/pattern/" + cloneNginxID, view}},
			cloneCode: 200,
			wantName:  "nginx-demo (Copy)",
			wantLog:   `Design ` + cloneNginxID + ` cloned as "nginx-demo (Copy)" (ID ` + cloneNewID + ")",
		},
		{
			name:        "unknown padded name trims error output",
			args:        []string{"clone", "  no-such-design  "},
			gets:        []get{{idListURL, list}, {nameListURL, list}},
			noClone:     true,
			wantErrCode: ErrDesignsNotFoundCode,
			wantErrText: "No Design found with name, ID or at path: no-such-design",
		},
		{
			name:        "blank --name is rejected before any request",
			args:        []string{"clone", "nginx-demo", "--name", " "},
			noClone:     true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "--name cannot be empty",
		},
		{
			name:        "missing argument shows clone's own usage",
			args:        []string{"clone"},
			noClone:     true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "Usage: mesheryctl design clone [design-name | ID] [--name new-name]",
		},
		{
			name:        "empty argument shows clone's own usage",
			args:        []string{"clone", ""},
			noClone:     true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "Usage: mesheryctl design clone [design-name | ID] [--name new-name]",
		},
		{
			name:        "whitespace-only argument shows clone's own usage",
			args:        []string{"clone", "   \t  "},
			noClone:     true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "Usage: mesheryctl design clone [design-name | ID] [--name new-name]",
		},
		{
			name:        "unquoted multi-word name",
			args:        []string{"clone", "nginx", "demo"},
			noClone:     true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "quote names that contain spaces",
		},
	}

	_ = utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer utils.ResetCommandFlags(DesignCmd, t)
			utils.TokenFlag = utils.GetToken(t)
			httpmock.Reset()

			for _, g := range tt.gets {
				httpmock.RegisterResponder(http.MethodGet, g.url, httpmock.NewStringResponder(200, g.body))
			}
			var sent map[string]any
			calls := 0
			httpmock.RegisterResponder(http.MethodPost, cloneURL, func(req *http.Request) (*http.Response, error) {
				calls++
				raw, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				require.NoError(t, json.Unmarshal(raw, &sent))
				assert.Equal(t, "application/json", req.Header.Get("Content-Type"))
				resp := tt.cloneResp
				if resp == "" {
					resp = `[{"id": "` + cloneNewID + `", "name": ` + string(mustJSON(t, sent["name"])) + `}]`
				}
				return httpmock.NewStringResponse(tt.cloneCode, resp), nil
			})

			buf := utils.SetupMeshkitLoggerTesting(t, false)
			DesignCmd.SetArgs(tt.args)
			DesignCmd.SetOut(buf)
			err := DesignCmd.Execute()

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

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}
