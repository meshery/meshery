package perf

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	perfprofile "github.com/meshery/schemas/models/v1beta3/performance_profile"
	"github.com/stretchr/testify/assert"
)

var update = flag.Bool("update", false, "update golden files")

func TestProfileCmd(t *testing.T) {
	testContext := utils.NewTestHelper(t)

	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	testToken := filepath.Join(currDir, "fixtures", "auth.json")
	profileURL := testContext.BaseURL + "/api/performance/profiles"

	listTests := []utils.MesheryMultiURLCommamdTest{
		{
			Name: "given no argument when profile then display profiles",
			Args: []string{"profile"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.list.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "profile.list.output.golden",
			ExpectError:      false,
		},
		{
			Name: "given pagesize 10 when profile then display profiles",
			Args: []string{"profile", "--pagesize", "10"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL + "?pagesize=10&page=0", Response: "profile.list.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "profile.list.output.golden",
			ExpectError:      false,
		},
		{
			Name: "given argument istio when profile then display istio profiles",
			Args: []string{"profile", "istio"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.searchIstio.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "profile.searchIstio.output.golden",
			ExpectError:      false,
		},
		{
			Name: "given argument test 3 when profile then display test 3 profiles",
			Args: []string{"profile", "test", "3"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.searchTest3.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "profile.searchTest3.output.golden",
			ExpectError:      false,
		},
		{
			Name: "given json output flag when profile then display profiles in json format",
			Args: []string{"profile", "-o", "json"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.list.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "profile.json.output.golden",
			ExpectError:      false,
		},
		{
			Name: "given yaml output flag when profile then display profiles in yaml format",
			Args: []string{"profile", "-o", "yaml"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.list.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "profile.yaml.output.golden",
			ExpectError:      false,
		},
	}

	loggerTests := []utils.MesheryMultiURLCommamdTest{
		{
			Name: "given no profiles found when profile then display no profiles message",
			Args: []string{"profile", "--view"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.empty.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "profile.noProfiles.output.golden",
			ExpectError:      false,
		},
		{
			Name:             "given page 0 when profile then throw invalid flag error",
			Args:             []string{"profile", "--page", "0"},
			URLs:             []utils.MockURL{},
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("invalid value for --page '0'")),
		},
		{
			Name:             "given pagesize 0 when profile then throw invalid flag error",
			Args:             []string{"profile", "--pagesize", "0"},
			URLs:             []utils.MockURL{},
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("invalid value for --pagesize '0'")),
		},
		{
			Name:             "given negative pagesize when profile then throw invalid flag error",
			Args:             []string{"profile", "--pagesize", "-1"},
			URLs:             []utils.MockURL{},
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("invalid value for --pagesize '-1'")),
		},
		{
			Name:             "given pagesize 0 with shorthand flag when profile then throw invalid flag error",
			Args:             []string{"profile", "-s", "0"},
			URLs:             []utils.MockURL{},
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("invalid value for --pagesize '0'")),
		},
		{
			Name: "given invalid output format when profile then throw error",
			Args: []string{"profile", "-o", "invalid"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.list.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    display.ErrInvalidOutputFormat("invalid"),
		},
		{
			Name: "given invalid API response when profile then throw error",
			Args: []string{"profile"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.invalidJSON.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError: func() error {
				cmdUsed = "profile"

				// Replicate the exact JSON unmarshal error by decoding the way
				// fetchPerformanceProfiles does: into a pointer to the schema
				// type. encoding/json names the struct in its message, so a
				// value target drifts from what the command prints. Body matches
				// the camelCase wire form in the
				// `profile.invalidJSON.response.golden` fixture.
				var response *perfprofile.PerformanceProfilePage
				innerErr := json.Unmarshal([]byte(`{"pageSize": "25"}`), &response)

				return ErrFailUnmarshal(innerErr)
			}(),
		},
		{
			Name: "given server error 400 when profile then throw error",
			Args: []string{"profile"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.error.response.golden", ResponseCode: 400},
			},
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError: func() error {
				cmdUsed = "profile"

				body := ""
				return utils.ErrFailReqStatus(400, body)
			}(),
		},
		{
			Name:             "given invalid authentication token when profile then throw error",
			Args:             []string{"profile"},
			ExpectedResponse: "",
			Token:            testToken + "invalid-path",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError: func() error {
				tokenPath := testToken + "invalid-path"
				innerErr := fmt.Errorf("%s does not exist", tokenPath)
				return utils.ErrAttachAuthToken(innerErr)
			}(),
		},
	}

	// Run tests in list format
	utils.RunMesheryctlMultipleURLsListTests(t, update, PerfCmd, listTests, currDir, "perf", resetVariables)

	// Run tests in logger format
	utils.RunMesheryctlMultiURLTests(t, update, PerfCmd, loggerTests, currDir, "perf", resetVariables)
}

// TestFormatAdditionalOptions verifies that formatAdditionalOptions handles JSON strings,
// non-string maps, plain text, and nil values safely without panicking.
func TestFormatAdditionalOptions(t *testing.T) {
	tests := []struct {
		name     string
		input    interface{}
		expected string
		hasErr   bool
	}{
		{
			name:     "valid JSON string",
			input:    `{"duration":"30s"}`,
			expected: "{\n  \"duration\": \"30s\"\n}",
			hasErr:   false,
		},
		{
			name:     "map object prevents panic",
			input:    map[string]interface{}{"duration": "30s"},
			expected: "{\n  \"duration\": \"30s\"\n}",
			hasErr:   false,
		},
		{
			name:     "plain string",
			input:    "threads=2",
			expected: "threads=2",
			hasErr:   false,
		},
		{
			name:     "nil input",
			input:    nil,
			expected: "",
			hasErr:   false,
		},
		{
			name:     "empty string",
			input:    "",
			expected: "",
			hasErr:   false,
		},
		{
			name:     "unmarshalable value returns error",
			input:    make(chan int),
			expected: "",
			hasErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := formatAdditionalOptions(tt.input)
			if tt.hasErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, tt.expected, result)
			}
		})
	}
}

// TestProfileSearchEncoding pins that `perf profile` and `perf result` send the
// profile name to the server as exactly one, intact search value: reserved
// characters must not inject parameters (&), truncate the query (#) or make the
// URL unparseable (%), and unquoted words are joined with a plain space.
func TestProfileSearchEncoding(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantSearch string
	}{
		{"profile with reserved characters", []string{"profile", "a&b#c%"}, "a&b#c%"},
		{"profile with injected parameter", []string{"profile", "a&page=99"}, "a&page=99"},
		{"profile with unquoted words", []string{"profile", "my", "profile"}, "my profile"},
		{"result with reserved characters", []string{"result", "a&b#c%"}, "a&b#c%"},
		{"result with quoted space", []string{"result", "my profile"}, "my profile"},
	}

	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	testToken := filepath.Join(filepath.Dir(filename), "fixtures", "auth.json")

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			resetVariables()
			t.Cleanup(resetVariables)

			var queries []url.Values
			httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/performance/profiles",
				func(req *http.Request) (*http.Response, error) {
					queries = append(queries, req.URL.Query())
					return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
				})

			// No profile matches, so `perf result` fails with ErrNoProfileFound;
			// only the request it made is under test.
			PerfCmd.SetArgs(append(tt.args, "--token", testToken))
			_ = PerfCmd.Execute()

			if len(queries) != 1 {
				t.Fatalf("expected 1 request, got %d", len(queries))
			}
			q := queries[0]
			if got := q["search"]; len(got) != 1 || got[0] != tt.wantSearch {
				t.Errorf("search = %q, want [%q]", got, tt.wantSearch)
			}
			if got := q["page"]; len(got) != 1 || got[0] != "0" {
				t.Errorf("page = %q, want [\"0\"]", got)
			}
		})
	}
}
