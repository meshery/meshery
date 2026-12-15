package filter

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ghodss/yaml"
	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"github.com/stretchr/testify/require"
)

func TestViewCmd(t *testing.T) {
	mesheryctlflags.InitValidators(FilterCmd)

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	ListTests := []utils.MesheryListCommandTest{
		{
			Name:             "Fetch Filter View",
			Args:             []string{"view", "KumaTest"},
			ExpectedResponse: "view.filter.output.golden",
			Fixture:          "view.filter.api.response.golden",
			URL:              "/api/filter",
			ExpectError:      false,
		},
		{
			Name:             "Fetch Kuma Filter View with ID",
			Args:             []string{"view", "957fbc9b-a655-4892-823d-375102a9587c"},
			ExpectedResponse: "view.id.filter.output.golden",
			Fixture:          "view.id.filter.api.response.golden",
			URL:              "/api/filter/957fbc9b-a655-4892-823d-375102a9587c",
			ExpectError:      false,
		},
	}

	utils.InvokeMesheryctlTestListCommand(t, update, FilterCmd, ListTests, currDir, "filter")
}

func TestFilterViewSaveCreatesFileWithExtension(t *testing.T) {
	mesheryctlflags.InitValidators(FilterCmd)

	const filterID = "957fbc9b-a655-4892-823d-375102a9587c"

	mesheryDir := utils.IsolateMesheryHome(t)

	run := utils.MesheryCommandRun{
		Cmd:        FilterCmd,
		Args:       []string{"view", filterID, "--output-format", "json", "--save"},
		CommandDir: utils.CallerDir(t),
		Mocks: []utils.MockURL{
			{
				URL:      "/api/filter",
				Response: "view.filter.api.response.golden",
			},
			{
				URL:      "/api/filter/" + filterID,
				Response: "view.id.filter.api.response.golden",
			},
		},
	}
	if _, err := utils.RunMesheryctlCommand(t, run); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	utils.AssertFileExists(t, filepath.Join(mesheryDir, "filter_KumaTest_957fbc9b.json"))
}

func TestSelectFilterByName(t *testing.T) {
	original := runFilterSelectPrompt
	t.Cleanup(func() { runFilterSelectPrompt = original })
	first := &models.MesheryFilter{Name: "auth"}
	second := &models.MesheryFilter{Name: "auth"}
	upper := &models.MesheryFilter{Name: "AUTH"}
	partial := &models.MesheryFilter{Name: "oauth2-proxy"}
	tests := []struct {
		name      string
		filters   []*models.MesheryFilter
		query     string
		want      *models.MesheryFilter
		wantError bool
		prompt    bool
	}{
		{"exact before substring", []*models.MesheryFilter{partial, first}, "auth", first, false, false},
		{"exact before case-insensitive", []*models.MesheryFilter{upper, first}, "auth", first, false, false},
		{"case-insensitive", []*models.MesheryFilter{upper}, "auth", upper, false, false},
		{"substring rejected", []*models.MesheryFilter{partial}, "auth", nil, true, false},
		{"duplicate exact prompts", []*models.MesheryFilter{first, second}, "auth", second, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			runFilterSelectPrompt = func(_ string, _ []string) (int, error) { called = true; return 1, nil }
			got, err := selectFilterByName(tt.filters, tt.query)
			if (err != nil) != tt.wantError || got != tt.want || called != tt.prompt {
				t.Fatalf("got %v, err %v, prompted %v", got, err, called)
			}
		})
	}
}

func TestFetchFilterSearchPages(t *testing.T) {
	got, err := searchFilterPages(t, "auth & token",
		models.MesheryFilterPage{
			PageSize: 3, TotalCount: 2,
			Filters: []*models.MesheryFilter{
				{ID: paginationFilter(1).ID, Name: "partial"},
				nil,
				{ID: new(core.Uuid), Name: "zero ID"},
			},
		},
		models.MesheryFilterPage{
			PageSize: 3, TotalCount: 2,
			Filters: []*models.MesheryFilter{{Name: "missing ID"}, {ID: paginationFilter(2).ID, Name: "auth & token"}},
		},
	)
	require.NoError(t, err)
	require.NotNil(t, got)
	var names []string
	for _, row := range got.Filters {
		require.NotNil(t, row)
		require.NotNil(t, row.ID)
		names = append(names, row.Name)
	}
	require.Equal(t, []string{"partial", "auth & token"}, names)
}

func TestFilterViewNotFoundReturnsTypedError(t *testing.T) {
	mesheryctlflags.InitValidators(FilterCmd)
	for _, tt := range []struct{ name, idLookup, search string }{
		{"empty page", "view.nonexisting.filter.api.response.golden", "view.nonexisting.filter.api.response.golden"},
		{"null page", "view.filter.api.response.golden", "filter.list.null.api.response.golden"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := utils.RunMesheryctlCommand(t, utils.MesheryCommandRun{
				Cmd:        FilterCmd,
				Args:       []string{"view", "KumaTest"},
				CommandDir: utils.CallerDir(t),
				Mocks: []utils.MockURL{
					{URL: "/api/filter", Response: tt.idLookup},
					{URL: "/api/filter?pagesize=10000&search=KumaTest&page=0", Response: tt.search},
				},
			})
			require.Error(t, err)
			require.Equal(t, ErrFilterNotFoundCode, mkerrors.GetCode(err))
		})
	}
}

func mockFilterAPI(t *testing.T, responder httpmock.Responder) {
	t.Helper()
	testContext := utils.InitTestEnvironment(t)
	utils.TokenFlag = utils.GetToken(t)
	utils.SetupMeshkitLoggerTesting(t, false)
	httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/filter", responder)
	t.Cleanup(func() { utils.StopMockery(t) })
}

func runFilterViewWithResponder(t *testing.T, arg string, responder httpmock.Responder) (stdout, stderr, logged string, err error) {
	t.Helper()
	mesheryctlflags.InitValidators(FilterCmd)
	mockFilterAPI(t, responder)

	var output, commandErrors, logErrors bytes.Buffer
	previousOut, previousErr := FilterCmd.OutOrStdout(), FilterCmd.ErrOrStderr()
	previousSilenceUsage := FilterCmd.SilenceUsage
	FilterCmd.SilenceUsage = true
	FilterCmd.SetOut(&output)
	FilterCmd.SetErr(&commandErrors)
	utils.Log.UpdateErrorLogOutput(&logErrors)
	defer func() {
		utils.Log.UpdateErrorLogOutput(os.Stderr)
		FilterCmd.SetOut(previousOut)
		FilterCmd.SetErr(previousErr)
		FilterCmd.SilenceUsage = previousSilenceUsage
		utils.ResetCommandFlags(FilterCmd, t)
	}()
	FilterCmd.SetArgs([]string{"view", arg})
	err = FilterCmd.Execute()
	return output.String(), commandErrors.String(), logErrors.String(), err
}

func requireFilterViewPaginationError(t *testing.T, stdout, stderr, logged string, err error) {
	t.Helper()
	require.ErrorContains(t, err, "incomplete filter search results")
	require.Equal(t, display.ErrPaginationCode, mkerrors.GetCode(err))
	require.Equal(t, 1, strings.Count(stderr, "incomplete filter search results"))
	require.NotContains(t, stderr, display.ErrPaginationCode)
	require.Empty(t, logged)
	require.Empty(t, stdout)
}

func TestFilterViewSinglePageCounts(t *testing.T) {
	const id = "957fbc9b-a655-4892-823d-375102a9587c"
	const response = `{"page":0,%s,"filters":[{"id":"` + id + `","name":"auth"}]}`
	const legacy = `"page_size":10,"total_count":1`
	for _, tt := range []struct {
		name     string
		metadata string
		wantErr  string
	}{
		{"legacy count", legacy, ""},
		{"complete zero page size", `"pageSize":0,"totalCount":1`, ""},
		{"incomplete zero page size", `"pageSize":0,"totalCount":2`, "unique filter count 1 differs from advertised total 2"},
		{"explicit zero with a legacy size", `"pageSize":0,"page_size":10,"totalCount":2`, "unique filter count 1 differs from advertised total 2"},
		{"explicit zero", `"pageSize":10,"totalCount":0`, "unique filter count 1 differs from advertised total 0"},
		{"explicit zero with a legacy count", `"pageSize":10,"totalCount":0,"total_count":1`, "unique filter count 1 differs from advertised total 0"},
		{"missing count", `"pageSize":10`, "missing total count"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var requested []string
			stdout, stderr, logged, err := runFilterViewWithResponder(t, "auth", func(req *http.Request) (*http.Response, error) {
				query := req.URL.Query()
				metadata := legacy
				if query.Get("search") == "auth" {
					requested = append(requested, query.Get("page"))
					metadata = tt.metadata
				}
				return httpmock.NewStringResponse(http.StatusOK, fmt.Sprintf(response, metadata)), nil
			})
			require.Equal(t, []string{"0"}, requested)
			if tt.wantErr != "" {
				requireFilterViewPaginationError(t, stdout, stderr, logged, err)
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Empty(t, stderr)
			require.Empty(t, logged)
			var selected models.MesheryFilter
			require.NoError(t, yaml.Unmarshal([]byte(stdout), &selected))
			require.NotNil(t, selected.ID)
			require.Equal(t, id, selected.ID.String())
			require.Equal(t, "auth", selected.Name)
		})
	}
}

func TestFilterViewIncompleteSecondPage(t *testing.T) {
	filters := []*models.MesheryFilter{paginationFilter(1), paginationFilter(2), paginationFilter(3)}
	first := &models.MesheryFilterPage{PageSize: 1, TotalCount: 3, Filters: filters[:1]}
	for _, tt := range []struct {
		name   string
		second *models.MesheryFilterPage
	}{
		{"replay", first},
		{"replay with decreased total", &models.MesheryFilterPage{PageSize: 1, TotalCount: 1, Filters: filters[:1]}},
		{"changed page size", &models.MesheryFilterPage{PageSize: 2, TotalCount: 3, Filters: filters[1:]}},
		{"null", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pages := map[string]*models.MesheryFilterPage{"0": first, "1": tt.second}
			var requested []string
			stdout, stderr, logged, err := runFilterViewWithResponder(t, "auth", func(req *http.Request) (*http.Response, error) {
				query := req.URL.Query()
				if !query.Has("search") {
					return httpmock.NewJsonResponse(http.StatusOK, models.MesheryFilterPage{PageSize: 10000, TotalCount: 3, Filters: filters})
				}
				number := query.Get("page")
				requested = append(requested, number)
				page, ok := pages[number]
				if !ok || len(requested) > len(pages) || query.Get("search") != "auth" {
					return nil, fmt.Errorf("unexpected search request: %s", req.URL)
				}
				return httpmock.NewJsonResponse(http.StatusOK, page)
			})
			require.Equal(t, []string{"0", "1"}, requested)
			requireFilterViewPaginationError(t, stdout, stderr, logged, err)
		})
	}

	_, stderr, logged, err := runFilterViewWithResponder(t, "--unknown-filter-flag", httpmock.NewStringResponder(http.StatusOK, "{}"))
	require.ErrorContains(t, err, "unknown flag")
	require.Contains(t, stderr, "unknown flag")
	require.Empty(t, logged)
}

func TestFilterViewFetchErrorReportedOnce(t *testing.T) {
	const failure = "filter service unavailable"
	for _, tt := range []struct {
		arg   string
		pages []string
	}{
		{"--all", []string{""}},
		{"auth", []string{"", "0"}},
	} {
		t.Run(tt.arg, func(t *testing.T) {
			var requested []string
			_, stderr, logged, err := runFilterViewWithResponder(t, tt.arg, func(req *http.Request) (*http.Response, error) {
				query := req.URL.Query()
				requested = append(requested, query.Get("page"))
				if tt.arg == "auth" && !query.Has("search") {
					return httpmock.NewStringResponse(http.StatusOK, `{"totalCount":0,"filters":[]}`), nil
				}
				return httpmock.NewStringResponse(http.StatusInternalServerError, failure), nil
			})
			require.Equal(t, tt.pages, requested)
			require.ErrorContains(t, err, failure)
			require.Equal(t, utils.ErrMesheryServerInternalErrorCode, mkerrors.GetCode(err))
			require.Equal(t, 1, strings.Count(stderr, failure))
			require.NotContains(t, stderr, display.ErrPaginationCode)
			require.Empty(t, logged)
		})
	}
}
