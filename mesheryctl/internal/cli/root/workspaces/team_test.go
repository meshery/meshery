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
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

const workspaceTestTeamID = "c3d4e5f6-a7b8-4c9d-8e0f-1a2b3c4d5e6f"

func TestWorkspaceTeam(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	listUsage := "Usage: mesheryctl workspace team list [workspaceId]\nRun 'mesheryctl workspace team list --help' to see detailed help message"
	addUsage := "Usage: mesheryctl workspace team add [workspaceId] [teamId]\nRun 'mesheryctl workspace team add --help' to see detailed help message"
	pairPath := fmt.Sprintf("/api/workspaces/%s/teams/%s", workspaceTestID, workspaceTestTeamID)

	tests := []utils.MesheryCommandTest{
		{
			Name:          "no subcommand is an error",
			Args:          []string{"team"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("no subcommand specified. Usage: mesheryctl workspace team [subcommand]\nRun 'mesheryctl workspace team --help' to see detailed help message")),
		},
		{
			Name:          "list without a workspace ID",
			Args:          []string{"team", "list"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("[ workspace ID ] isn't specified\n\n%s", listUsage)),
		},
		{
			Name:          "list with an invalid workspace ID",
			Args:          []string{"team", "list", "not-a-uuid"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidUUID(fmt.Errorf("invalid workspace ID: not-a-uuid")),
		},
		{
			Name:          "list with a page size above 100",
			Args:          []string{"team", "list", workspaceTestID, "--pagesize", "101"},
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(errors.New("Invalid value for --pagesize '101'")),
		},
		{
			Name:             "add sends POST for the pair",
			Args:             []string{"team", "add", workspaceTestID, workspaceTestTeamID},
			HttpMethod:       "POST",
			HttpStatusCode:   200,
			URL:              pairPath,
			Fixture:          "workspace.team.add.response.golden",
			ExpectedResponse: "workspace.team.add.success.golden",
		},
		{
			Name:             "add failure keeps the server's message",
			Args:             []string{"team", "add", workspaceTestID, workspaceTestTeamID},
			HttpMethod:       "POST",
			HttpStatusCode:   404,
			URL:              pairPath,
			Fixture:          "workspace.team.add.error.response.golden",
			ExpectedResponse: "workspace.team.add.error.golden",
			ExpectError:      true,
			IsOutputGolden:   true,
		},
		{
			Name:          "add without a team ID",
			Args:          []string{"team", "add", workspaceTestID},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("[ team ID ] isn't specified\n\n%s", addUsage)),
		},
		{
			Name:          "add with an invalid team ID",
			Args:          []string{"team", "add", workspaceTestID, "nope"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidUUID(fmt.Errorf("invalid team ID: nope")),
		},
		{
			Name:          "add with too many arguments",
			Args:          []string{"team", "add", workspaceTestID, workspaceTestTeamID, "extra"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", addUsage)),
		},
		{
			Name:             "remove sends DELETE for the pair",
			Args:             []string{"team", "remove", workspaceTestID, workspaceTestTeamID},
			HttpMethod:       "DELETE",
			HttpStatusCode:   200,
			URL:              pairPath,
			Fixture:          "workspace.team.remove.response.golden",
			ExpectedResponse: "workspace.team.remove.success.golden",
		},
		{
			Name:             "remove failure keeps the server's message",
			Args:             []string{"team", "remove", workspaceTestID, workspaceTestTeamID},
			HttpMethod:       "DELETE",
			HttpStatusCode:   404,
			URL:              pairPath,
			Fixture:          "workspace.team.error.response.golden",
			ExpectedResponse: "workspace.team.remove.error.golden",
			ExpectError:      true,
			IsOutputGolden:   true,
		},
		{
			Name:           "a login or server failure keeps its own error",
			Args:           []string{"team", "add", workspaceTestID, workspaceTestTeamID},
			HttpMethod:     "POST",
			HttpStatusCode: 500,
			URL:            pairPath,
			Fixture:        "workspace.team.error.response.golden",
			ExpectError:    true,
			ExpectedError:  utils.ErrMesheryServerInternalError(errors.New("Unable to remove a team from workspace: team not found (meshery-server-1457)")),
		},
		{
			Name:          "an unknown subcommand is an error",
			Args:          []string{"team", "assign"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("'assign' is an invalid subcommand. Use 'mesheryctl workspace team --help' to display usage guide")),
		},
	}

	mesheryctlflags.InitValidators(WorkSpaceCmd)
	utils.InvokeMesheryctlTestCommand(t, update, WorkSpaceCmd, tests, currDir, "workspace")
}

func TestWorkspaceTeamList(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	tests := []utils.MesheryListCommandTest{
		{
			Name:             "list shows the teams of a workspace",
			Args:             []string{"team", "list", workspaceTestID},
			URL:              fmt.Sprintf("/api/workspaces/%s/teams?page=0&pagesize=10", workspaceTestID),
			Fixture:          "workspace.team.list.response.golden",
			ExpectedResponse: "workspace.team.list.success.golden",
		},
		{
			Name:             "list asks for the requested page",
			Args:             []string{"team", "list", workspaceTestID, "--page", "2", "--pagesize", "5"},
			URL:              fmt.Sprintf("/api/workspaces/%s/teams?page=1&pagesize=5", workspaceTestID),
			Fixture:          "workspace.team.list.response.golden",
			ExpectedResponse: "workspace.team.list.page2.golden",
		},
	}

	mesheryctlflags.InitValidators(WorkSpaceCmd)
	// Each call starts with no responders, so a case fails when it requests
	// the previous case's page.
	for _, tt := range tests {
		utils.InvokeMesheryctlTestListCommand(t, update, WorkSpaceCmd, []utils.MesheryListCommandTest{tt}, currDir, "workspace")
	}
}

// A 404 on a list page is a refusal and names the workspace; a 500 keeps the
// internal server error code.
func TestWorkspaceTeamListFailureKeepsItsError(t *testing.T) {
	mesheryctlflags.InitValidators(WorkSpaceCmd)
	for status, want := range map[int]string{
		404: ErrWorkspaceTeamCode,
		500: utils.ErrMesheryServerInternalErrorCode,
	} {
		testContext := utils.InitTestEnvironment(t)
		utils.TokenFlag = utils.GetToken(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/workspaces/"+workspaceTestID+"/teams?page=0&pagesize=10",
			httpmock.NewStringResponder(status, `{"error":"Unable to list the teams of workspace","longDescription":["workspace is not visible"]}`))
		WorkSpaceCmd.SetArgs([]string{"team", "list", workspaceTestID})
		err := WorkSpaceCmd.Execute()
		utils.ResetCommandFlags(WorkSpaceCmd, t)
		utils.StopMockery(t)
		if got := meshkiterrors.GetCode(err); got != want {
			t.Errorf("status %d: code = %s, want %s (%v)", status, got, want, err)
		}
		wantDescription := "Meshery Server could not list the teams of workspace " + workspaceTestID + ": Unable to list the teams of workspace: workspace is not visible"
		if status == 404 && meshkiterrors.GetLDescription(err) != wantDescription {
			t.Errorf("long description = %q, want %q", meshkiterrors.GetLDescription(err), wantDescription)
		}
	}
}
