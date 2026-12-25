package workspaces

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

type workspaceSearchPageRow struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	OrganizationID string `json:"organizationId"`
}

func workspaceSearchPageJSON(t *testing.T, rows []workspaceSearchPageRow, totalCount int64) string {
	t.Helper()

	response := struct {
		Workspaces []workspaceSearchPageRow `json:"workspaces"`
		TotalCount int64                    `json:"total_count"`
	}{
		Workspaces: rows,
		TotalCount: totalCount,
	}
	data, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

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
		}, {
			"id": "960e8400-e29b-41d4-a716-446655440000",
			"name": "prefix-` + uuidName + `-suffix",
			"organizationId": "` + orgID + `",
			"description": "partial workspace",
			"createdAt": "2024-05-01T14:24:26.84361Z",
			"updatedAt": "2024-05-01T14:24:26.84362Z",
			"deletedAt": {
				"Time": "0001-01-01T00:00:00Z",
				"Valid": false
			}
		}],
		"total_count": 2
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
        "total_count": 1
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

	if err == nil {
		t.Fatal("expected a not-found error for a partial workspace name match")
	}

	if !strings.Contains(err.Error(), uuidName) {
		t.Fatalf("expected error to contain %q, got %q", uuidName, err.Error())
	}

	if detailLookupCalled {
		t.Fatal("expected partial name match to be rejected before fetching workspace details")
	}
}

func TestViewWorkspace_UUIDShapedNameFindsExactMatchOnLaterPage(t *testing.T) {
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
	var firstPageRequested, secondPageRequested, detailLookupCalled bool

	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`/`+regexp.QuoteMeta(uuidName)+`\?`),
		func(req *http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(http.StatusNotFound, `workspace not found`), nil
		},
	)
	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`\?`),
		func(req *http.Request) (*http.Response, error) {
			if got := req.URL.Query().Get("search"); got != uuidName {
				t.Errorf("search = %q, want %q", got, uuidName)
			}
			if got := req.URL.Query().Get("pagesize"); got != "10" {
				t.Errorf("pagesize = %q, want 10", got)
			}

			switch req.URL.Query().Get("page") {
			case "0":
				firstPageRequested = true
				rows := make([]workspaceSearchPageRow, 5)
				for i := range rows {
					rows[i] = workspaceSearchPageRow{
						ID:             fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1),
						Name:           "prefix-" + uuidName + "-suffix",
						OrganizationID: orgID,
					}
				}
				return httpmock.NewStringResponse(http.StatusOK, workspaceSearchPageJSON(t, rows, 11)), nil
			case "1":
				secondPageRequested = true
				rows := make([]workspaceSearchPageRow, 6)
				for i := range rows {
					rows[i] = workspaceSearchPageRow{
						ID:             fmt.Sprintf("00000000-0000-4000-8001-%012d", i+1),
						Name:           "prefix-" + uuidName + "-suffix",
						OrganizationID: orgID,
					}
				}
				rows[0] = workspaceSearchPageRow{ID: workspaceID, Name: uuidName, OrganizationID: orgID}
				return httpmock.NewStringResponse(http.StatusOK, workspaceSearchPageJSON(t, rows, 11)), nil
			default:
				t.Errorf("unexpected page %q", req.URL.Query().Get("page"))
				return httpmock.NewStringResponse(http.StatusBadRequest, "unexpected page"), nil
			}
		},
	)
	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`/`+regexp.QuoteMeta(workspaceID)+`\?`),
		func(req *http.Request) (*http.Response, error) {
			detailLookupCalled = true
			row := workspaceSearchPageRow{ID: workspaceID, Name: uuidName, OrganizationID: orgID}
			data, _ := json.Marshal(row)
			return httpmock.NewStringResponse(http.StatusOK, string(data)), nil
		},
	)

	WorkSpaceCmd.SetArgs([]string{"view", uuidName, "--orgId", orgID})
	defer WorkSpaceCmd.SetArgs(nil)

	if err := WorkSpaceCmd.Execute(); err != nil {
		t.Fatalf("expected exact match on a later page to resolve, got: %v", err)
	}
	if !firstPageRequested || !secondPageRequested {
		t.Fatalf("expected both search pages to be checked, got page 0=%t page 1=%t", firstPageRequested, secondPageRequested)
	}
	if !detailLookupCalled {
		t.Fatal("expected details to be fetched for the exact workspace")
	}
}

func TestFindExactWorkspaceNameMatchesRejectsEmptyPageBeforeReportedTotal(t *testing.T) {
	utils.SetupContextEnv(t)
	utils.SetupMeshkitLoggerTesting(t, false)

	prevToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = prevToken }()

	utils.StartMockery(t)
	defer utils.StopMockery(t)

	uuidName := "550e8400-e29b-41d4-a716-446655440000"
	orgID := "da154170-4582-46d7-8c0f-ea5f1964776d"
	firstPageRequested := false
	requestCount := 0

	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`\?`),
		func(req *http.Request) (*http.Response, error) {
			requestCount++
			switch req.URL.Query().Get("page") {
			case "0":
				firstPageRequested = true
				return httpmock.NewStringResponse(http.StatusOK, workspaceSearchPageJSON(t, nil, 11)), nil
			default:
				t.Errorf("unexpected page %q", req.URL.Query().Get("page"))
				return httpmock.NewStringResponse(http.StatusBadRequest, "unexpected page"), nil
			}
		},
	)

	matches, err := findExactWorkspaceNameMatches(uuidName, orgID)
	if err == nil {
		t.Fatalf("expected incomplete workspace search to fail, got matches: %#v", matches)
	}
	if !firstPageRequested {
		t.Fatal("expected page 0 to be requested")
	}
	if requestCount != 1 {
		t.Fatalf("expected the incomplete page to stop pagination after one request, got %d", requestCount)
	}
}

func TestFindExactWorkspaceNameMatchesStopsAtPageLimit(t *testing.T) {
	utils.SetupContextEnv(t)
	utils.SetupMeshkitLoggerTesting(t, false)

	prevToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = prevToken }()

	utils.StartMockery(t)
	defer utils.StopMockery(t)

	uuidName := "550e8400-e29b-41d4-a716-446655440000"
	orgID := "da154170-4582-46d7-8c0f-ea5f1964776d"
	row := workspaceSearchPageRow{
		ID:             "0dd47d1a-d1c9-47dc-897c-40bf4a71d96b",
		Name:           "another-workspace",
		OrganizationID: orgID,
	}
	requestCount := 0
	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`\?`),
		func(req *http.Request) (*http.Response, error) {
			requestCount++
			return httpmock.NewStringResponse(http.StatusOK, workspaceSearchPageJSON(t, []workspaceSearchPageRow{row}, int64(4.6e18))), nil
		},
	)

	matches, err := findExactWorkspaceNameMatches(uuidName, orgID)
	if err == nil {
		t.Fatalf("expected page limit error, got matches: %#v", matches)
	}
	if requestCount != 1000 {
		t.Fatalf("expected 1000 bounded page requests, got %d", requestCount)
	}
}

func TestFindExactWorkspaceNameMatchesContinuesUntilReportedRowsAreRead(t *testing.T) {
	utils.SetupContextEnv(t)
	utils.SetupMeshkitLoggerTesting(t, false)

	prevToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = prevToken }()

	utils.StartMockery(t)
	defer utils.StopMockery(t)

	const (
		uuidName = "550e8400-e29b-41d4-a716-446655440000"
		orgID    = "da154170-4582-46d7-8c0f-ea5f1964776d"
	)
	pageRows := map[string][]workspaceSearchPageRow{
		"0": {},
		"1": {},
		"2": {{
			ID:             "0dd47d1a-d1c9-47dc-897c-40bf4a71d96b",
			Name:           uuidName,
			OrganizationID: orgID,
		}},
	}
	for i := 0; i < 10; i++ {
		page := "0"
		if i >= 6 {
			page = "1"
		}
		pageRows[page] = append(pageRows[page], workspaceSearchPageRow{
			ID:             fmt.Sprintf("0dd47d1a-d1c9-47dc-897c-%012d", i+1),
			Name:           "another-workspace",
			OrganizationID: orgID,
		})
	}
	var requestedPages []string
	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`\?`),
		func(req *http.Request) (*http.Response, error) {
			page := req.URL.Query().Get("page")
			requestedPages = append(requestedPages, page)
			rows, ok := pageRows[page]
			if !ok {
				t.Errorf("unexpected page request: %s", page)
				return httpmock.NewStringResponse(http.StatusBadRequest, "unexpected page"), nil
			}
			return httpmock.NewStringResponse(http.StatusOK, workspaceSearchPageJSON(t, rows, 11)), nil
		},
	)

	matches, err := findExactWorkspaceNameMatches(uuidName, orgID)
	if err != nil {
		t.Fatalf("expected exact match after reading all 11 rows, got error: %v", err)
	}
	if len(requestedPages) != 3 || requestedPages[2] != "2" {
		t.Fatalf("expected pages 0, 1, and 2 to be requested, got %v", requestedPages)
	}
	if len(matches) != 1 || matches[0].Name != uuidName {
		t.Fatalf("expected one exact workspace match, got %#v", matches)
	}
}

func TestFindExactWorkspaceNameMatchesRejectsIncompletePaginationMetadata(t *testing.T) {
	uuidName := "550e8400-e29b-41d4-a716-446655440000"
	orgID := "da154170-4582-46d7-8c0f-ea5f1964776d"
	row := workspaceSearchPageRow{
		ID:             "0dd47d1a-d1c9-47dc-897c-40bf4a71d96b",
		Name:           uuidName,
		OrganizationID: orgID,
	}

	tests := []struct {
		name       string
		firstPage  string
		secondPage string
	}{
		{name: "null response", firstPage: `null`},
		{name: "missing total count", firstPage: `{"workspaces":[{"id":"` + row.ID + `","name":"` + uuidName + `","organizationId":"` + orgID + `"}]}`},
		{name: "unparseable total count", firstPage: `{"workspaces":[{"id":"` + row.ID + `","name":"` + uuidName + `","organizationId":"` + orgID + `"}],"total_count":"invalid"}`},
		{name: "fractional legacy total count", firstPage: `{"workspaces":[{"id":"` + row.ID + `","name":"` + uuidName + `","organizationId":"` + orgID + `"}],"total_count":10.5}`},
		{name: "fractional current total count", firstPage: `{"workspaces":[{"id":"` + row.ID + `","name":"` + uuidName + `","organizationId":"` + orgID + `"}],"totalCount":10.5}`},
		{name: "negative total count", firstPage: `{"workspaces":[{"id":"` + row.ID + `","name":"` + uuidName + `","organizationId":"` + orgID + `"}],"total_count":-1}`},
		{name: "conflicting total count aliases", firstPage: `{"workspaces":[{"id":"` + row.ID + `","name":"` + uuidName + `","organizationId":"` + orgID + `"}],"totalCount":1,"total_count":11}`},
		{
			name:       "total count changes between pages",
			firstPage:  workspaceSearchPageJSON(t, []workspaceSearchPageRow{row}, 11),
			secondPage: workspaceSearchPageJSON(t, []workspaceSearchPageRow{row}, 12),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			utils.SetupContextEnv(t)
			utils.SetupMeshkitLoggerTesting(t, false)

			prevToken := utils.TokenFlag
			utils.TokenFlag = utils.GetToken(t)
			defer func() { utils.TokenFlag = prevToken }()

			utils.StartMockery(t)
			defer utils.StopMockery(t)

			httpmock.RegisterRegexpResponder(
				"GET",
				regexp.MustCompile(`/`+workspacesApiPath+`\?`),
				func(req *http.Request) (*http.Response, error) {
					if req.URL.Query().Get("page") == "0" {
						return httpmock.NewStringResponse(http.StatusOK, tt.firstPage), nil
					}
					if tt.secondPage != "" && req.URL.Query().Get("page") == "1" {
						return httpmock.NewStringResponse(http.StatusOK, tt.secondPage), nil
					}
					t.Errorf("unexpected page request: %s", req.URL.Query().Get("page"))
					return httpmock.NewStringResponse(http.StatusBadRequest, "unexpected page"), nil
				},
			)

			matches, err := findExactWorkspaceNameMatches(uuidName, orgID)
			if err == nil {
				t.Fatalf("expected invalid pagination metadata error, got matches: %#v", matches)
			}
		})
	}
}

func TestFindExactWorkspaceNameMatchesRejectsExactMatchWithoutID(t *testing.T) {
	utils.SetupContextEnv(t)
	utils.SetupMeshkitLoggerTesting(t, false)

	prevToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = prevToken }()

	utils.StartMockery(t)
	defer utils.StopMockery(t)

	uuidName := "550e8400-e29b-41d4-a716-446655440000"
	orgID := "da154170-4582-46d7-8c0f-ea5f1964776d"
	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`\?`),
		func(req *http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(
				http.StatusOK,
				`{"workspaces":[{"name":"`+uuidName+`"}],"total_count":1}`,
			), nil
		},
	)

	matches, err := findExactWorkspaceNameMatches(uuidName, orgID)
	if err == nil {
		t.Fatalf("expected invalid API response error for exact match without ID, got matches: %#v", matches)
	}
}

func TestViewWorkspace_UUIDShapedNameCountsExactMatchesAcrossPages(t *testing.T) {
	utils.SetupContextEnv(t)
	defer utils.ResetCommandFlags(WorkSpaceCmd, t)
	utils.SetupMeshkitLoggerTesting(t, false)

	prevToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = prevToken }()
	prevInteractive := utils.IsInteractiveTerminal
	utils.IsInteractiveTerminal = func() bool { return false }
	defer func() { utils.IsInteractiveTerminal = prevInteractive }()

	utils.StartMockery(t)
	defer utils.StopMockery(t)

	mesheryctlflags.InitValidators(WorkSpaceCmd)

	uuidName := "550e8400-e29b-41d4-a716-446655440000"
	orgID := "da154170-4582-46d7-8c0f-ea5f1964776d"
	var detailLookupCalled bool

	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`/`+regexp.QuoteMeta(uuidName)+`\?`),
		func(req *http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(http.StatusNotFound, `workspace not found`), nil
		},
	)
	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`\?`),
		func(req *http.Request) (*http.Response, error) {
			switch req.URL.Query().Get("page") {
			case "0":
				rows := make([]workspaceSearchPageRow, 10)
				rows[0] = workspaceSearchPageRow{
					ID:             "00000000-0000-4000-8000-000000000001",
					Name:           uuidName,
					OrganizationID: orgID,
				}
				for i := 1; i < len(rows); i++ {
					rows[i] = workspaceSearchPageRow{
						ID:             fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1),
						Name:           "prefix-" + uuidName + "-suffix",
						OrganizationID: orgID,
					}
				}
				return httpmock.NewStringResponse(http.StatusOK, workspaceSearchPageJSON(t, rows, 11)), nil
			case "1":
				row := workspaceSearchPageRow{
					ID:             "00000000-0000-4000-8000-000000000011",
					Name:           uuidName,
					OrganizationID: orgID,
				}
				return httpmock.NewStringResponse(http.StatusOK, workspaceSearchPageJSON(t, []workspaceSearchPageRow{row}, 11)), nil
			default:
				t.Errorf("unexpected page %q", req.URL.Query().Get("page"))
				return httpmock.NewStringResponse(http.StatusBadRequest, "unexpected page"), nil
			}
		},
	)
	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`/00000000-0000-4000-8000-000000000001\?`),
		func(req *http.Request) (*http.Response, error) {
			detailLookupCalled = true
			return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
		},
	)

	WorkSpaceCmd.SetArgs([]string{"view", uuidName, "--orgId", orgID})
	defer WorkSpaceCmd.SetArgs(nil)

	err := WorkSpaceCmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "2 items matched") {
		t.Fatalf("expected ambiguity across both pages, got: %v", err)
	}
	if detailLookupCalled {
		t.Fatal("expected ambiguous exact matches not to fetch workspace details")
	}
}

func TestViewWorkspace_UUIDShapedNameDeduplicatesSameWorkspaceAcrossPages(t *testing.T) {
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

	var firstPageRequested, secondPageRequested, detailLookupCalled bool

	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`/`+regexp.QuoteMeta(uuidName)+`\?`),
		func(req *http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(http.StatusNotFound, `workspace not found`), nil
		},
	)

	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`\?`),
		func(req *http.Request) (*http.Response, error) {
			switch req.URL.Query().Get("page") {
			case "0":
				firstPageRequested = true

				rows := make([]workspaceSearchPageRow, 10)
				rows[0] = workspaceSearchPageRow{
					ID:             workspaceID,
					Name:           uuidName,
					OrganizationID: orgID,
				}

				for i := 1; i < len(rows); i++ {
					rows[i] = workspaceSearchPageRow{
						ID:             fmt.Sprintf("00000000-0000-4000-8000-%012d", i),
						Name:           "prefix-" + uuidName + "-suffix",
						OrganizationID: orgID,
					}
				}

				return httpmock.NewStringResponse(
					http.StatusOK,
					workspaceSearchPageJSON(t, rows, 11),
				), nil

			case "1":
				secondPageRequested = true

				// Same workspace appears again on the next page.
				row := workspaceSearchPageRow{
					ID:             workspaceID,
					Name:           uuidName,
					OrganizationID: orgID,
				}

				return httpmock.NewStringResponse(
					http.StatusOK,
					workspaceSearchPageJSON(t, []workspaceSearchPageRow{row}, 11),
				), nil

			default:
				t.Errorf("unexpected page %q", req.URL.Query().Get("page"))
				return httpmock.NewStringResponse(http.StatusBadRequest, "unexpected page"), nil
			}
		},
	)

	httpmock.RegisterRegexpResponder(
		"GET",
		regexp.MustCompile(`/`+workspacesApiPath+`/`+regexp.QuoteMeta(workspaceID)+`\?`),
		func(req *http.Request) (*http.Response, error) {
			detailLookupCalled = true

			row := workspaceSearchPageRow{
				ID:             workspaceID,
				Name:           uuidName,
				OrganizationID: orgID,
			}
			data, _ := json.Marshal(row)

			return httpmock.NewStringResponse(http.StatusOK, string(data)), nil
		},
	)

	WorkSpaceCmd.SetArgs([]string{"view", uuidName, "--orgId", orgID})
	defer WorkSpaceCmd.SetArgs(nil)

	if err := WorkSpaceCmd.Execute(); err != nil {
		t.Fatalf("expected duplicate workspace across pages to resolve successfully, got: %v", err)
	}

	if !firstPageRequested || !secondPageRequested {
		t.Fatalf(
			"expected both search pages to be checked, got page 0=%t page 1=%t",
			firstPageRequested,
			secondPageRequested,
		)
	}

	if !detailLookupCalled {
		t.Fatal("expected details to be fetched for the deduplicated workspace")
	}
}
