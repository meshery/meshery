package design

import (
	"path/filepath"
	"runtime"
	"testing"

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
		{
			Name:             "given --all when design view then every design from every page is displayed once",
			Args:             []string{"view", "--all"},
			ExpectedResponse: "view.all.output.golden",
			URLs: []utils.MockURL{
				{
					// The server caps the page size, so the fixture reports
					// totalCount 3 with two designs on page 0 and the third on
					// page 1.
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?pagesize=10000&populate=pattern_file&page=0",
					Response:     "view.all.page0.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?pagesize=10000&populate=pattern_file&page=1",
					Response:     "view.all.page1.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: false,
		},
		{
			Name:             "given a design repeated on the next page when design view --all then it is displayed once",
			Args:             []string{"view", "--all"},
			ExpectedResponse: "view.all.deduped.output.golden",
			URLs: []utils.MockURL{
				{
					// Offset paging shifts when a design is updated mid-scan, so
					// page 1 repeats design-2 and adds design-3.
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?pagesize=10000&populate=pattern_file&page=0",
					Response:     "view.all.dup.page0.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?pagesize=10000&populate=pattern_file&page=1",
					Response:     "view.all.dup.page1.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: false,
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
