package workspaces

import (
	"bytes"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func expectedViewFlagError(outputFormat string, orgID string) error {
	fv := mesheryctlflags.GetFlagValidator()
	return fv.Validate(&workspaceViewFlags{OutputFormat: outputFormat, OrgID: orgID})
}

func TestViewWorkspace(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	mesheryctlflags.InitValidators(WorkSpaceCmd)

	testWorkspaceID := "0dd47d1a-d1c9-47dc-897c-40bf4a71d96b"
	testOrgId := "da154170-4582-46d7-8c0f-ea5f1964776d"

	tests := []utils.MesheryCommandTest{
		{
			Name:             "given no arguments when running workspace view then return error",
			Args:             []string{"view"},
			HttpMethod:       "GET",
			HttpStatusCode:   200,
			URL:              fmt.Sprintf("/%s", workspacesApiPath),
			Fixture:          "view.workspace.api.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("please provide exactly one workspace name or ID\n\nUsage: mesheryctl workspace view [workspace-name|workspace-id]\nRun 'mesheryctl workspace view --help' to see detailed help message")),
		},
		{
			Name:             "given too many arguments when running workspace view then return error",
			Args:             []string{"view", testWorkspaceID, "extra-arg"},
			HttpMethod:       "GET",
			HttpStatusCode:   200,
			URL:              fmt.Sprintf("/%s", workspacesApiPath),
			Fixture:          "view.workspace.api.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("please provide exactly one workspace name or ID\n\nUsage: mesheryctl workspace view [workspace-name|workspace-id]\nRun 'mesheryctl workspace view --help' to see detailed help message")),
		},
		{
			Name:             "given empty argument when running workspace view then return error",
			Args:             []string{"view", ""},
			HttpMethod:       "GET",
			HttpStatusCode:   200,
			URL:              fmt.Sprintf("/%s", workspacesApiPath),
			Fixture:          "view.workspace.api.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("please provide exactly one workspace name or ID\n\nUsage: mesheryctl workspace view [workspace-name|workspace-id]\nRun 'mesheryctl workspace view --help' to see detailed help message")),
		},
		{
			Name:             "given whitespace-only argument when running workspace view then return error",
			Args:             []string{"view", "   "},
			HttpMethod:       "GET",
			HttpStatusCode:   200,
			URL:              fmt.Sprintf("/%s", workspacesApiPath),
			Fixture:          "view.workspace.api.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("please provide exactly one workspace name or ID\n\nUsage: mesheryctl workspace view [workspace-name|workspace-id]\nRun 'mesheryctl workspace view --help' to see detailed help message")),
		},
		{
			Name:             "given valid workspace ID with surrounding whitespace when running workspace view then display workspace details",
			Args:             []string{"view", "  " + testWorkspaceID + "  ", "--orgId", testOrgId},
			HttpMethod:       "GET",
			HttpStatusCode:   200,
			URL:              fmt.Sprintf("/%s/%s?orgId=%s", workspacesApiPath, testWorkspaceID, testOrgId),
			Fixture:          "view.workspace.api.response.golden",
			ExpectedResponse: "view.workspace.output.golden",
			ExpectError:      false,
		},
		{
			Name:             "given valid workspace ID when running workspace view then display workspace details",
			Args:             []string{"view", testWorkspaceID, "--orgId", testOrgId},
			HttpMethod:       "GET",
			HttpStatusCode:   200,
			URL:              fmt.Sprintf("/%s/%s?orgId=%s", workspacesApiPath, testWorkspaceID, testOrgId),
			Fixture:          "view.workspace.api.response.golden",
			ExpectedResponse: "view.workspace.output.golden",
			ExpectError:      false,
		},
		{
			Name:             "given workspace name without orgId when running workspace view then return error",
			Args:             []string{"view", "my-workspace"},
			HttpMethod:       "GET",
			HttpStatusCode:   200,
			URL:              fmt.Sprintf("/%s", workspacesApiPath),
			Fixture:          "view.workspace.api.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    expectedViewFlagError("yaml", ""),
		},
		{
			Name:             "given invalid output format flag when running workspace view then return error",
			Args:             []string{"view", testWorkspaceID, "--output-format", "invalid", "--orgId", testOrgId},
			HttpMethod:       "GET",
			HttpStatusCode:   200,
			URL:              fmt.Sprintf("/%s/%s?orgId=%s", workspacesApiPath, testWorkspaceID, testOrgId),
			Fixture:          "view.workspace.api.response.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    expectedViewFlagError("invalid", testOrgId),
		},
		{
			Name:             "given whitespace-only orgId when running workspace view then report orgId as missing",
			Args:             []string{"view", testWorkspaceID, "--orgId", "   "},
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    expectedViewFlagError("yaml", ""),
		},
		{
			Name:             "given orgId with surrounding whitespace when running workspace view then display workspace details",
			Args:             []string{"view", testWorkspaceID, "--orgId", "  " + testOrgId + "  "},
			HttpMethod:       "GET",
			HttpStatusCode:   200,
			URL:              fmt.Sprintf("/%s/%s?orgId=%s", workspacesApiPath, testWorkspaceID, testOrgId),
			Fixture:          "view.workspace.api.response.golden",
			ExpectedResponse: "view.workspace.output.golden",
			ExpectError:      false,
		},
	}

	utils.InvokeMesheryctlTestCommand(t, update, WorkSpaceCmd, tests, currDir, "workspace")
}

func TestFormatWorkspaceLabel_Empty(t *testing.T) {
	labels := formatWorkspaceLabel(nil)
	if len(labels) != 0 {
		t.Fatalf("expected 0 labels for nil slice, got %d", len(labels))
	}
}

func TestViewWorkspace_TrimsNameSearchQuery(t *testing.T) {
	utils.SetupContextEnv(t)
	utils.StartMockery(t)
	defer utils.StopMockery(t)

	mesheryctlflags.InitValidators(WorkSpaceCmd)

	var capturedSearch []string
	httpmock.RegisterRegexpResponder("GET", regexp.MustCompile(`/`+workspacesApiPath+`\?`), func(req *http.Request) (*http.Response, error) {
		capturedSearch = req.URL.Query()["search"]
		return httpmock.NewStringResponse(http.StatusOK, `{"workspaces":[],"total_count":0}`), nil
	})

	WorkSpaceCmd.SetArgs([]string{"view", "  my-workspace  ", "--orgId", "da154170-4582-46d7-8c0f-ea5f1964776d"})
	defer WorkSpaceCmd.SetArgs(nil)
	if err := WorkSpaceCmd.Execute(); err == nil {
		t.Fatal("expected not-found error for empty search results, got nil")
	}
	if len(capturedSearch) != 1 || capturedSearch[0] != "my-workspace" {
		t.Fatalf("expected trimmed search query %q, got %q", "my-workspace", capturedSearch)
	}
}

func TestViewWorkspaceMissingDetails(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	previousToken := utils.TokenFlag
	t.Cleanup(func() { utils.TokenFlag = previousToken })
	utils.TokenFlag = utils.GetToken(t)
	const id = "0dd47d1a-d1c9-47dc-897c-40bf4a71d96b"
	const org = "da154170-4582-46d7-8c0f-ea5f1964776d"
	for _, lookup := range []string{id, "example"} {
		for _, body := range []string{"null", "{}"} {
			t.Run(lookup+"/"+body, func(t *testing.T) {
				utils.SetupContextEnv(t)
				utils.StartMockery(t)
				defer utils.StopMockery(t)
				mesheryctlflags.InitValidators(WorkSpaceCmd)
				defer utils.ResetCommandFlags(WorkSpaceCmd, t)

				httpmock.RegisterRegexpResponder("GET", regexp.MustCompile("/"+workspacesApiPath+"[?]"),
					httpmock.NewStringResponder(http.StatusOK, `{"totalCount":1,"workspaces":[{"id":"`+id+`","name":"example"}]}`))
				httpmock.RegisterRegexpResponder("GET", regexp.MustCompile("/"+workspacesApiPath+"/"+id+"[?]"),
					httpmock.NewStringResponder(http.StatusOK, body))

				var out bytes.Buffer
				WorkSpaceCmd.SetOut(&out)
				defer WorkSpaceCmd.SetOut(nil)
				WorkSpaceCmd.SetArgs([]string{"view", lookup, "--orgId", org, "-o", "json"})
				defer WorkSpaceCmd.SetArgs(nil)
				if err := WorkSpaceCmd.Execute(); err != nil {
					t.Fatal(err)
				}
				if want := "No workspace(s) found for the given name or ID: " + lookup + "\n"; out.String() != want {
					t.Fatalf("got %q, want %q", out.String(), want)
				}
			})
		}
	}
}
