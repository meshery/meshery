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

const workspaceTestDesignID = "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d"

func TestWorkspaceDesign(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	listUsage := "Usage: mesheryctl workspace design list [workspaceId]\nRun 'mesheryctl workspace design list --help' to see detailed help message"
	addUsage := "Usage: mesheryctl workspace design add [workspaceId] [designId]\nRun 'mesheryctl workspace design add --help' to see detailed help message"
	pairPath := fmt.Sprintf("/api/workspaces/%s/designs/%s", workspaceTestID, workspaceTestDesignID)

	tests := []utils.MesheryCommandTest{
		{
			Name:          "no subcommand is an error",
			Args:          []string{"design"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("no subcommand specified. Usage: mesheryctl workspace design [subcommand]\nRun 'mesheryctl workspace design --help' to see detailed help message")),
		},
		{
			Name:          "list without a workspace ID",
			Args:          []string{"design", "list"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("[ workspace ID ] isn't specified\n\n%s", listUsage)),
		},
		{
			Name:          "list with an invalid workspace ID",
			Args:          []string{"design", "list", "not-a-uuid"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidUUID(fmt.Errorf("invalid workspace ID: not-a-uuid")),
		},
		{
			Name:          "list with a page size above 100",
			Args:          []string{"design", "list", workspaceTestID, "--pagesize", "101"},
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(errors.New("Invalid value for --pagesize '101'")),
		},
		{
			Name:             "add sends POST for the pair",
			Args:             []string{"design", "add", workspaceTestID, workspaceTestDesignID},
			HttpMethod:       "POST",
			HttpStatusCode:   200,
			URL:              pairPath,
			Fixture:          "workspace.design.add.response.golden",
			ExpectedResponse: "workspace.design.add.success.golden",
		},
		{
			Name:             "add failure keeps the server's message",
			Args:             []string{"design", "add", workspaceTestID, workspaceTestDesignID},
			HttpMethod:       "POST",
			HttpStatusCode:   404,
			URL:              pairPath,
			Fixture:          "workspace.design.add.error.response.golden",
			ExpectedResponse: "workspace.design.add.error.golden",
			ExpectError:      true,
			IsOutputGolden:   true,
		},
		{
			Name:          "add without a design ID",
			Args:          []string{"design", "add", workspaceTestID},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("[ design ID ] isn't specified\n\n%s", addUsage)),
		},
		{
			Name:          "add with an invalid design ID",
			Args:          []string{"design", "add", workspaceTestID, "nope"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidUUID(fmt.Errorf("invalid design ID: nope")),
		},
		{
			Name:          "add with too many arguments",
			Args:          []string{"design", "add", workspaceTestID, workspaceTestDesignID, "extra"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", addUsage)),
		},
		{
			Name:             "remove sends DELETE for the pair",
			Args:             []string{"design", "remove", workspaceTestID, workspaceTestDesignID},
			HttpMethod:       "DELETE",
			HttpStatusCode:   200,
			URL:              pairPath,
			Fixture:          "workspace.design.remove.response.golden",
			ExpectedResponse: "workspace.design.remove.success.golden",
		},
		{
			Name:             "remove failure keeps the server's message",
			Args:             []string{"design", "remove", workspaceTestID, workspaceTestDesignID},
			HttpMethod:       "DELETE",
			HttpStatusCode:   404,
			URL:              pairPath,
			Fixture:          "workspace.design.error.response.golden",
			ExpectedResponse: "workspace.design.remove.error.golden",
			ExpectError:      true,
			IsOutputGolden:   true,
		},
		{
			Name:           "a login or server failure keeps its own error",
			Args:           []string{"design", "add", workspaceTestID, workspaceTestDesignID},
			HttpMethod:     "POST",
			HttpStatusCode: 500,
			URL:            pairPath,
			Fixture:        "workspace.design.error.response.golden",
			ExpectError:    true,
			ExpectedError:  utils.ErrMesheryServerInternalError(errors.New("Unable to remove a design from workspace: design not found (meshery-server-1457)")),
		},
		{
			Name:          "an unknown subcommand is an error",
			Args:          []string{"design", "assign"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("'assign' is an invalid subcommand. Use 'mesheryctl workspace design --help' to display usage guide")),
		},
	}

	mesheryctlflags.InitValidators(WorkSpaceCmd)
	utils.InvokeMesheryctlTestCommand(t, update, WorkSpaceCmd, tests, currDir, "workspace")
}

func TestWorkspaceDesignList(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	tests := []utils.MesheryListCommandTest{
		{
			Name:             "list shows the designs of a workspace",
			Args:             []string{"design", "list", workspaceTestID},
			URL:              fmt.Sprintf("/api/workspaces/%s/designs?page=0&pagesize=10", workspaceTestID),
			Fixture:          "workspace.design.list.response.golden",
			ExpectedResponse: "workspace.design.list.success.golden",
		},
		{
			Name:             "list asks for the requested page",
			Args:             []string{"design", "list", workspaceTestID, "--page", "2", "--pagesize", "5"},
			URL:              fmt.Sprintf("/api/workspaces/%s/designs?page=1&pagesize=5", workspaceTestID),
			Fixture:          "workspace.design.list.response.golden",
			ExpectedResponse: "workspace.design.list.page2.golden",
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
func TestWorkspaceDesignListFailureKeepsItsError(t *testing.T) {
	mesheryctlflags.InitValidators(WorkSpaceCmd)
	for status, want := range map[int]string{
		404: ErrWorkspaceDesignCode,
		500: utils.ErrMesheryServerInternalErrorCode,
	} {
		testContext := utils.InitTestEnvironment(t)
		utils.TokenFlag = utils.GetToken(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/workspaces/"+workspaceTestID+"/designs?page=0&pagesize=10",
			httpmock.NewStringResponder(status, `{"error":"Unable to list the designs of workspace","longDescription":["workspace is not visible"]}`))
		WorkSpaceCmd.SetArgs([]string{"design", "list", workspaceTestID})
		err := WorkSpaceCmd.Execute()
		utils.ResetCommandFlags(WorkSpaceCmd, t)
		utils.StopMockery(t)
		if got := meshkiterrors.GetCode(err); got != want {
			t.Errorf("status %d: code = %s, want %s (%v)", status, got, want, err)
		}
		wantDescription := "Meshery Server could not list the designs of workspace " + workspaceTestID + ": Unable to list the designs of workspace: workspace is not visible"
		if status == 404 && meshkiterrors.GetLDescription(err) != wantDescription {
			t.Errorf("long description = %q, want %q", meshkiterrors.GetLDescription(err), wantDescription)
		}
	}
}
