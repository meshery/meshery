package design

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestViewDesignByNameReturnsDesignFile(t *testing.T) {
	ctx := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	utils.SetupMeshkitLoggerTesting(t, false)
	oldToken, oldFlags := utils.TokenFlag, designViewFlagsProvided
	t.Cleanup(func() { utils.TokenFlag, designViewFlagsProvided = oldToken, oldFlags })
	utils.TokenFlag = utils.GetToken(t)
	designViewFlagsProvided = designViewFlags{OutputFormat: "json"}

	content := string(sampleDesign(t))
	design := map[string]string{"name": "SampleApp", "patternFile": content, "id": "3817ec9a-1d83-4f6f-9154-0fd4408ba9f0"}
	page := map[string]any{"patterns": []any{design}, "totalCount": 1}
	base := ctx.BaseURL + "/api/pattern?populate=pattern_file&"
	for _, query := range []string{"pagesize=10000", "search=SampleApp"} {
		httpmock.RegisterResponder("GET", base+query, httpmock.NewJsonResponderOrPanic(http.StatusOK, page))
	}

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	require.NoError(t, viewCmd.RunE(cmd, []string{"SampleApp"}))
	var got map[string]any
	require.NoError(t, json.Unmarshal(out.Bytes(), &got))
	require.Equal(t, "SampleApp", got["name"])
	require.Equal(t, content, got["patternFile"])
}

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
			Name:             "given name provided when design view then the design with that name is displayed",
			Args:             []string{"view", "Untitled Design"},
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
					URL:          testContext.BaseURL + "/api/pattern?page=0&pagesize=10000&populate=pattern_file&search=Untitled+Design",
					Response:     "view.design.search.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: false,
		},
		{
			Name:             "given a unique ID prefix then the matching design is displayed",
			Args:             []string{"view", "3817ec9a"},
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
					URL:          testContext.BaseURL + "/api/pattern?page=0&pagesize=10000&populate=pattern_file&search=nonexistent-design",
					Response:     "pattern.empty.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError:    true,
			IsOutputGolden: false,
			ExpectedError:  ErrDesignNotFound("nonexistent-design"),
		},
		{
			Name:             "given a name that designs only contain when design view then error is thrown",
			Args:             []string{"view", "Untitled"},
			ExpectedResponse: "",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&pagesize=10000",
					Response:     "view.design.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&pagesize=10000&page=1",
					Response:     "pattern.empty.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?page=0&pagesize=10000&populate=pattern_file&search=Untitled",
					Response:     "view.design.search.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError:    true,
			IsOutputGolden: false,
			ExpectedError:  ErrDesignNotFound("Untitled"),
		},
		{
			Name:             "given invalid output format when design view then error is returned before any request",
			Args:             []string{"view", "Untitled Design", "--output-format", "invalid"},
			ExpectedResponse: "",
			// No responders: a request, or a prompt for one of several designs
			// with the name, would surface as a different error.
			URLs:           []utils.MockURL{},
			ExpectError:    true,
			IsOutputGolden: false,
			ExpectedError:  display.ErrUnsupportedFormat("invalid"),
		},
	}

	// Run tests
	utils.RunMesheryctlMultiURLTests(t, update, DesignCmd, tests, currDir, "design", resetVariables)
}

// TestDesignViewRejectsUnsupportedFormatBeforeAnyRequest pins the order: the
// output format is checked before the name lookup, the search and the prompt
// that several designs with one name would raise. The table above cannot pin
// it, because RunMesheryctlMultiURLTests leaves each case's responders
// registered for the next one, so an empty URL list does not prove that no
// request was served.
func TestDesignViewRejectsUnsupportedFormatBeforeAnyRequest(t *testing.T) {
	_ = utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer utils.ResetCommandFlags(DesignCmd, t)
	defer resetVariables()
	utils.TokenFlag = utils.GetToken(t)

	// Drop the responders and call counters left by earlier tests.
	httpmock.Reset()
	httpmock.RegisterNoResponder(httpmock.ConnectionFailure)

	DesignCmd.SetArgs([]string{"view", "Untitled Design", "--output-format", "invalid"})
	err := DesignCmd.Execute()
	if err == nil {
		t.Fatal("expected an error for --output-format invalid, got nil")
	}
	utils.AssertMeshkitErrorsEqual(t, err, display.ErrUnsupportedFormat("invalid"))
	if n := httpmock.GetTotalCallCount(); n != 0 {
		t.Fatalf("expected no requests before rejecting the output format, got %d", n)
	}
}

func TestDesignViewDirectID(t *testing.T) {
	const id = "3817ec9a-1d83-4f6f-9154-0fd4408ba9f0"
	const compactID = "3817ec9a1d834f6f91540fd4408ba9f0"
	endpoint := utils.NewTestHelper(t).BaseURL + "/api/pattern/" + id
	for _, tt := range []struct {
		name   string
		args   []string
		status int
	}{
		{"explicit", []string{"view", "--id", id}, http.StatusOK},
		{"positional", []string{"view", id}, http.StatusOK},
		{"explicit compact", []string{"view", "--id", compactID}, http.StatusOK},
		{"positional compact", []string{"view", compactID}, http.StatusOK},
		{"missing", []string{"view", id}, http.StatusNotFound},
		{"forbidden", []string{"view", "--id", id}, http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fixture := "view.design.by.id.api.response.golden"
			if tt.status != http.StatusOK {
				fixture = "delete.error.response.golden"
			}
			httpmock.RegisterNoResponder(httpmock.ConnectionFailure)
			out, err := utils.RunMesheryctlCommand(t, utils.MesheryCommandRun{
				Cmd:        DesignCmd,
				Args:       tt.args,
				CommandDir: utils.CallerDir(t),
				Mocks:      []utils.MockURL{{URL: endpoint, Response: fixture, ResponseCode: tt.status}},
			})
			if httpmock.GetTotalCallCount() != 1 || httpmock.GetCallCountInfo()["GET "+endpoint] != 1 {
				t.Fatalf("expected one GET by ID, got %v", httpmock.GetCallCountInfo())
			}
			if tt.status != http.StatusOK {
				if err == nil {
					t.Fatalf("expected an error for HTTP %d", tt.status)
				}
				return
			}
			if err != nil || !strings.Contains(out, id) {
				t.Fatalf("expected design %s, got %q, err = %v", id, out, err)
			}
		})
	}
}

func TestDesignViewDirectIDRejectsInvalidInput(t *testing.T) {
	const id = "3817ec9a-1d83-4f6f-9154-0fd4408ba9f0"
	const zeroID = "00000000-0000-0000-0000-000000000000"
	for _, tt := range []struct {
		args []string
		code string
	}{
		{[]string{"--id="}, utils.ErrInvalidUUIDCode},
		{[]string{"--id", zeroID}, utils.ErrInvalidUUIDCode},
		{[]string{zeroID}, utils.ErrInvalidUUIDCode},
		{[]string{"--id", strings.Repeat("0", 32)}, utils.ErrInvalidUUIDCode},
		{[]string{strings.Repeat("0", 32)}, utils.ErrInvalidUUIDCode},
		{[]string{"--id", "3817ec9a"}, utils.ErrInvalidUUIDCode},
		{[]string{"--id", strings.Repeat("x", 36)}, utils.ErrInvalidUUIDCode},
		{[]string{"--id", id, "--all"}, utils.ErrInvalidArgumentCode},
		{[]string{"--id", id, "my-app"}, utils.ErrInvalidArgumentCode},
	} {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			httpmock.RegisterNoResponder(httpmock.ConnectionFailure)
			_, err := utils.RunMesheryctlCommand(t, utils.MesheryCommandRun{
				Cmd:  DesignCmd,
				Args: append([]string{"view"}, tt.args...),
			})
			if err == nil || meshkiterrors.GetCode(err) != tt.code || httpmock.GetTotalCallCount() != 0 {
				t.Fatalf("want %s before any request, got %v, calls %v", tt.code, err, httpmock.GetCallCountInfo())
			}
		})
	}
}

func TestDesignViewAllPages(t *testing.T) {
	const endpoint = "/api/pattern?pagesize=10000&populate=pattern_file"
	for _, tt := range []struct {
		name, secondPage string
		wantErr          bool
	}{
		{"complete", "design.search.page1.response.golden", false},
		{"empty", "pattern.empty.response.golden", true},
		{"repeated", "design.search.page0.response.golden", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, err := utils.RunMesheryctlCommand(t, utils.MesheryCommandRun{
				Cmd:        DesignCmd,
				Args:       []string{"view", "--all", "-o", "json"},
				CommandDir: utils.CallerDir(t),
				Mocks: []utils.MockURL{
					{URL: endpoint, Response: "design.search.page0.response.golden"},
					{URL: endpoint + "&page=1", Response: tt.secondPage},
				},
			})
			if tt.wantErr {
				if err == nil || meshkiterrors.GetCode(err) != ErrDesignInvalidApiResponseCode || strings.Contains(out, "nginx-0") {
					t.Fatalf("incomplete export: err = %v, output length = %d", err, len(out))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var result struct{ Patterns []map[string]any }
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatal(err)
			}
			if len(result.Patterns) != 11 {
				t.Fatalf("got %d designs, want 11", len(result.Patterns))
			}
			if result.Patterns[0]["name"] != "nginx-0" || result.Patterns[10]["patternFile"] != "name: NginxExact\nservices: {}\n" {
				t.Fatal("expected designs in page order with their pattern files")
			}
		})
	}
}

func runDesignViewAll(t *testing.T, pages []string, lastCode int) (string, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "fixtures"), 0o755); err != nil {
		t.Fatal(err)
	}
	mocks := make([]utils.MockURL, 0, len(pages))
	for i, body := range pages {
		name := fmt.Sprintf("page%d.golden", i)
		if err := os.WriteFile(filepath.Join(dir, "fixtures", name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		mock := utils.MockURL{URL: "/api/pattern?pagesize=10000&populate=pattern_file", Response: name}
		if i > 0 {
			mock.URL += fmt.Sprintf("&page=%d", i)
		}
		if i == len(pages)-1 {
			mock.ResponseCode = lastCode
		}
		mocks = append(mocks, mock)
	}
	return utils.RunMesheryctlCommand(t, utils.MesheryCommandRun{
		Cmd:        DesignCmd,
		Args:       []string{"view", "--all", "-o", "json"},
		CommandDir: dir,
		Mocks:      mocks,
	})
}

func exportedDesigns(t *testing.T, pages []string) []map[string]any {
	t.Helper()
	out, err := runDesignViewAll(t, pages, http.StatusOK)
	if err != nil {
		t.Fatal(err)
	}
	var result struct{ Patterns []map[string]any }
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	return result.Patterns
}

func TestDesignViewAllCappedPages(t *testing.T) {
	for _, tt := range []struct{ total, pageSize int }{{3, 2}, {120, 2}, {10001, 100}} {
		t.Run(fmt.Sprintf("%d designs in pages of %d", tt.total, tt.pageSize), func(t *testing.T) {
			var pages []string
			for start := 0; start < tt.total; start += tt.pageSize {
				var rows []string
				for i := start; i < min(start+tt.pageSize, tt.total); i++ {
					rows = append(rows, fmt.Sprintf(`{"id":"id-%d","patternFile":"name: design-%d"}`, i, i))
				}
				pages = append(pages, fmt.Sprintf(`{"totalCount":%d,"patterns":[%s]}`, tt.total, strings.Join(rows, ",")))
			}
			designs := exportedDesigns(t, pages)
			if len(designs) != tt.total {
				t.Fatalf("got %d designs, want %d", len(designs), tt.total)
			}
			for i, design := range designs {
				if design["id"] != fmt.Sprintf("id-%d", i) || design["patternFile"] != fmt.Sprintf("name: design-%d", i) {
					t.Fatalf("unexpected design at position %d: %v", i, design)
				}
			}
		})
	}
}

func TestDesignViewAllGrowingTotal(t *testing.T) {
	designs := exportedDesigns(t, []string{
		`{"totalCount":3,"patterns":[{"id":"a"},{"id":"b","name":"old"}]}`,
		`{"totalCount":4,"patterns":[{"id":"b","name":"updated"},{"id":"c"}]}`,
		`{"totalCount":4,"patterns":[{"id":"d"}]}`,
	})
	if len(designs) != 4 || designs[1]["id"] != "b" || designs[1]["name"] != "updated" || designs[3]["id"] != "d" {
		t.Fatalf("unexpected designs after the total grew: %v", designs)
	}
}

func TestDesignViewAllNoDesigns(t *testing.T) {
	for _, patterns := range []string{"[]", "null"} {
		t.Run(patterns, func(t *testing.T) {
			designs := exportedDesigns(t, []string{`{"totalCount":0,"patterns":` + patterns + `}`})
			if len(designs) != 0 {
				t.Fatalf("got %d designs, want none", len(designs))
			}
		})
	}
}

func TestDesignViewAllRejectsIncompleteResponses(t *testing.T) {
	for _, tt := range []struct {
		name, wantErr string
		pages         []string
		lastCode      int
	}{
		{"total grows but last page is empty", "received 3 designs, but the server reported 4", []string{
			`{"totalCount":3,"patterns":[{"id":"exported-a"},{"id":"exported-b"}]}`,
			`{"totalCount":4,"patterns":[{"id":"exported-b"},{"id":"exported-c"}]}`,
			`{"totalCount":3,"patterns":[]}`,
		}, http.StatusOK},
		{"last page short of the reported total", "incomplete design list: received 3 designs, but the server reported 4", []string{
			`{"page":0,"pageSize":2,"totalCount":4,"patterns":[{"id":"exported-a"},{"id":"exported-b"}]}`,
			`{"page":1,"pageSize":2,"totalCount":4,"patterns":[{"id":"exported-c"}]}`,
			`{"page":2,"pageSize":2,"totalCount":0,"patterns":[]}`,
		}, http.StatusOK},
		{"missing next total", "totalCount", []string{
			`{"totalCount":2,"patterns":[{"id":"exported-a"}]}`,
			`{"patterns":[{"id":"exported-b"}]}`,
		}, http.StatusOK},
		{"missing total", "totalCount", []string{`{"page_size":2,"patterns":[{"id":"exported-a"},{"id":"exported-b"}]}`}, http.StatusOK},
		{"null designs with a total", "patterns", []string{`{"totalCount":3,"patterns":null}`}, http.StatusOK},
		{"repeated designs without IDs", "invalid design", []string{`{"totalCount":2,"patterns":[{"name":"exported-a"}]}`, `{"totalCount":2,"patterns":[{"name":"exported-a"}]}`}, http.StatusOK},
		{"repeated page", "received 1 designs, but the server reported 3", []string{`{"totalCount":3,"patterns":[{"id":"exported-a"}]}`, `{"totalCount":3,"patterns":[{"id":"exported-a"}]}`}, http.StatusOK},
		{"failed page", "", []string{`{"totalCount":2,"patterns":[{"id":"exported-a"}]}`, `{}`}, http.StatusInternalServerError},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, err := runDesignViewAll(t, tt.pages, tt.lastCode)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want one containing %q", err, tt.wantErr)
			}
			if strings.Contains(out, "exported-") {
				t.Fatalf("partial export written: %s", out)
			}
		})
	}
}
