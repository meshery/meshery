package filter

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
)

func TestFetchFiltersPreservesUnauthenticatedError(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(tokenPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	originalTokenFlag := utils.TokenFlag
	utils.TokenFlag = tokenPath
	t.Cleanup(func() {
		utils.TokenFlag = originalTokenFlag
	})

	_, err := fetchFilters("http://127.0.0.1", false, "", 25, 0)
	if err == nil {
		t.Fatal("fetchFilters succeeded with an empty token file")
	}
	if got := meshkiterrors.GetCode(err); got != utils.ErrUnauthenticatedCode {
		t.Fatalf("fetchFilters error code = %q, want %q (error: %v)", got, utils.ErrUnauthenticatedCode, err)
	}
}
func TestFetchFiltersWithMissingTokenFileReturnsUnauthenticatedError(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "auth.json")

	originalTokenFlag := utils.TokenFlag
	utils.TokenFlag = tokenPath
	t.Cleanup(func() {
		utils.TokenFlag = originalTokenFlag
	})

	_, err := fetchFilters("http://127.0.0.1", "", 25, 0)
	if err == nil {
		t.Fatal("fetchFilters succeeded with a missing token file")
	}

	if got := meshkiterrors.GetCode(err); got != utils.ErrUnauthenticatedCode {
		t.Fatalf("fetchFilters error code = %q, want %q (error: %v)",
			got, utils.ErrUnauthenticatedCode, err)
	}
}

func TestListCmd(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	// test scenrios for fetching data
	tests := []utils.MesheryCommandTest{
		{
			Name:             "Fetch Filter List",
			Args:             []string{"list"},
			ExpectedResponse: "list.filter.output.golden",
			Fixture:          "list.filter.api.response.golden",
			URL:              "/api/filter",
			ExpectError:      false,
			HttpMethod:       "GET",
			HttpStatusCode:   200,
		},
		{
			Name:             "Fetch Filter List with pagesize",
			Args:             []string{"list", "--page", "1", "--pagesize", "10"},
			ExpectedResponse: "list.filter.output.golden",
			Fixture:          "list.filter.api.response.golden",
			URL:              "/api/filter?pagesize=10&page=0",
			ExpectError:      false,
			HttpMethod:       "GET",
			HttpStatusCode:   200,
		},
		{
			// A server, proxy or provider can answer 200 with the JSON value null (what
			// json.Marshal writes for a nil slice). It must read as "no filters".
			Name:             "Fetch Filter List when the server replies null",
			Args:             []string{"list"},
			ExpectedResponse: "list.filter.output.golden",
			Fixture:          "filter.list.null.api.response.golden",
			URL:              "/api/filter",
			ExpectError:      false,
			HttpMethod:       "GET",
			HttpStatusCode:   200,
		},
		{
			Name:             "List filters with invalid page number",
			Args:             []string{"list", "--page", "0"},
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --page '0'")),
		},
		{
			Name:             "List filters with invalid page size",
			Args:             []string{"list", "--pagesize", "0"},
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --pagesize '0'")),
		},
		{
			Name:             "List filters with too many arguments",
			Args:             []string{"list", "filter1", "filter2"},
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", listUsageMsg)),
		},
	}
	mesheryctlflags.InitValidators(FilterCmd)
	// Run tests
	utils.InvokeMesheryctlTestCommand(t, update, FilterCmd, tests, currDir, "filter")
}

func TestListCmdCount(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	tests := []utils.MesheryListCommandTest{
		{
			Name:             "Fetch Filter Count",
			Args:             []string{"list", "--count"},
			ExpectedResponse: "list.filter.count.output.golden",
			Fixture:          "filter.list.api.response.golden",
			URL:              "/api/filter",
			ExpectError:      false,
		},
		{
			Name:             "Fetch Filter Count when the server replies null",
			Args:             []string{"list", "--count"},
			ExpectedResponse: "list.filter.count.empty.output.golden",
			Fixture:          "filter.list.null.api.response.golden",
			URL:              "/api/filter",
			ExpectError:      false,
		},
		{
			Name:             "Fetch Filter Count with no matching filters",
			Args:             []string{"list", "nonexistent", "--count"},
			ExpectedResponse: "list.filter.count.empty.output.golden",
			Fixture:          "filter.list.empty.api.response.golden",
			URL:              "/api/filter",
			ExpectError:      false,
		},
		{
			// The full query pins the catalog path: without it httpmock would
			// also answer a request for /api/filter/catalog with extra parameters.
			Name:             "Fetch Filter List from the catalog",
			Args:             []string{"list", "--catalog", "--page", "1"},
			ExpectedResponse: "list.filter.catalog.output.golden",
			Fixture:          "filter.catalog.list.api.response.golden",
			URL:              "/api/filter/catalog?pagesize=25&page=0",
			ExpectError:      false,
		},
		{
			Name:             "Search the catalog for a filter",
			Args:             []string{"list", "Test", "--catalog", "--page", "1"},
			ExpectedResponse: "list.filter.catalog.search.output.golden",
			Fixture:          "filter.catalog.search.api.response.golden",
			URL:              "/api/filter/catalog?pagesize=25&page=0&search=Test",
			ExpectError:      false,
		},
		{
			Name:             "Fetch the catalog filter count",
			Args:             []string{"list", "--catalog", "--count"},
			ExpectedResponse: "list.filter.catalog.count.output.golden",
			Fixture:          "filter.catalog.list.api.response.golden",
			URL:              "/api/filter/catalog?pagesize=25&page=0",
			ExpectError:      false,
		},
		{
			Name:             "Fetch Filter List shows the total count of filters",
			Args:             []string{"list", "--pagesize", "2"},
			ExpectedResponse: "list.filter.page.output.golden",
			Fixture:          "filter.list.api.response.golden",
			URL:              "/api/filter",
			ExpectError:      false,
		},
	}

	mesheryctlflags.InitValidators(FilterCmd)
	utils.InvokeMesheryctlTestListCommand(t, update, FilterCmd, tests, currDir, "filter")
}

func TestProcessFilterData(t *testing.T) {
	ts := time.Date(2025, time.January, 2, 3, 4, 5, 0, time.UTC)
	filterID := core.Uuid{0x12, 0x34, 0x56, 0x78, 0x90, 0xab, 0xcd, 0xef, 0x12, 0x34, 0x56, 0x78, 0x90, 0xab, 0xcd, 0xef}
	longOwner := "user1234-5678-90ab-cdef-1234567890ab"
	shortOwner := "usr"

	header, data, footer := processFilterData(nil, false, true)
	if header != nil || data != nil || footer != nil {
		t.Fatalf("processFilterData(nil) = (%v, %v, %v), want (nil, nil, nil)", header, data, footer)
	}

	tests := []struct {
		name       string
		isVerbose  bool
		isLocal    bool
		filter     models.MesheryFilter
		wantHeader []string
		wantRow    []string
		wantFooter []string
	}{
		{
			name:       "local non-verbose handles nil id and timestamps",
			isVerbose:  false,
			isLocal:    true,
			filter:     models.MesheryFilter{Name: "my-filter.wasm"},
			wantHeader: []string{"FILTER ID", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"N/A", "my-filter", "N/A", "N/A"},
			wantFooter: []string{"Total", "1", "", ""},
		},
		{
			name:       "local verbose handles nil id and timestamps",
			isVerbose:  true,
			isLocal:    true,
			filter:     models.MesheryFilter{Name: "my-filter.wasm"},
			wantHeader: []string{"FILTER ID", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"N/A", "my-filter", "N/A", "N/A"},
			wantFooter: []string{"Total", "1", "", ""},
		},
		{
			name:       "remote non-verbose handles nil id, owner, and timestamps",
			isVerbose:  false,
			isLocal:    false,
			filter:     models.MesheryFilter{Name: "remote-filter.wasm"},
			wantHeader: []string{"FILTER ID", "OWNER", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"N/A", "null", "remote-filter", "N/A", "N/A"},
			wantFooter: []string{"Total", "1", "", "", ""},
		},
		{
			name:       "remote non-verbose handles short owner without slice panic",
			isVerbose:  false,
			isLocal:    false,
			filter:     models.MesheryFilter{ID: &filterID, Owner: &shortOwner, Name: "short-owner.wasm", CreatedAt: &ts, UpdatedAt: &ts},
			wantHeader: []string{"FILTER ID", "OWNER", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"12345678", "usr", "short-owner", "01-02-2025", "01-02-2025"},
			wantFooter: []string{"Total", "1", "", "", ""},
		},
		{
			name:       "remote non-verbose truncates id, owner, and timestamp",
			isVerbose:  false,
			isLocal:    false,
			filter:     models.MesheryFilter{ID: &filterID, Owner: &longOwner, Name: "short-filter.wasm", CreatedAt: &ts, UpdatedAt: &ts},
			wantHeader: []string{"FILTER ID", "OWNER", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"12345678", "user1234", "short-filter", "01-02-2025", "01-02-2025"},
			wantFooter: []string{"Total", "1", "", "", ""},
		},
		{
			name:       "remote verbose formats full owner and timestamp",
			isVerbose:  true,
			isLocal:    false,
			filter:     models.MesheryFilter{ID: &filterID, Owner: &longOwner, Name: "full-filter.wasm", CreatedAt: &ts, UpdatedAt: &ts},
			wantHeader: []string{"FILTER ID", "OWNER", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"12345678-90ab-cdef-1234-567890abcdef", longOwner, "full-filter", "01-02-2025 03:04:05", "01-02-2025 03:04:05"},
			wantFooter: []string{"Total", "1", "", "", ""},
		},
		{
			name:       "a dot that is not a file suffix stays in the filter name",
			isVerbose:  true,
			isLocal:    true,
			filter:     models.MesheryFilter{ID: &filterID, Name: "app.v2", CreatedAt: &ts, UpdatedAt: &ts},
			wantHeader: []string{"FILTER ID", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"12345678-90ab-cdef-1234-567890abcdef", "app.v2", "01-02-2025 03:04:05", "01-02-2025 03:04:05"},
			wantFooter: []string{"Total", "1", "", ""},
		},
		{
			name:       "a .wasm suffix is removed from the filter name",
			isVerbose:  true,
			isLocal:    true,
			filter:     models.MesheryFilter{ID: &filterID, Name: "rate-limit.wasm", CreatedAt: &ts, UpdatedAt: &ts},
			wantHeader: []string{"FILTER ID", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"12345678-90ab-cdef-1234-567890abcdef", "rate-limit", "01-02-2025 03:04:05", "01-02-2025 03:04:05"},
			wantFooter: []string{"Total", "1", "", ""},
		},
		{
			name:       "an upper-case .WASM suffix is removed too",
			isVerbose:  true,
			isLocal:    true,
			filter:     models.MesheryFilter{ID: &filterID, Name: "Rate-Limit.WASM", CreatedAt: &ts, UpdatedAt: &ts},
			wantHeader: []string{"FILTER ID", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"12345678-90ab-cdef-1234-567890abcdef", "Rate-Limit", "01-02-2025 03:04:05", "01-02-2025 03:04:05"},
			wantFooter: []string{"Total", "1", "", ""},
		},
		{
			name:       "local verbose keeps full id and timestamp",
			isVerbose:  true,
			isLocal:    true,
			filter:     models.MesheryFilter{ID: &filterID, Name: "full-local.wasm", CreatedAt: &ts, UpdatedAt: &ts},
			wantHeader: []string{"FILTER ID", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"12345678-90ab-cdef-1234-567890abcdef", "full-local", "01-02-2025 03:04:05", "01-02-2025 03:04:05"},
			wantFooter: []string{"Total", "1", "", ""},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotHeader, gotData, gotFooter := processFilterData(&models.FiltersAPIResponse{
				Filters:    []models.MesheryFilter{tt.filter},
				TotalCount: 1,
			}, tt.isVerbose, tt.isLocal)
			if !reflect.DeepEqual(gotHeader, tt.wantHeader) {
				t.Errorf("gotHeader = %#v, want %#v", gotHeader, tt.wantHeader)
			}
			if !reflect.DeepEqual(gotData, [][]string{tt.wantRow}) {
				t.Errorf("gotData = %#v, want %#v", gotData, [][]string{tt.wantRow})
			}
			if !reflect.DeepEqual(gotFooter, tt.wantFooter) {
				t.Errorf("gotFooter = %#v, want %#v", gotFooter, tt.wantFooter)
			}
		})
	}
}

// TestFormatFilterTime pins the filter list timestamp format at the function
// itself: zero-padded like design list, and N/A for a nil timestamp in both modes.
func TestFormatFilterTime(t *testing.T) {
	ts := time.Date(2025, time.January, 2, 10, 5, 3, 0, time.UTC)
	tests := []struct {
		name    string
		t       *time.Time
		verbose bool
		want    string
	}{
		{name: "nil timestamp is N/A", t: nil, verbose: false, want: "N/A"},
		{name: "nil timestamp is N/A in verbose mode", t: nil, verbose: true, want: "N/A"},
		{name: "date is zero-padded", t: &ts, verbose: false, want: "01-02-2025"},
		{name: "time is zero-padded in verbose mode", t: &ts, verbose: true, want: "01-02-2025 10:05:03"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatFilterTime(tt.t, tt.verbose); got != tt.want {
				t.Errorf("formatFilterTime() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFetchFiltersPreservesMakeRequestError(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	t.Cleanup(func() {
		utils.StopMockery(t)
	})
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)

	endpoint := testContext.BaseURL + "/api/filter?pagesize=25&page=0"
	httpmock.Reset()
	httpmock.RegisterResponder(http.MethodGet, endpoint,
		httpmock.NewStringResponder(http.StatusInternalServerError, "server boom"))

	_, err := fetchFilters(testContext.BaseURL, false, "", 25, 0)
	if err == nil {
		t.Fatal("expected error from fetchFilters")
	}
	if strings.Contains(err.Error(), "Unable to create a response from request") {
		t.Fatalf("fetchFilters wrapped MakeRequest error in ErrRequestResponse: %v", err)
	}
	if !strings.Contains(err.Error(), "server boom") {
		t.Fatalf("fetchFilters error = %q, want it to contain %q", err.Error(), "server boom")
	}
	if got := meshkiterrors.GetCode(err); got != utils.ErrMesheryServerInternalErrorCode {
		t.Fatalf("fetchFilters error code = %q, want %q (error: %v)", got, utils.ErrMesheryServerInternalErrorCode, err)
	}
	if count := httpmock.GetCallCountInfo()["GET "+endpoint]; count != 1 {
		t.Fatalf("GET %s call count = %d, want 1", endpoint, count)
	}
}
