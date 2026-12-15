package design

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/pkg/errors"
)

func TestDesignView(t *testing.T) {
	// create a test helper
	testContext := utils.NewTestHelper(t)

	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	// test scenarios for fetching data
	tests := []utils.MesheryMultiURLCommamdTest{
		{
			Name:             "given name provided when design view then design is displayed",
			Args:             []string{"view", "desgin"},
			ExpectedResponse: "view.design.output.golden",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&pagesize=10000",
					Response:     "view.design.api.response.golden",
					ResponseCode: 200,
				},
				{
					// GetID paginates: the page-0 fixture reports
					// totalCount 318 with 10 items, so a second page is
					// requested. The empty page lets the lookup conclude.
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&pagesize=10000&page=1",
					Response:     "pattern.empty.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=desgin",
					Response:     "view.design.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: false,
		},
		{
			Name:             "given id provided when design view then design is displayed",
			Args:             []string{"view", "3817ec9a-1d83-4f6f-9154-0fd4408ba9f0"},
			ExpectedResponse: "view.design.output.golden",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&pagesize=10000",
					Response:     "view.design.api.response.golden",
					ResponseCode: 200,
				},
				{
					// GetID paginates: the page-0 fixture reports
					// totalCount 318 with 10 items, so a second page is
					// requested. The empty page lets the lookup conclude.
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&pagesize=10000&page=1",
					Response:     "pattern.empty.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern/3817ec9a-1d83-4f6f-9154-0fd4408ba9f0",
					Response:     "view.design.by.id.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: false,
		},
		{
			Name:             "given no name or ID specified when design view then error is thrown",
			Args:             []string{"view"},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    ErrDesignNameOrIDNotSpecified(),
		},
		{
			Name:             "given unexpected extra argument when design view then error is thrown",
			Args:             []string{"view", "desgin", "unexpected-arg"},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    expectedUnexpectedViewArgs([]string{"unexpected-arg"}),
		},
		{
			Name:             "given multiple unexpected extra arguments when design view then all names are reported",
			Args:             []string{"view", "desgin", "extra-arg1", "extra-arg2"},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    expectedUnexpectedViewArgs([]string{"extra-arg1", "extra-arg2"}),
		},
		{
			Name:             "given design name and --all when design view then mutually exclusive arguments are rejected",
			Args:             []string{"view", "desgin", "--all"},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(errors.New("--all flag cannot be used when [design-name|design-id] is specified")),
		},
		{
			Name:             "given whitespace design name and --all when design view then --all conflict is rejected",
			Args:             []string{"view", "   ", "--all"},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(errors.New("--all flag cannot be used when [design-name|design-id] is specified")),
		},
		{
			Name:             "given whitespace design name and no --all when design view then name is required",
			Args:             []string{"view", "   "},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    ErrDesignNameOrIDNotSpecified(),
		},
		{
			Name:             "given nonexistent design provided when design view then error is thrown",
			Args:             []string{"view", "nonexistent-design"},
			ExpectedResponse: "",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&pagesize=10000",
					Response:     "view.design.api.response.golden",
					ResponseCode: 200,
				},
				{
					// GetID paginates: the page-0 fixture reports
					// totalCount 318 with 10 items, so a second page is
					// requested. The empty page lets the lookup conclude.
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&pagesize=10000&page=1",
					Response:     "pattern.empty.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=nonexistent-design",
					Response:     "pattern.empty.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError:    true,
			IsOutputGolden: false,
			ExpectedError:  ErrDesignNotFound("nonexistent-design"),
		},
		{
			Name:             "given invalid output format when design view then error is returned",
			Args:             []string{"view", "desgin", "--output-format", "invalid"},
			ExpectedResponse: "",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&pagesize=10000",
					Response:     "view.design.api.response.golden",
					ResponseCode: 200,
				},
				{
					// GetID paginates: the page-0 fixture reports
					// totalCount 318 with 10 items, so a second page is
					// requested. The empty page lets the lookup conclude.
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&pagesize=10000&page=1",
					Response:     "pattern.empty.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=desgin",
					Response:     "view.design.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError:    true,
			IsOutputGolden: false,
			ExpectedError:  display.ErrUnsupportedFormat("invalid"),
		},
	}

	// Run tests
	utils.RunMesheryctlMultiURLTests(t, update, DesignCmd, tests, currDir, "design", resetVariables)
}

func TestFetchNextDesignPage(t *testing.T) {
	tests := []struct {
		name       string
		collected  int
		totalCount int
		pageLen    int
		want       bool
	}{
		{name: "given more designs than the first page returned when --all then another page is requested", collected: 2, totalCount: 3, pageLen: 2, want: true},
		{name: "given all designs collected when --all then no further page is requested", collected: 3, totalCount: 3, pageLen: 1, want: false},
		{name: "given an empty page when --all then pagination stops", collected: 2, totalCount: 3, pageLen: 0, want: false},
		{name: "given no totalCount when --all then pagination stops after the first page", collected: 2, totalCount: 0, pageLen: 2, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fetchNextDesignPage(tt.collected, tt.totalCount, tt.pageLen); got != tt.want {
				t.Fatalf("fetchNextDesignPage(%d, %d, %d) = %v, want %v", tt.collected, tt.totalCount, tt.pageLen, got, tt.want)
			}
		})
	}
}

func TestDesignViewAll(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)

	httpmock.Activate()
	defer httpmock.DeactivateAndReset()

	pageURL := func(page int) string {
		return fmt.Sprintf("%s/api/pattern?pagesize=10000&populate=pattern_file&page=%d", testContext.BaseURL, page)
	}
	design := func(id, name string) string {
		return fmt.Sprintf(`{"id":%q,"name":%q,"patternFile":"name: MesheryGeneratedPatternFile\n"}`, id, name)
	}
	page := func(page, total int, designs ...string) string {
		return fmt.Sprintf(`{"page":%d,"pageSize":2,"totalCount":%d,"patterns":[%s]}`, page, total, strings.Join(designs, ","))
	}

	design1 := design("design-1-id", "design-1")
	design2 := design("design-2-id", "design-2")
	design3 := design("design-3-id", "design-3")

	tests := []struct {
		name    string
		first   string
		second  string
		want    []string
		wantErr bool
	}{
		{
			// The server caps the page size, so page 0 reports totalCount 3 but
			// returns two designs. Page 1 repeats design-2, which offset paging
			// can do when a design is updated mid-scan, and adds design-3.
			name:   "given more designs than one page holds when design view --all then every design is displayed once",
			first:  page(0, 3, design1, design2),
			second: page(1, 3, design2, design3),
			want:   []string{"design-1", "design-2", "design-3"},
		},
		{
			name:    "given an empty page before the reported total when design view --all then the short list is reported as an error",
			first:   page(0, 3, design1, design2),
			second:  page(1, 3),
			wantErr: true,
		},
		{
			name:    "given a last page short of the reported total when design view --all then the short list is reported as an error",
			first:   page(0, 4, design1, design2),
			second:  page(1, 4, design3),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer resetVariables()
			defer utils.ResetCommandFlags(DesignCmd, t)
			utils.TokenFlag = utils.GetToken(t)
			httpmock.Reset()
			httpmock.RegisterResponder("GET", pageURL(0), httpmock.NewStringResponder(200, tt.first))
			httpmock.RegisterResponder("GET", pageURL(1), httpmock.NewStringResponder(200, tt.second))
			httpmock.RegisterResponder("GET", pageURL(2), httpmock.NewStringResponder(200, page(2, 0)))

			buf := utils.SetupMeshkitLoggerTesting(t, false)
			DesignCmd.SetArgs([]string{"view", "--all"})
			DesignCmd.SetOut(buf)
			err := DesignCmd.Execute()

			if tt.wantErr {
				if err == nil {
					t.Fatalf("design view --all returned no error for a short list, output was:\n%s", buf.String())
				}
				if !strings.Contains(err.Error(), "incomplete design list") {
					t.Fatalf("design view --all returned %v, want an incomplete-list error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("design view --all returned an unexpected error: %v", err)
			}

			out := buf.String()
			for _, name := range tt.want {
				if got := strings.Count(out, "name: "+name+"\n"); got != 1 {
					t.Fatalf("expected %s exactly once in the output, found %d:\n%s", name, got, out)
				}
			}
			if got := strings.Count(out, "name: design-"); got != len(tt.want) {
				t.Fatalf("expected %d designs in the output, found %d:\n%s", len(tt.want), got, out)
			}

			calls := httpmock.GetCallCountInfo()
			for p := 0; p < 2; p++ {
				if got := calls["GET "+pageURL(p)]; got != 1 {
					t.Fatalf("expected exactly one request for page %d, got %d", p, got)
				}
			}
		})
	}
}
