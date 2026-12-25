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
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

const (
	connectionTestEnvID  = "d56fb25b-f92c-4cd6-821b-2cfd6bb87259"
	connectionTestConnID = "8f1c2b3a-4d5e-4f60-8a7b-9c0d1e2f3a4b"
)

func TestEnvironmentConnection(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	listUsage := "Usage: mesheryctl environment connection list [environmentId]\nRun 'mesheryctl environment connection list --help' to see detailed help message"
	addUsage := "Usage: mesheryctl environment connection add [environmentId] [connectionId]\nRun 'mesheryctl environment connection add --help' to see detailed help message"
	removeUsage := "Usage: mesheryctl environment connection remove [environmentId] [connectionId]\nRun 'mesheryctl environment connection remove --help' to see detailed help message"
	pairPath := fmt.Sprintf("/api/environments/%s/connections/%s", connectionTestEnvID, connectionTestConnID)

	listPath := fmt.Sprintf("/api/environments/%s/connections?page=0&pagesize=10", connectionTestEnvID)

	tests := []utils.MesheryCommandTest{
		{
			Name:          "list without an environment ID",
			Args:          []string{"connection", "list"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("[ environment ID ] isn't specified\n\n%s", listUsage)),
		},
		{
			Name:          "list with an invalid environment ID",
			Args:          []string{"connection", "list", "not-a-uuid"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidUUID(fmt.Errorf("invalid environment ID: not-a-uuid")),
		},
		{
			Name:          "list with a page below 1",
			Args:          []string{"connection", "list", connectionTestEnvID, "--page", "0"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("--page and --pagesize must be at least 1\n\n%s", listUsage)),
		},
		{
			Name:           "list returns an internal server error unchanged",
			Args:           []string{"connection", "list", connectionTestEnvID},
			HttpMethod:     "GET",
			HttpStatusCode: 500,
			URL:            listPath,
			Fixture:        "connection.error.response.golden",
			ExpectError:    true,
			ExpectedError:  utils.ErrMesheryServerInternalError(errors.New("connection not found")),
		},
		{
			Name:           "list reports a refused request",
			Args:           []string{"connection", "list", connectionTestEnvID},
			HttpMethod:     "GET",
			HttpStatusCode: 400,
			URL:            listPath,
			Fixture:        "connection.error.response.golden",
			ExpectError:    true,
			ExpectedError:  errEnvironmentConnection("list the connections of", connectionTestEnvID, "", utils.ErrFailReqStatus(400, "connection not found")),
		},
		{
			Name:           "list reports an unknown environment",
			Args:           []string{"connection", "list", connectionTestEnvID},
			HttpMethod:     "GET",
			HttpStatusCode: 404,
			URL:            listPath,
			Fixture:        "connection.error.response.golden",
			ExpectError:    true,
			ExpectedError:  errEnvironmentConnection("list the connections of", connectionTestEnvID, "", utils.ErrNotFound(errors.New("connection not found"))),
		},
		{
			Name:             "add sends POST for the pair",
			Args:             []string{"connection", "add", connectionTestEnvID, connectionTestConnID},
			HttpMethod:       "POST",
			HttpStatusCode:   200,
			URL:              pairPath,
			Fixture:          "connection.add.environment.response.golden",
			ExpectedResponse: "connection.add.environment.success.golden",
		},
		{
			Name:          "add without a connection ID",
			Args:          []string{"connection", "add", connectionTestEnvID},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("[ connection ID ] isn't specified\n\n%s", addUsage)),
		},
		{
			Name:          "add with an invalid connection ID",
			Args:          []string{"connection", "add", connectionTestEnvID, "nope"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidUUID(fmt.Errorf("invalid connection ID: nope")),
		},
		{
			Name:          "add with too many arguments",
			Args:          []string{"connection", "add", connectionTestEnvID, connectionTestConnID, "extra"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", addUsage)),
		},
		{
			Name:             "remove sends DELETE for the pair",
			Args:             []string{"connection", "remove", connectionTestEnvID, connectionTestConnID},
			HttpMethod:       "DELETE",
			HttpStatusCode:   200,
			URL:              pairPath,
			Fixture:          "connection.remove.environment.response.golden",
			ExpectedResponse: "connection.remove.environment.success.golden",
		},
		{
			Name:             "remove failure keeps the server's message",
			Args:             []string{"connection", "remove", connectionTestEnvID, connectionTestConnID},
			HttpMethod:       "DELETE",
			HttpStatusCode:   404,
			URL:              pairPath,
			Fixture:          "connection.error.response.golden",
			ExpectedResponse: "connection.remove.environment.error.golden",
			ExpectError:      true,
			IsOutputGolden:   true,
		},
		{
			Name:           "a login or server failure keeps its own error",
			Args:           []string{"connection", "add", connectionTestEnvID, connectionTestConnID},
			HttpMethod:     "POST",
			HttpStatusCode: 500,
			URL:            pairPath,
			Fixture:        "connection.error.response.golden",
			ExpectError:    true,
			ExpectedError:  utils.ErrMesheryServerInternalError(errors.New("connection not found")),
		},
		{
			Name:          "remove without IDs",
			Args:          []string{"connection", "remove"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("[ environment ID ] isn't specified\n\n%s", removeUsage)),
		},
		{
			Name:          "remove with an invalid environment ID",
			Args:          []string{"connection", "remove", "nope", connectionTestConnID},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidUUID(fmt.Errorf("invalid environment ID: nope")),
		},
		{
			Name:          "an unknown subcommand is an error",
			Args:          []string{"connection", "assign"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("'assign' is an invalid subcommand. Use 'mesheryctl environment connection --help' to display usage guide")),
		},
	}

	utils.InvokeMesheryctlTestCommand(t, update, EnvironmentCmd, tests, currDir, "environments")
}

func TestEnvironmentConnectionList(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	tests := []utils.MesheryListCommandTest{
		{
			Name:             "list shows the connections of an environment",
			Args:             []string{"connection", "list", connectionTestEnvID},
			URL:              fmt.Sprintf("/api/environments/%s/connections?page=0&pagesize=10", connectionTestEnvID),
			Fixture:          "connection.list.environment.response.golden",
			ExpectedResponse: "connection.list.environment.success.golden",
		},
		{
			Name:             "list asks for the requested page",
			Args:             []string{"connection", "list", connectionTestEnvID, "--page", "2", "--pagesize", "5"},
			URL:              fmt.Sprintf("/api/environments/%s/connections?page=1&pagesize=5", connectionTestEnvID),
			Fixture:          "connection.list.environment.response.golden",
			ExpectedResponse: "connection.list.environment.page2.golden",
		},
	}

	utils.InvokeMesheryctlTestListCommand(t, update, EnvironmentCmd, tests, currDir, "environments")
}

func TestErrEnvironmentConnectionNamesBothIDs(t *testing.T) {
	err := errEnvironmentConnection("assign connection to", connectionTestEnvID, connectionTestConnID, errors.New("boom"))
	want := "Meshery Server could not assign connection to environment " + connectionTestEnvID + " (connection " + connectionTestConnID + "): boom"
	if got := meshkiterrors.GetLDescription(err); got != want {
		t.Errorf("long description = %q, want %q", got, want)
	}
	if got := meshkiterrors.GetCode(err); got != ErrEnvironmentConnectionCode {
		t.Errorf("code = %q, want %q", got, ErrEnvironmentConnectionCode)
	}
}
