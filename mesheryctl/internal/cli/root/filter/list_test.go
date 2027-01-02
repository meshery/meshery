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

	"github.com/eiannone/keyboard"
	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"github.com/spf13/viper"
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

func TestListCmdMissingContextToken(t *testing.T) {
	utils.SetupContextEnv(t)
	defer viper.Reset()
	viper.Set("contexts."+viper.GetString("current-context")+".token", "")
	mesheryctlflags.InitValidators(FilterCmd)
	utils.ResetCommandFlags(FilterCmd, t)
	defer FilterCmd.SetArgs(nil)

	for _, args := range [][]string{{"list"}, {"list", "--count"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			defer utils.ResetCommandFlags(FilterCmd, t)
			FilterCmd.SetArgs(args)
			err := FilterCmd.Execute()
			if err == nil || meshkiterrors.GetCode(err) != utils.ErrAttachAuthTokenCode {
				t.Fatalf("expected %s for missing context token, got %v", utils.ErrAttachAuthTokenCode, err)
			}
			if remedy := meshkiterrors.GetRemedy(err); !strings.Contains(remedy, "mesheryctl system login") {
				t.Errorf("missing login guidance in %q", remedy)
			}
		})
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
			Name:             "Fetch Filter List when the filters field is absent",
			Args:             []string{"list"},
			ExpectedResponse: "list.filter.output.golden",
			Fixture:          "list.filter.api.response.golden",
			URL:              "/api/filter",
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
			URL:              "/api/filter/catalog?page=0&pagesize=25",
			ExpectError:      false,
		},
		{
			Name:             "Search the catalog for a filter",
			Args:             []string{"list", "Test", "--catalog", "--page", "1"},
			ExpectedResponse: "list.filter.catalog.search.output.golden",
			Fixture:          "filter.catalog.search.api.response.golden",
			URL:              "/api/filter/catalog?page=0&pagesize=25&search=Test",
			ExpectError:      false,
		},
		{
			Name:             "Fetch the catalog filter count",
			Args:             []string{"list", "--catalog", "--count"},
			ExpectedResponse: "list.filter.catalog.count.output.golden",
			Fixture:          "filter.catalog.list.api.response.golden",
			URL:              "/api/filter/catalog?page=0&pagesize=25",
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

func TestListPagination(t *testing.T) {
	mesheryctlflags.InitValidators(FilterCmd)
	fixtures := filepath.Join(utils.CallerDir(t), "fixtures")
	firstPage := utils.NewGoldenFile(t, "filter.list.api.response.golden", fixtures).Load()
	emptyPage := utils.NewGoldenFile(t, "filter.list.empty.api.response.golden", fixtures).Load()
	pages := map[string]string{
		"0": firstPage,
		"1": `{"totalCount":5,"filters":[{"name":"Third"},{"name":"Fourth"}]}`,
		"2": `{"totalCount":5,"filters":[{"name":"Fifth"}]}`,
	}

	tests := []struct {
		name        string
		flags       []string
		keys        []keyboard.Key
		noTerminal  bool
		search      string
		empty       bool
		serverError bool
		wantSize    int
		wantPages   []string
		wantRows    []string
	}{
		{
			name:      "default page size",
			wantSize:  25,
			wantPages: []string{"0"},
			wantRows:  []string{"Kuma-Test", "RolloutAndIstio"},
		},
		{
			name:      "explicit first page with custom page size",
			flags:     []string{"--page", "1", "--pagesize", "10"},
			wantSize:  10,
			wantPages: []string{"0"},
			wantRows:  []string{"Kuma-Test", "RolloutAndIstio"},
		},
		{
			name:      "Enter through all pages",
			flags:     []string{"--pagesize", "2"},
			keys:      []keyboard.Key{keyboard.KeyEnter, keyboard.KeyEnter},
			wantSize:  2,
			wantPages: []string{"0", "1", "2"},
			wantRows:  []string{"Kuma-Test", "RolloutAndIstio", "Third", "Fourth", "Fifth"},
		},
		{
			name:      "Escape after first page",
			flags:     []string{"--pagesize", "2"},
			keys:      []keyboard.Key{keyboard.KeyEsc},
			wantSize:  2,
			wantPages: []string{"0"},
			wantRows:  []string{"Kuma-Test", "RolloutAndIstio"},
		},
		{
			name:       "no terminal",
			flags:      []string{"--pagesize", "2"},
			noTerminal: true,
			wantSize:   2,
			wantPages:  []string{"0"},
			wantRows:   []string{"Kuma-Test", "RolloutAndIstio"},
		},
		{
			name:      "explicit second page",
			flags:     []string{"--page", "2", "--pagesize", "2"},
			wantSize:  2,
			wantPages: []string{"1"},
			wantRows:  []string{"Third", "Fourth"},
		},
		{
			name:      "Down and Space keep search on every page",
			flags:     []string{"--pagesize", "2"},
			search:    "Test Filter",
			keys:      []keyboard.Key{keyboard.KeyArrowDown, keyboard.KeySpace},
			wantSize:  2,
			wantPages: []string{"0", "1", "2"},
			wantRows:  []string{"Kuma-Test", "RolloutAndIstio", "Third", "Fourth", "Fifth"},
		},
		{
			name:      "empty search result",
			flags:     []string{"--pagesize", "2"},
			search:    "missing",
			empty:     true,
			wantSize:  2,
			wantPages: []string{"0"},
		},
		{
			name:        "server error on second page",
			flags:       []string{"--pagesize", "2"},
			keys:        []keyboard.Key{keyboard.KeyEnter},
			serverError: true,
			wantSize:    2,
			wantPages:   []string{"0", "1"},
			wantRows:    []string{"Kuma-Test", "RolloutAndIstio"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			defer utils.ResetCommandFlags(FilterCmd, t)
			utils.TokenFlag = utils.GetToken(t)
			logs := utils.SetupMeshkitLoggerTesting(t, false)

			interactive, readKey := utils.IsInteractiveTerminal, display.ReadNavigationKey
			t.Cleanup(func() {
				utils.IsInteractiveTerminal, display.ReadNavigationKey = interactive, readKey
			})
			utils.IsInteractiveTerminal = func() bool { return !tt.noTerminal }
			reads := 0
			display.ReadNavigationKey = func() (<-chan keyboard.KeyEvent, func(), error) {
				if reads >= len(tt.keys) {
					t.Fatal("unexpected key read")
				}
				events := make(chan keyboard.KeyEvent, 1)
				events <- keyboard.KeyEvent{Key: tt.keys[reads]}
				close(events)
				reads++
				return events, func() {}, nil
			}

			var requested []string
			httpmock.RegisterResponder(http.MethodGet, ctx.BaseURL+"/api/filter", func(req *http.Request) (*http.Response, error) {
				query := req.URL.Query()
				page := query.Get("page")
				requested = append(requested, page)
				if got := query.Get("pagesize"); got != fmt.Sprint(tt.wantSize) {
					t.Errorf("page %s pagesize = %q, want %d", page, got, tt.wantSize)
				}
				if got := query.Get("search"); got != tt.search {
					t.Errorf("page %s search = %q, want %q", page, got, tt.search)
				}
				if tt.serverError && page == "1" {
					return httpmock.NewStringResponse(http.StatusInternalServerError, "page failed"), nil
				}
				if tt.empty {
					return httpmock.NewStringResponse(http.StatusOK, emptyPage), nil
				}
				return httpmock.NewStringResponse(http.StatusOK, pages[page]), nil
			})

			out, err := os.CreateTemp(t.TempDir(), "stdout")
			if err != nil {
				t.Fatal(err)
			}
			stdout := os.Stdout
			defer func() {
				os.Stdout = stdout
				_ = out.Close()
			}()
			os.Stdout = out
			args := append([]string{"list"}, tt.flags...)
			if tt.search != "" {
				args = append(args, tt.search)
			}
			FilterCmd.SetArgs(args)
			FilterCmd.SetOut(logs)
			FilterCmd.SetErr(logs)
			defer FilterCmd.SetOut(nil)
			defer FilterCmd.SetErr(nil)
			err = FilterCmd.Execute()
			if tt.serverError {
				if err == nil || meshkiterrors.GetCode(err) != ErrFetchFilterCode {
					t.Fatalf("expected filter fetch error, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			utils.Equals(t, tt.wantPages, requested)
			utils.Equals(t, len(tt.keys), reads)
			if tt.empty && (!strings.Contains(logs.String(), "No WASM Filter to display with name :") || !strings.Contains(logs.String(), "missing")) {
				t.Errorf("missing empty search message in %q", logs.String())
			}
			output, err := os.ReadFile(out.Name())
			if err != nil {
				t.Fatal(err)
			}
			got := string(output)
			for _, row := range tt.wantRows {
				if strings.Count(got, row) != 1 {
					t.Errorf("expected %q once in %s", row, got)
				}
			}
			pageCount := (len(tt.wantRows) + tt.wantSize - 1) / tt.wantSize
			utils.Equals(t, pageCount, strings.Count(got, "Page: "))
			utils.Equals(t, pageCount, strings.Count(got, "Total number of filters: 5"))
		})
	}
}

// runFilterList runs `filter list --pagesize 2` against a mocked server. respond
// returns the body for a requested page and keys are fed to the paginator in
// order. It returns the logged output and the pages that were requested.
func runFilterList(t *testing.T, tokenFlag string, args []string, keys []keyboard.Key, respond func(page string) string) (string, []string) {
	t.Helper()
	ctx := utils.InitTestEnvironment(t)
	t.Cleanup(func() { utils.StopMockery(t) })
	mesheryctlflags.InitValidators(FilterCmd)
	t.Cleanup(func() { utils.ResetCommandFlags(FilterCmd, t) })
	// Point the context token at the fixture so no token under ~/.meshery is read.
	viper.Set("tokens", []map[string]string{{"name": "default", "location": utils.GetToken(t)}})
	originalToken := utils.TokenFlag
	t.Cleanup(func() { utils.TokenFlag = originalToken })
	utils.TokenFlag = tokenFlag
	logs := utils.SetupMeshkitLoggerTesting(t, false)

	interactive, readKey := utils.IsInteractiveTerminal, display.ReadNavigationKey
	t.Cleanup(func() {
		utils.IsInteractiveTerminal, display.ReadNavigationKey = interactive, readKey
	})
	utils.IsInteractiveTerminal = func() bool { return true }
	reads := 0
	display.ReadNavigationKey = func() (<-chan keyboard.KeyEvent, func(), error) {
		if reads >= len(keys) {
			t.Fatal("unexpected key read")
		}
		events := make(chan keyboard.KeyEvent, 1)
		events <- keyboard.KeyEvent{Key: keys[reads]}
		close(events)
		reads++
		return events, func() {}, nil
	}

	var requested []string
	httpmock.RegisterResponder(http.MethodGet, ctx.BaseURL+"/api/filter", func(req *http.Request) (*http.Response, error) {
		page := req.URL.Query().Get("page")
		requested = append(requested, page)
		return httpmock.NewStringResponse(http.StatusOK, respond(page)), nil
	})

	out, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	t.Cleanup(func() {
		os.Stdout = stdout
		_ = out.Close()
	})
	os.Stdout = out
	FilterCmd.SetArgs(append([]string{"list", "--pagesize", "2"}, args...))
	FilterCmd.SetOut(logs)
	FilterCmd.SetErr(logs)
	t.Cleanup(func() {
		FilterCmd.SetOut(nil)
		FilterCmd.SetErr(nil)
	})
	if err := FilterCmd.Execute(); err != nil {
		t.Fatal(err)
	}
	utils.Equals(t, len(keys), reads)
	return logs.String(), requested
}

func TestListCmdRestoresTokenFlag(t *testing.T) {
	fixtures := filepath.Join(utils.CallerDir(t), "fixtures")
	firstPage := utils.NewGoldenFile(t, "filter.list.api.response.golden", fixtures).Load()
	fixtureToken := utils.GetToken(t)

	tests := []struct {
		name      string
		tokenFlag string
	}{
		{name: "context token fallback does not leak", tokenFlag: ""},
		{name: "explicit token flag is kept", tokenFlag: fixtureToken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, requested := runFilterList(t, tt.tokenFlag, []string{"--page", "1"}, nil, func(string) string { return firstPage })
			utils.Equals(t, []string{"0"}, requested)
			utils.Equals(t, tt.tokenFlag, utils.TokenFlag)
		})
	}
}

func TestListCmdNoFiltersMessage(t *testing.T) {
	fixtures := filepath.Join(utils.CallerDir(t), "fixtures")
	firstPage := utils.NewGoldenFile(t, "filter.list.api.response.golden", fixtures).Load()
	emptyPage := utils.NewGoldenFile(t, "filter.list.empty.api.response.golden", fixtures).Load()
	emptyLaterPage := `{"totalCount":5,"filters":[]}`

	tests := []struct {
		name       string
		args       []string
		keys       []keyboard.Key
		respond    func(page string) string
		wantPages  []string
		wantMsg    string
		wantNoName bool
	}{
		{
			name: "empty later page while filters exist stays silent",
			keys: []keyboard.Key{keyboard.KeyEnter},
			respond: func(page string) string {
				if page == "0" {
					return firstPage
				}
				return emptyLaterPage
			},
			wantPages: []string{"0", "1"},
		},
		{
			name:       "no filters at all",
			respond:    func(string) string { return emptyPage },
			wantPages:  []string{"0"},
			wantMsg:    "No WASM Filter to display",
			wantNoName: true,
		},
		{
			name:      "no filters match the search",
			args:      []string{"missing"},
			respond:   func(string) string { return emptyPage },
			wantPages: []string{"0"},
			wantMsg:   "No WASM Filter to display with name :",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logged, requested := runFilterList(t, utils.GetToken(t), tt.args, tt.keys, tt.respond)
			utils.Equals(t, tt.wantPages, requested)
			if tt.wantMsg == "" {
				if strings.Contains(logged, "No WASM Filter to display") {
					t.Errorf("unexpected empty-list message in %q", logged)
				}
				return
			}
			if !strings.Contains(logged, tt.wantMsg) {
				t.Errorf("missing %q in %q", tt.wantMsg, logged)
			}
			if tt.wantNoName && strings.Contains(logged, "with name") {
				t.Errorf("unexpected search wording in %q", logged)
			}
		})
	}
}

func TestProcessFilterData(t *testing.T) {
	ts := time.Date(2025, time.January, 2, 3, 4, 5, 0, time.UTC)
	filterID := core.Uuid{0x12, 0x34, 0x56, 0x78, 0x90, 0xab, 0xcd, 0xef, 0x12, 0x34, 0x56, 0x78, 0x90, 0xab, 0xcd, 0xef}
	longOwner := "user1234-5678-90ab-cdef-1234567890ab"
	shortOwner := "usr"

	data, total := processFilterData(nil, false, true)
	if data != nil || total != 0 {
		t.Fatalf("processFilterData(nil) = (%v, %d), want (nil, 0)", data, total)
	}

	tests := []struct {
		name       string
		isVerbose  bool
		isLocal    bool
		filter     models.MesheryFilter
		wantHeader []string
		wantRow    []string
	}{
		{
			name:       "local non-verbose handles nil id and timestamps",
			isVerbose:  false,
			isLocal:    true,
			filter:     models.MesheryFilter{Name: "my-filter.wasm"},
			wantHeader: []string{"FILTER ID", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"N/A", "my-filter", "N/A", "N/A"},
		},
		{
			name:       "local verbose handles nil id and timestamps",
			isVerbose:  true,
			isLocal:    true,
			filter:     models.MesheryFilter{Name: "my-filter.wasm"},
			wantHeader: []string{"FILTER ID", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"N/A", "my-filter", "N/A", "N/A"},
		},
		{
			name:       "remote non-verbose handles nil id, owner, and timestamps",
			isVerbose:  false,
			isLocal:    false,
			filter:     models.MesheryFilter{Name: "remote-filter.wasm"},
			wantHeader: []string{"FILTER ID", "OWNER", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"N/A", "null", "remote-filter", "N/A", "N/A"},
		},
		{
			name:       "remote non-verbose handles short owner without slice panic",
			isVerbose:  false,
			isLocal:    false,
			filter:     models.MesheryFilter{ID: &filterID, Owner: &shortOwner, Name: "short-owner.wasm", CreatedAt: &ts, UpdatedAt: &ts},
			wantHeader: []string{"FILTER ID", "OWNER", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"12345678", "usr", "short-owner", "01-02-2025", "01-02-2025"},
		},
		{
			name:       "remote non-verbose truncates id, owner, and timestamp",
			isVerbose:  false,
			isLocal:    false,
			filter:     models.MesheryFilter{ID: &filterID, Owner: &longOwner, Name: "short-filter.wasm", CreatedAt: &ts, UpdatedAt: &ts},
			wantHeader: []string{"FILTER ID", "OWNER", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"12345678", "user1234", "short-filter", "01-02-2025", "01-02-2025"},
		},
		{
			name:       "remote verbose formats full owner and timestamp",
			isVerbose:  true,
			isLocal:    false,
			filter:     models.MesheryFilter{ID: &filterID, Owner: &longOwner, Name: "full-filter.wasm", CreatedAt: &ts, UpdatedAt: &ts},
			wantHeader: []string{"FILTER ID", "OWNER", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"12345678-90ab-cdef-1234-567890abcdef", longOwner, "full-filter", "01-02-2025 03:04:05", "01-02-2025 03:04:05"},
		},
		{
			name:       "a dot that is not a file suffix stays in the filter name",
			isVerbose:  true,
			isLocal:    true,
			filter:     models.MesheryFilter{ID: &filterID, Name: "app.v2", CreatedAt: &ts, UpdatedAt: &ts},
			wantHeader: []string{"FILTER ID", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"12345678-90ab-cdef-1234-567890abcdef", "app.v2", "01-02-2025 03:04:05", "01-02-2025 03:04:05"},
		},
		{
			name:       "a .wasm suffix is removed from the filter name",
			isVerbose:  true,
			isLocal:    true,
			filter:     models.MesheryFilter{ID: &filterID, Name: "rate-limit.wasm", CreatedAt: &ts, UpdatedAt: &ts},
			wantHeader: []string{"FILTER ID", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"12345678-90ab-cdef-1234-567890abcdef", "rate-limit", "01-02-2025 03:04:05", "01-02-2025 03:04:05"},
		},
		{
			name:       "an upper-case .WASM suffix is removed too",
			isVerbose:  true,
			isLocal:    true,
			filter:     models.MesheryFilter{ID: &filterID, Name: "Rate-Limit.WASM", CreatedAt: &ts, UpdatedAt: &ts},
			wantHeader: []string{"FILTER ID", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"12345678-90ab-cdef-1234-567890abcdef", "Rate-Limit", "01-02-2025 03:04:05", "01-02-2025 03:04:05"},
		},
		{
			name:       "local verbose keeps full id and timestamp",
			isVerbose:  true,
			isLocal:    true,
			filter:     models.MesheryFilter{ID: &filterID, Name: "full-local.wasm", CreatedAt: &ts, UpdatedAt: &ts},
			wantHeader: []string{"FILTER ID", "NAME", "CREATED", "UPDATED"},
			wantRow:    []string{"12345678-90ab-cdef-1234-567890abcdef", "full-local", "01-02-2025 03:04:05", "01-02-2025 03:04:05"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotHeader := filterHeader(tt.isLocal)
			gotData, gotTotal := processFilterData(&models.FiltersAPIResponse{
				Filters:    []models.MesheryFilter{tt.filter},
				TotalCount: 5,
			}, tt.isVerbose, tt.isLocal)
			if !reflect.DeepEqual(gotHeader, tt.wantHeader) {
				t.Errorf("gotHeader = %#v, want %#v", gotHeader, tt.wantHeader)
			}
			if !reflect.DeepEqual(gotData, [][]string{tt.wantRow}) {
				t.Errorf("gotData = %#v, want %#v", gotData, [][]string{tt.wantRow})
			}
			if gotTotal != 5 {
				t.Errorf("gotTotal = %d, want 5", gotTotal)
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
