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

package environments

import (
	"encoding/json"
	"io"
	"net/http"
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
	updateEnvID = "d56fb25b-f92c-4cd6-821b-2cfd6bb87259"
	updateOrgID = "2d2c0b60-076a-4f0a-8a63-de538570a553"
)

func TestUpdateEnvironment(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	fixturesDir := filepath.Join(filepath.Dir(filename), "fixtures")
	testContext := utils.NewTestHelper(t)
	envURL := testContext.BaseURL + "/api/environments/" + updateEnvID
	stored := utils.NewGoldenFile(t, "update.environment.get.response.golden", fixturesDir).Load()

	tests := []struct {
		name        string
		args        []string
		getCode     int
		getBody     string
		putCode     int
		putBody     string
		wantErrCode string
		wantErrText string
		// wantSent holds the fields the PUT body must carry.
		wantSent map[string]any
		wantLog  string
		noPut    bool
	}{
		{
			name:    "rename keeps description, organization and metadata",
			args:    []string{"update", updateEnvID, "--name", "  production  ", "--orgId", updateOrgID},
			getCode: 200, getBody: stored, putCode: 200,
			wantSent: map[string]any{
				"name":           "production",
				"description":    "shared staging clusters",
				"organizationId": updateOrgID,
				"metadata":       map[string]any{"team": "platform"},
			},
			wantLog: "Environment production (ID " + updateEnvID + ") has been updated",
		},
		{
			name:    "description only keeps the name",
			args:    []string{"update", updateEnvID, "-d", "moved to the new region", "--orgId", updateOrgID},
			getCode: 200, getBody: stored, putCode: 200,
			wantSent: map[string]any{
				"name":           "staging",
				"description":    "moved to the new region",
				"organizationId": updateOrgID,
			},
		},
		{
			name:    "description is trimmed",
			args:    []string{"update", updateEnvID, "--description", "  staging  ", "--orgId", updateOrgID},
			getCode: 200, getBody: stored, putCode: 200,
			wantSent: map[string]any{"name": "staging", "description": "staging"},
		},
		{
			name:    "a dashless orgId names the same organization",
			args:    []string{"update", updateEnvID, "--name", "x", "--orgId", strings.ReplaceAll(updateOrgID, "-", "")},
			getCode: 200, getBody: stored, putCode: 200,
			wantSent: map[string]any{"name": "x", "organizationId": updateOrgID},
		},
		{
			name:    "an environment of another organization is not updated",
			args:    []string{"update", updateEnvID, "--name", "x", "--orgId", updateOrgID},
			getCode: 200, getBody: strings.Replace(stored, updateOrgID, "7b1e6f3a-9c2d-4e5f-8a7b-6c5d4e3f2a1b", 1),
			noPut:       true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "environment " + updateEnvID + " belongs to organization 7b1e6f3a-9c2d-4e5f-8a7b-6c5d4e3f2a1b, not " + updateOrgID,
		},
		{
			name:    "missing environment is reported, nothing is sent",
			args:    []string{"update", updateEnvID, "--name", "x", "--orgId", updateOrgID},
			getCode: 404, getBody: "environment not found",
			noPut:       true,
			wantErrCode: ErrUpdateEnvironmentCode,
			wantErrText: "environment not found",
		},
		{
			name:    "server error on PUT",
			args:    []string{"update", updateEnvID, "--name", "x", "--orgId", updateOrgID},
			getCode: 200, getBody: stored, putCode: 500, putBody: "database is locked",
			wantErrCode: ErrUpdateEnvironmentCode,
			wantErrText: "database is locked",
		},
		{
			name:    "refused GET keeps the server's message",
			args:    []string{"update", updateEnvID, "--name", "x", "--orgId", updateOrgID},
			getCode: 403, getBody: "missing permission to view environments",
			noPut:       true,
			wantErrCode: ErrUpdateEnvironmentCode,
			wantErrText: "Response Status Code 403. Server emitted an error: missing permission to view environments",
		},
		{
			name:    "refused PUT keeps the server's message",
			args:    []string{"update", updateEnvID, "--name", "x", "--orgId", updateOrgID},
			getCode: 200, getBody: stored, putCode: 409, putBody: "environment name already in use",
			wantErrCode: ErrUpdateEnvironmentCode,
			wantErrText: "Response Status Code 409. Server emitted an error: environment name already in use",
		},
		{
			name:        "expired token on GET keeps the login error",
			args:        []string{"update", updateEnvID, "--name", "x", "--orgId", updateOrgID},
			getCode:     302,
			noPut:       true,
			wantErrCode: utils.ErrInvalidTokenCode,
			wantErrText: "mesheryctl system login",
		},
		{
			name:    "expired token on PUT keeps the login error",
			args:    []string{"update", updateEnvID, "--name", "x", "--orgId", updateOrgID},
			getCode: 200, getBody: stored, putCode: 302,
			wantErrCode: utils.ErrInvalidTokenCode,
			wantErrText: "mesheryctl system login",
		},
		{
			name:        "no flags",
			args:        []string{"update", updateEnvID, "--orgId", updateOrgID},
			noPut:       true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "nothing to update",
		},
		{
			name:        "blank name",
			args:        []string{"update", updateEnvID, "--name", " ", "--orgId", updateOrgID},
			noPut:       true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "--name cannot be empty",
		},
		{
			name:        "empty description",
			args:        []string{"update", updateEnvID, "--description", "", "--orgId", updateOrgID},
			noPut:       true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "--description cannot be empty",
		},
		{
			name:        "missing orgId",
			args:        []string{"update", updateEnvID, "--name", "x"},
			noPut:       true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "[ orgId ] isn't specified",
		},
		{
			name:        "invalid orgId",
			args:        []string{"update", updateEnvID, "--name", "x", "--orgId", "not-a-uuid"},
			noPut:       true,
			wantErrCode: utils.ErrInvalidUUIDCode,
			wantErrText: "invalid orgId: not-a-uuid",
		},
		{
			name:        "invalid ID",
			args:        []string{"update", "not-a-uuid", "--name", "x", "--orgId", updateOrgID},
			noPut:       true,
			wantErrCode: utils.ErrInvalidUUIDCode,
			wantErrText: "invalid environment ID: not-a-uuid",
		},
		{
			name:        "missing ID",
			args:        []string{"update"},
			noPut:       true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "[ Environment ID ] isn't specified",
		},
		{
			name:        "too many arguments",
			args:        []string{"update", updateEnvID, "extra", "--name", "x", "--orgId", updateOrgID},
			noPut:       true,
			wantErrCode: utils.ErrInvalidArgumentCode,
			wantErrText: "too many arguments specified",
		},
	}

	_ = utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer utils.ResetCommandFlags(EnvironmentCmd, t)
			utils.TokenFlag = utils.GetToken(t)
			httpmock.Reset()

			if tt.getCode != 0 {
				httpmock.RegisterResponder(http.MethodGet, envURL+"?orgId="+updateOrgID, httpmock.NewStringResponder(tt.getCode, tt.getBody))
			}
			var sent map[string]any
			putCalls := 0
			httpmock.RegisterResponder(http.MethodPut, envURL, func(req *http.Request) (*http.Response, error) {
				putCalls++
				raw, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				if err := json.Unmarshal(raw, &sent); err != nil {
					t.Errorf("PUT body is not JSON: %v (%s)", err, raw)
				}
				if got := req.Header.Get("Content-Type"); got != "application/json" {
					t.Errorf("Content-Type = %q, want application/json", got)
				}
				return httpmock.NewStringResponse(tt.putCode, tt.putBody), nil
			})

			buf := utils.SetupMeshkitLoggerTesting(t, false)
			EnvironmentCmd.SetArgs(tt.args)
			EnvironmentCmd.SetOut(buf)
			err := EnvironmentCmd.Execute()

			if tt.getCode == 0 {
				assert.Zero(t, httpmock.GetTotalCallCount(), "no request may be sent")
			}
			if tt.noPut {
				assert.Zero(t, putCalls, "no PUT may be sent")
			}
			if tt.wantErrCode != "" {
				require.Error(t, err)
				assert.Equal(t, tt.wantErrCode, meshkiterrors.GetCode(err))
				assert.Contains(t, err.Error(), tt.wantErrText)
				return
			}

			require.NoError(t, err)
			require.Equal(t, 1, putCalls)
			for k, want := range tt.wantSent {
				assert.Equal(t, want, sent[k], "PUT field %q", k)
			}
			assert.NotContains(t, sent, "purpose", "purpose is not client-settable")
			if tt.wantLog != "" {
				assert.Contains(t, buf.String(), tt.wantLog)
			}
		})
	}
}

func TestErrUpdateEnvironmentNamesTheEnvironment(t *testing.T) {
	err := errUpdateEnvironment(updateEnvID, utils.ErrNotFound(assert.AnError))
	assert.Equal(t, "Failed to update environment "+updateEnvID, meshkiterrors.GetSDescription(err))
	assert.Equal(t, "There was an error while updating the environment: "+assert.AnError.Error(), meshkiterrors.GetLDescription(err))
}
