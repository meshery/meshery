package workspaces

import (
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"

	"strings"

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
	defer utils.ResetCommandFlags(WorkSpaceCmd, t)
	utils.SetupMeshkitLoggerTesting(t, false)

	prevToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = prevToken }()

	utils.StartMockery(t)
	defer utils.StopMockery(t)

	mesheryctlflags.InitValidators(WorkSpaceCmd)

	var capturedSearch string
	httpmock.RegisterRegexpResponder("GET", regexp.MustCompile(`/`+workspacesApiPath+`\?`), func(req *http.Request) (*http.Response, error) {
		capturedSearch = req.URL.Query().Get("search")
		return httpmock.NewStringResponse(http.StatusOK, `{"workspaces":[],"total_count":0}`), nil
	})

	WorkSpaceCmd.SetArgs([]string{"view", "  my-workspace  ", "--orgId", "da154170-4582-46d7-8c0f-ea5f1964776d"})
	defer WorkSpaceCmd.SetArgs(nil)
	err := WorkSpaceCmd.Execute()
	if err == nil {
		t.Fatal("expected not-found error for empty search results, got nil")
	}

	expectedError := "no workspace found for the given name or ID: my-workspace"
	if !strings.Contains(err.Error(), expectedError) {
		t.Fatalf("expected error containing %q, got %q", expectedError, err.Error())
	}

	if capturedSearch != "my-workspace" {
		t.Fatalf("expected trimmed search query %q, got %q", "my-workspace", capturedSearch)
	}
}

func TestViewWorkspace_UUIDShapedNameFallsBackToSearch(t *testing.T) {
	utils.SetupContextEnv(t)
	defer utils.ResetCommandFlags(WorkSpaceCmd, t)
	utils.SetupMeshkitLoggerTesting(t, false)

	prevToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = prevToken }()

	utils.StartMockery(t)
	defer utils.StopMockery(t)

	mesheryctlflags.InitValidators(WorkSpaceCmd)

	uuidName := "550e8400-e29b-41d4-a716-446655440000"
	workspaceID := "0dd47d1a-d1c9-47dc-897c-40bf4a71d96b"
	orgID := "da154170-4582-46d7-8c0f-ea5f1964776d"

	var idLookupCalled bool
	var nameSearchCalled bool
	var detailLookupCalled bool

	// 1. Initial ID lookup: the UUID-shaped name is not an actual ID.
	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`/`+regexp.QuoteMeta(uuidName)+`\?`),
		func(req *http.Request) (*http.Response, error) {
			idLookupCalled = true
			return httpmock.NewStringResponse(http.StatusNotFound, `workspace not found`), nil
		},
	)

	// 2. Name search: return the workspace whose name matches the input.
	searchResponse := `{
		"workspaces": [{
			"id": "` + workspaceID + `",
			"name": "` + uuidName + `",
			"organizationId": "` + orgID + `",
			"description": "test workspace",
			"createdAt": "2024-05-01T14:24:26.84361Z",
			"updatedAt": "2024-05-01T14:24:26.84362Z",
			"deletedAt": {
				"Time": "0001-01-01T00:00:00Z",
				"Valid": false
			}
		}],
		"totalCount": 1
	}`

	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`\?`),
		func(req *http.Request) (*http.Response, error) {
			nameSearchCalled = true

			if got := req.URL.Query().Get("search"); got != uuidName {
				t.Errorf("expected search query %q, got %q", uuidName, got)
			}

			return httpmock.NewStringResponse(http.StatusOK, searchResponse), nil
		},
	)

	// 3. Fetch the selected workspace using its actual ID.
	detailResponse := `{
		"id": "` + workspaceID + `",
		"name": "` + uuidName + `",
		"organizationId": "` + orgID + `",
		"description": "test workspace",
		"createdAt": "2024-05-01T14:24:26.84361Z",
		"updatedAt": "2024-05-01T14:24:26.84362Z",
		"deletedAt": {
			"Time": "0001-01-01T00:00:00Z",
			"Valid": false
		}
	}`

	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`/`+regexp.QuoteMeta(workspaceID)+`\?`),
		func(req *http.Request) (*http.Response, error) {
			detailLookupCalled = true
			return httpmock.NewStringResponse(http.StatusOK, detailResponse), nil
		},
	)

	WorkSpaceCmd.SetArgs([]string{"view", uuidName, "--orgId", orgID})
	defer WorkSpaceCmd.SetArgs(nil)

	err := WorkSpaceCmd.Execute()

	if err != nil {
		t.Fatalf("expected UUID-shaped workspace name to be resolved, got error: %v", err)
	}

	if !idLookupCalled {
		t.Fatal("expected initial ID lookup")
	}

	if !nameSearchCalled {
		t.Fatal("expected name search after ID lookup returned 404")
	}

	if !detailLookupCalled {
		t.Fatal("expected workspace details to be fetched using the actual workspace ID")
	}
}

func TestViewWorkspace_UUIDLookupNonNotFoundErrorDoesNotSearch(t *testing.T) {
	utils.SetupContextEnv(t)
	defer utils.ResetCommandFlags(WorkSpaceCmd, t)
	utils.SetupMeshkitLoggerTesting(t, false)

	prevToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = prevToken }()

	utils.StartMockery(t)
	defer utils.StopMockery(t)

	mesheryctlflags.InitValidators(WorkSpaceCmd)

	uuidName := "550e8400-e29b-41d4-a716-446655440000"
	orgID := "da154170-4582-46d7-8c0f-ea5f1964776d"

	var idLookupCalled bool
	var nameSearchCalled bool

	// 1. Initial ID lookup returns 500 Internal Server Error.
	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`/`+regexp.QuoteMeta(uuidName)+`\?`),
		func(req *http.Request) (*http.Response, error) {
			idLookupCalled = true
			return httpmock.NewStringResponse(http.StatusInternalServerError, `internal server error`), nil
		},
	)

	// 2. Register name search and track whether it gets called.
	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`\?`),
		func(req *http.Request) (*http.Response, error) {
			nameSearchCalled = true
			return httpmock.NewStringResponse(http.StatusOK, `{"workspaces":[],"total_count":0}`), nil
		},
	)

	WorkSpaceCmd.SetArgs([]string{"view", uuidName, "--orgId", orgID})
	defer WorkSpaceCmd.SetArgs(nil)

	err := WorkSpaceCmd.Execute()

	// 3. A non-404 API error must be returned.
	if err == nil {
		t.Fatal("expected an error for a failed workspace ID lookup, got nil")
	}

	if !idLookupCalled {
		t.Fatal("expected initial ID lookup")
	}

	// 4. The command must not fall back to name search.
	if nameSearchCalled {
		t.Fatal("expected name search not to be called after a non-404 ID lookup error")
	}
}

func TestViewWorkspace_UUIDShapedNameRejectsPartialMatch(t *testing.T) {
	utils.SetupContextEnv(t)
	defer utils.ResetCommandFlags(WorkSpaceCmd, t)
	utils.SetupMeshkitLoggerTesting(t, false)

	prevToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = prevToken }()

	utils.StartMockery(t)
	defer utils.StopMockery(t)

	mesheryctlflags.InitValidators(WorkSpaceCmd)

	uuidName := "550e8400-e29b-41d4-a716-446655440000"
	workspaceID := "0dd47d1a-d1c9-47dc-897c-40bf4a71d96b"
	orgID := "da154170-4582-46d7-8c0f-ea5f1964776d"

	partialWorkspaceName := "prefix-" + uuidName + "-suffix"

	var detailLookupCalled bool

	// 1. Initial ID lookup returns 404.
	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`/`+regexp.QuoteMeta(uuidName)+`\?`),
		func(req *http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(http.StatusNotFound, `workspace not found`), nil
		},
	)

	// 2. Name search returns a workspace whose name only contains the UUID.
	searchResponse := `{
        "workspaces": [{
            "id": "` + workspaceID + `",
            "name": "` + partialWorkspaceName + `",
            "organizationId": "` + orgID + `",
            "description": "test workspace",
            "createdAt": "2024-05-01T14:24:26.84361Z",
            "updatedAt": "2024-05-01T14:24:26.84362Z",
            "deletedAt": {
                "Time": "0001-01-01T00:00:00Z",
                "Valid": false
            }
        }],
        "totalCount": 1
    }`

	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`\?`),
		func(req *http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(http.StatusOK, searchResponse), nil
		},
	)

	// 3. Register the detail lookup so we can verify it is never called.
	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`/`+regexp.QuoteMeta(workspaceID)+`\?`),
		func(req *http.Request) (*http.Response, error) {
			detailLookupCalled = true
			return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
		},
	)

	WorkSpaceCmd.SetArgs([]string{"view", uuidName, "--orgId", orgID})
	defer WorkSpaceCmd.SetArgs(nil)

	err := WorkSpaceCmd.Execute()

	if err != nil {
		t.Fatalf("expected partial match to be rejected without an error, got: %v", err)
	}

	if detailLookupCalled {
		t.Fatal("expected partial name match to be rejected before fetching workspace details")
	}
}
