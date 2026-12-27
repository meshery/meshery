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
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

const (
	workspaceTestID    = "3f6b1c2d-8e4a-4b5c-9d7e-1a2b3c4d5e6f"
	workspaceTestEnvID = "d56fb25b-f92c-4cd6-821b-2cfd6bb87259"
)

func TestWorkspaceEnvironment(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	listUsage := "Usage: mesheryctl workspace environment list [workspaceId]\nRun 'mesheryctl workspace environment list --help' to see detailed help message"
	addUsage := "Usage: mesheryctl workspace environment add [workspaceId] [environmentId]\nRun 'mesheryctl workspace environment add --help' to see detailed help message"
	removeUsage := "Usage: mesheryctl workspace environment remove [workspaceId] [environmentId]\nRun 'mesheryctl workspace environment remove --help' to see detailed help message"
	pairPath := fmt.Sprintf("/api/workspaces/%s/environments/%s", workspaceTestID, workspaceTestEnvID)

	errorBody := utils.NewGoldenFile(t, "workspace.environment.error.response.golden", filepath.Join(currDir, "fixtures")).Load()

	tests := []utils.MesheryCommandTest{
		{
			Name:          "no subcommand is an error",
			Args:          []string{"environment"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("no subcommand specified. Usage: mesheryctl workspace environment [subcommand]\nRun 'mesheryctl workspace environment --help' to see detailed help message")),
		},
		{
			Name:          "list without a workspace ID",
			Args:          []string{"environment", "list"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("[ workspace ID ] isn't specified\n\n%s", listUsage)),
		},
		{
			Name:          "list with an invalid workspace ID",
			Args:          []string{"environment", "list", "not-a-uuid"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidUUID(fmt.Errorf("invalid workspace ID: not-a-uuid")),
		},
		{
			Name:          "list with a page below 1",
			Args:          []string{"environment", "list", workspaceTestID, "--page", "0"},
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(errors.New("Invalid value for --page '0'")),
		},
		{
			Name:          "list with a page size below 1",
			Args:          []string{"environment", "list", workspaceTestID, "--pagesize", "0"},
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(errors.New("Invalid value for --pagesize '0'")),
		},
		{
			Name:          "list with a page size above 100",
			Args:          []string{"environment", "list", workspaceTestID, "--pagesize", "101"},
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(errors.New("Invalid value for --pagesize '101'")),
		},
		{
			Name:             "add sends POST for the pair",
			Args:             []string{"environment", "add", workspaceTestID, workspaceTestEnvID},
			HttpMethod:       "POST",
			HttpStatusCode:   200,
			URL:              pairPath,
			Fixture:          "workspace.environment.add.response.golden",
			ExpectedResponse: "workspace.environment.add.success.golden",
		},
		{
			Name:          "add without an environment ID",
			Args:          []string{"environment", "add", workspaceTestID},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("[ environment ID ] isn't specified\n\n%s", addUsage)),
		},
		{
			Name:          "add with an invalid environment ID",
			Args:          []string{"environment", "add", workspaceTestID, "nope"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidUUID(fmt.Errorf("invalid environment ID: nope")),
		},
		{
			Name:          "add with too many arguments",
			Args:          []string{"environment", "add", workspaceTestID, workspaceTestEnvID, "extra"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", addUsage)),
		},
		{
			Name:             "remove sends DELETE for the pair",
			Args:             []string{"environment", "remove", workspaceTestID, workspaceTestEnvID},
			HttpMethod:       "DELETE",
			HttpStatusCode:   200,
			URL:              pairPath,
			Fixture:          "workspace.environment.remove.response.golden",
			ExpectedResponse: "workspace.environment.remove.success.golden",
		},
		{
			Name:             "remove failure keeps the server's message",
			Args:             []string{"environment", "remove", workspaceTestID, workspaceTestEnvID},
			HttpMethod:       "DELETE",
			HttpStatusCode:   404,
			URL:              pairPath,
			Fixture:          "workspace.environment.error.response.golden",
			ExpectedResponse: "workspace.environment.remove.error.golden",
			ExpectError:      true,
			IsOutputGolden:   true,
		},
		{
			Name:           "a login or server failure keeps its own error",
			Args:           []string{"environment", "add", workspaceTestID, workspaceTestEnvID},
			HttpMethod:     "POST",
			HttpStatusCode: 500,
			URL:            pairPath,
			Fixture:        "workspace.environment.error.response.golden",
			ExpectError:    true,
			ExpectedError:  utils.ErrMesheryServerInternalError(errors.New(errorBody)),
		},
		{
			Name:          "remove without IDs",
			Args:          []string{"environment", "remove"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("[ workspace ID ] isn't specified\n\n%s", removeUsage)),
		},
		{
			Name:          "remove with an invalid workspace ID",
			Args:          []string{"environment", "remove", "nope", workspaceTestEnvID},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidUUID(fmt.Errorf("invalid workspace ID: nope")),
		},
		{
			Name:          "an unknown subcommand is an error",
			Args:          []string{"environment", "assign"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("'assign' is an invalid subcommand. Use 'mesheryctl workspace environment --help' to display usage guide")),
		},
	}

	mesheryctlflags.InitValidators(WorkSpaceCmd)
	utils.InvokeMesheryctlTestCommand(t, update, WorkSpaceCmd, tests, currDir, "workspace")
}

func TestWorkspaceEnvironmentList(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	tests := []utils.MesheryListCommandTest{
		{
			Name:             "list shows the environments of a workspace",
			Args:             []string{"environment", "list", workspaceTestID},
			URL:              fmt.Sprintf("/api/workspaces/%s/environments?page=0&pagesize=10", workspaceTestID),
			Fixture:          "workspace.environment.list.response.golden",
			ExpectedResponse: "workspace.environment.list.success.golden",
		},
		{
			Name:             "list asks for the requested page",
			Args:             []string{"environment", "list", workspaceTestID, "--page", "2", "--pagesize", "5"},
			URL:              fmt.Sprintf("/api/workspaces/%s/environments?page=1&pagesize=5", workspaceTestID),
			Fixture:          "workspace.environment.list.response.golden",
			ExpectedResponse: "workspace.environment.list.page2.golden",
		},
	}

	mesheryctlflags.InitValidators(WorkSpaceCmd)
	// Each call starts with no responders, so a case fails when it requests
	// the previous case's page.
	for _, tt := range tests {
		utils.InvokeMesheryctlTestListCommand(t, update, WorkSpaceCmd, []utils.MesheryListCommandTest{tt}, currDir, "workspace")
	}
}

func TestErrWorkspaceEnvironmentNamesBothIDs(t *testing.T) {
	err := errWorkspaceEnvironment("add environment to", workspaceTestID, workspaceTestEnvID, errors.New("boom"))
	want := "Meshery Server could not add environment to workspace " + workspaceTestID + " (environment " + workspaceTestEnvID + "): boom"
	if got := meshkiterrors.GetLDescription(err); got != want {
		t.Errorf("long description = %q, want %q", got, want)
	}
	if got := meshkiterrors.GetCode(err); got != ErrWorkspaceEnvironmentCode {
		t.Errorf("code = %q, want %q", got, ErrWorkspaceEnvironmentCode)
	}
}

func TestServerMessage(t *testing.T) {
	for name, tt := range map[string]struct{ text, want string }{
		"long description wins":    {`{"error":"Unable to list","longDescription":["not found"]}`, "not found"},
		"error alone":              {`{"error":"workspace not found"}`, "workspace not found"},
		"text before the body":     {`Status 403: {"error":"denied"}`, "Status 403: denied"},
		"plain text":               {"workspace not found", "workspace not found"},
		"JSON without a message":   {`{"status":"denied"}`, `{"status":"denied"}`},
		"braces that are not JSON": {"bad value {id}", "bad value {id}"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := serverMessage(tt.text); got != tt.want {
				t.Errorf("serverMessage(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}

// A 400, 403 or 404 on a list page is a refusal and names the workspace; a 500
// keeps the internal server error code.
func TestWorkspaceEnvironmentListFailureKeepsItsError(t *testing.T) {
	mesheryctlflags.InitValidators(WorkSpaceCmd)
	for status, want := range map[int]string{
		400: ErrWorkspaceEnvironmentCode,
		403: ErrWorkspaceEnvironmentCode,
		404: ErrWorkspaceEnvironmentCode,
		500: utils.ErrMesheryServerInternalErrorCode,
	} {
		testContext := utils.InitTestEnvironment(t)
		utils.TokenFlag = utils.GetToken(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/workspaces/"+workspaceTestID+"/environments?page=0&pagesize=10",
			httpmock.NewStringResponder(status, `{"error":"Unable to list the environments of workspace","longDescription":["workspace is not visible"]}`))
		WorkSpaceCmd.SetArgs([]string{"environment", "list", workspaceTestID})
		err := WorkSpaceCmd.Execute()
		utils.ResetCommandFlags(WorkSpaceCmd, t)
		utils.StopMockery(t)
		if err == nil {
			t.Fatalf("status %d: expected an error", status)
		}
		if got := meshkiterrors.GetCode(err); got != want {
			t.Errorf("status %d: code = %s, want %s (%v)", status, got, want, err)
		}
		if want == ErrWorkspaceEnvironmentCode {
			description := meshkiterrors.GetLDescription(err)
			if !strings.Contains(description, workspaceTestID) {
				t.Errorf("status %d: error does not name the workspace: %v", status, err)
			}
			if !strings.HasSuffix(description, "workspace is not visible") || strings.Contains(description, "{") {
				t.Errorf("status %d: error does not end with the server's message alone: %v", status, err)
			}
		}
	}
}
