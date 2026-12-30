package workspaces

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/gofrs/uuid"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1beta3/workspace"
)

func TestListWorkspaces(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currentDirectory := filepath.Dir(filename)

	// test scenarios for fetching data
	tests := []utils.MesheryListCommandTest{
		{
			Name:             "given no organization ID when workspace list then throw error",
			Args:             []string{"list"},
			URL:              "",
			Fixture:          "list.workspace.api.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --orgId ''")),
		},
		{
			Name:             "given organization ID when workspace list then return workspaces under that organization",
			Args:             []string{"list", "--orgId", testOrgId},
			URL:              fmt.Sprintf("/%s?orgId=%s&page=0&pagesize=10", workspacesApiPath, testOrgId),
			Fixture:          "list.workspace.api.response.golden",
			ExpectedResponse: "list.workspace.output.golden",
			ExpectError:      false,
		},
		{
			Name:             "given --search when workspace list then the search is sent trimmed",
			Args:             []string{"list", "--orgId", testOrgId, "--search", " work "},
			URL:              fmt.Sprintf("/%s?orgId=%s&page=0&pagesize=10&search=work", workspacesApiPath, testOrgId),
			Fixture:          "list.workspace.search.api.response.golden",
			ExpectedResponse: "list.workspace.search.output.golden",
			ExpectError:      false,
		},
		{
			Name:             "given a whitespace-padded organization ID when workspace list then return workspaces under that organization",
			Args:             []string{"list", "--orgId", "  " + testOrgId + "  "},
			URL:              fmt.Sprintf("/%s?orgId=%s&page=0&pagesize=10", workspacesApiPath, testOrgId),
			Fixture:          "list.workspace.api.response.golden",
			ExpectedResponse: "list.workspace.output.golden",
			ExpectError:      false,
		},
		{
			Name:             "given a whitespace-only organization ID when workspace list then throw error",
			Args:             []string{"list", "--orgId", "   "},
			URL:              "",
			Fixture:          "list.workspace.api.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --orgId ''")),
		},
		{
			Name:             "given organization ID without workspaces when workspace list then return empty result",
			Args:             []string{"list", "--orgId", testOrgId},
			URL:              fmt.Sprintf("/%s?orgId=%s&page=0&pagesize=10", workspacesApiPath, testOrgId),
			Fixture:          "list.workspace.empty.api.response.golden",
			ExpectedResponse: "list.workspace.empty.output.golden",
			ExpectError:      false,
		},
		{
			Name:             "given extra positional arguments when workspace list then throw error",
			Args:             []string{"list", "extra-arg", "--orgId", testOrgId},
			URL:              "",
			Fixture:          "list.workspace.api.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\nUsage: mesheryctl workspace list --orgId [orgId]\nRun 'mesheryctl workspace list --help' to see detailed help message")),
		},
	}

	mesheryctlflags.InitValidators(WorkSpaceCmd)
	utils.InvokeMesheryctlTestListCommand(t, update, WorkSpaceCmd, tests, currentDirectory, "organization")
}

func TestProcessDataToDisplay_NilResponse(t *testing.T) {
	rows, total := processDataToDisplay(nil)
	if len(rows) != 0 {
		t.Fatalf("expected 0 rows for nil response, got %d", len(rows))
	}
	if total != 0 {
		t.Fatalf("expected total 0 for nil response, got %d", total)
	}
}

func TestProcessDataToDisplay_NilOrganizationID(t *testing.T) {
	wsID := uuid.Must(uuid.FromString("0dd47d1a-d1c9-47dc-897c-40bf4a71d96b"))
	orgID := uuid.Must(uuid.FromString("2d2c0b60-076a-4f0a-8a63-de538570a553"))

	page := &workspace.WorkspacePage{
		TotalCount: 2,
		Workspaces: []workspace.AvailableWorkspace{
			{
				ID:             wsID,
				Name:           "workspace-without-org",
				OrganizationID: nil,
			},
			{
				ID:             wsID,
				Name:           "workspace-with-org",
				OrganizationID: &orgID,
				Description:    "has org",
			},
		},
	}

	rows, total := processDataToDisplay(page)
	if total != 2 {
		t.Fatalf("expected total 2, got %d", total)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0][2] != "N/A" {
		t.Fatalf("expected Organization ID 'N/A' for nil OrganizationID, got %q", rows[0][2])
	}
	if rows[1][2] != orgID.String() {
		t.Fatalf("expected Organization ID %q, got %q", orgID.String(), rows[1][2])
	}

	const rawJSON = `{"totalCount":1,"workspaces":[{"id":"0dd47d1a-d1c9-47dc-897c-40bf4a71d96b","name":"remote-ws"}]}`
	var decoded workspace.WorkspacePage
	if err := json.Unmarshal([]byte(rawJSON), &decoded); err != nil {
		t.Fatalf("unexpected error unmarshaling workspace page: %v", err)
	}
	decodedRows, decodedTotal := processDataToDisplay(&decoded)
	if decodedTotal != 1 || len(decodedRows) != 1 {
		t.Fatalf("expected 1 decoded row and total 1, got len=%d total=%d", len(decodedRows), decodedTotal)
	}
	if decodedRows[0][2] != "N/A" {
		t.Fatalf("expected Organization ID 'N/A' when omitted in JSON, got %q", decodedRows[0][2])
	}
}
