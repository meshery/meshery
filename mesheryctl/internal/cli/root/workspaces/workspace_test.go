package workspaces

import (
	"flag"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

var update = flag.Bool("update", false, "update golden files")
var testOrgId = "2d2c0b60-076a-4f0a-8a63-de538570a553"
var validWorkspaceName = "workspace-test"
var workspaceDescription = "integration test"

func TestWorkspaces(t *testing.T) {
	utils.SetupContextEnv(t)
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currentDirectory := filepath.Dir(filename)

	// test scenarios for fetching data
	tests := []utils.MesheryListCommandTest{
		{
			Name:             "Given no argument provided trigger an error",
			Args:             []string{},
			URL:              "",
			Fixture:          "list.workspace.empty.api.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    returnInvalidArgumentProvidedError(),
		},
		{
			Name:             "Given invalid subcommand name provided trigger an error",
			Args:             []string{"invalidCommand"},
			URL:              "",
			Fixture:          "list.workspace.api.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("'%s' is an invalid subcommand. Please provide required options from [create, design, environment, list, team, view]. Use 'mesheryctl workspace --help' to display usage guide", "invalidCommand")),
		},
		{
			Name:             "Given invalid subcommand name with extra arguments trigger an invalid subcommand error",
			Args:             []string{"invalidCommand", "extra"},
			URL:              "",
			Fixture:          "list.workspace.api.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("'%s' is an invalid subcommand. Please provide required options from [create, design, environment, list, team, view]. Use 'mesheryctl workspace --help' to display usage guide", "invalidCommand")),
		},
		{
			Name:             "Given a valid subcommand with extra arguments the subcommand reports them",
			Args:             []string{"list", "extra"},
			URL:              "",
			Fixture:          "list.workspace.api.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", listUsageMsg)),
		},
		{
			Name:             "Given a valid subcommand after -- trigger an error instead of doing nothing",
			Args:             []string{"--", "list", "extra"},
			URL:              "",
			Fixture:          "list.workspace.api.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    errUnusedArguments([]string{"list", "extra"}),
		},
	}

	utils.InvokeMesheryctlTestListCommand(t, update, WorkSpaceCmd, tests, currentDirectory, "workspace")
}

// TestWorkspaceCountFlagOnlyOnList verifies that --count is only offered by
// workspace list, because counting workspaces needs an organization ID.
func TestWorkspaceCountFlagOnlyOnList(t *testing.T) {
	if WorkSpaceCmd.Flags().Lookup("count") != nil {
		t.Error("expected workspace not to offer --count")
	}
	if listWorkspaceCmd.Flags().Lookup("count") == nil {
		t.Error("expected workspace list to offer --count")
	}
}
