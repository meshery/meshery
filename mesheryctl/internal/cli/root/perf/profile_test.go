package perf

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	perfprofile "github.com/meshery/schemas/models/v1beta3/performance_profile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
				{Method: "GET", URL: profileURL + "?page=0&pagesize=10", Response: "profile.list.response.golden", ResponseCode: 200},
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
			// Oracle: the table path hands the search term to the pagination helper,
			// which encodes it; only that exact query returns the test 3 profiles, and
			// a request without it falls back to an empty list.
			Name: "given a multi-word search when profile then send the encoded search query",
			Args: []string{"profile", "test", "3"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.empty.response.golden", ResponseCode: 200},
				{Method: "GET", URL: profileURL + "?page=0&pagesize=25&search=test+3", Response: "profile.searchTest3.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "profile.searchTest3.output.golden",
			ExpectError:      false,
		},
		{
			// Oracle: with no profiles the table path prints the pagination helper's
			// message, not the older "No Performance Profiles to display".
			Name: "given no profiles when profile then display that there are none",
			Args: []string{"profile"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.empty.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "profile.empty.output.golden",
			ExpectError:      false,
		},
		{
			// Oracle: more profiles exist than fit on the page, so the total (5) is
			// shown next to the first page only; the rest wait for a keypress.
			Name: "given more profiles than one page when profile then display the first page and the total",
			Args: []string{"profile", "--pagesize", "2"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL + "?page=0&pagesize=2", Response: "profile.page1.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "profile.page1.output.golden",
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
		{
			// Oracle: every endpoint and load generator of the profile is listed, not
			// only the first one of each.
			Name: "given a profile with several endpoints and load generators when profile view then show all of them",
			Args: []string{"profile", "--view"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.multiEndpoints.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "profile.multiEndpoints.output.golden",
			ExpectError:      false,
		},
		{
			Name: "given a profile with several load generators when profile then list all of them",
			Args: []string{"profile"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.multiEndpoints.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "profile.multiEndpoints.list.output.golden",
			ExpectError:      false,
		},
		{
			Name: "given no profiles when profile with json output then print an empty list",
			Args: []string{"profile", "-o", "json"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.empty.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "empty.json.output.golden",
			ExpectError:      false,
		},
		{
			Name: "given no profiles when profile with yaml output then print an empty list",
			Args: []string{"profile", "-o", "yaml"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.empty.response.golden", ResponseCode: 200},
			},
			ExpectedResponse: "empty.yaml.output.golden",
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
			// With no profiles an invalid -o must still be reported, not silently
			// swallowed by an early return.
			Name: "given no profiles and invalid output format when profile then throw error",
			Args: []string{"profile", "-o", "invalid"},
			URLs: []utils.MockURL{
				{Method: "GET", URL: profileURL, Response: "profile.empty.response.golden", ResponseCode: 200},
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
				// The page is decoded by api.Fetch, into a value of the schema type
				// like the other fetch helpers do. encoding/json's message depends on
				// the target's shape: from Go 1.27 a pointer target drops the struct
				// name ("Go struct field .pageSize"), so only the same target prints
				// what the command prints on every Go release. Body matches the
				// camelCase wire form in the `profile.invalidJSON.response.golden`
				// fixture.
				var response perfprofile.PerformanceProfilePage
				innerErr := json.Unmarshal([]byte(`{"pageSize": "25"}`), &response)

				return utils.ErrUnmarshal(innerErr)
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
			ExpectedError:    display.ErrPagination(utils.ErrFailReqStatus(400, ""), 1),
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

// TestProfilesToStringArraysJoinsLoadGenerators verifies that the list table
// shows every load generator of a profile, matching the details view.
func TestProfilesToStringArraysJoinsLoadGenerators(t *testing.T) {
	t.Parallel()

	data := profilesToStringArrays([]perfprofile.PerformanceProfile{
		{
			Name:           "multi-generator-profile",
			LoadGenerators: []string{"fortio", "wrk2"},
		},
	})

	assert.Len(t, data, 1)
	assert.Equal(t, "fortio, wrk2", data[0][3])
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

func TestJoinStrings(t *testing.T) {
	tests := []struct {
		name     string
		values   []string
		expected string
	}{
		{name: "nil", values: nil, expected: ""},
		{name: "empty", values: []string{}, expected: ""},
		{name: "blank entries", values: []string{"", ""}, expected: ""},
		{name: "whitespace entries", values: []string{" ", "\t"}, expected: ""},
		{name: "single", values: []string{"fortio"}, expected: "fortio"},
		{name: "single with blank", values: []string{"", "fortio"}, expected: "fortio"},
		{name: "multiple", values: []string{"https://a.example.com", "https://b.example.com"}, expected: "https://a.example.com, https://b.example.com"},
		{name: "multiple keeps order and skips blanks", values: []string{"fortio", " \t", "wrk2"}, expected: "fortio, wrk2"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, joinStrings(tt.values))
		})
	}
}

func TestNamedPerfProfileOutput(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok, "not able to get current working directory")
	origToken := utils.TokenFlag
	utils.TokenFlag = filepath.Join(filepath.Dir(filename), "fixtures", "auth.json")
	defer func() { utils.TokenFlag = origToken }()

	profileURL := testContext.BaseURL + "/api/performance/profiles"
	var (
		calls        int
		responseBody string
	)
	httpmock.RegisterResponderWithQuery(http.MethodGet, profileURL, "pagesize=25&page=0&search=my-profile",
		func(req *http.Request) (*http.Response, error) {
			calls++
			query := req.URL.Query()
			if query.Get("pagesize") != "25" || query.Get("page") != "0" || query.Get("search") != "my-profile" {
				t.Errorf("named profile requested %s", req.URL.RawQuery)
			}
			return httpmock.NewStringResponse(http.StatusOK, responseBody), nil
		})

	runNamedProfile := func(t *testing.T, body string, args []string) string {
		t.Helper()
		responseBody = body
		calls = 0

		resetVariables()
		defer resetVariables()

		readPipe, writePipe, err := os.Pipe()
		require.NoError(t, err)
		origStdout := os.Stdout
		os.Stdout = writePipe
		defer func() { os.Stdout = origStdout }()

		PerfCmd.SetArgs(args)
		runErr := PerfCmd.Execute()

		require.NoError(t, writePipe.Close())
		os.Stdout = origStdout
		output, err := io.ReadAll(readPipe)
		require.NoError(t, err)
		require.NoError(t, readPipe.Close())
		require.NoError(t, runErr)
		require.Equal(t, 1, calls)
		return string(output)
	}

	t.Run("view prints all non-blank values in order", func(t *testing.T) {
		output := runNamedProfile(t, `{
			"profiles":[{
				"id":"906f8876-33b5-4a97-906e-7a409d3b8ae9",
				"name":"my-profile",
				"endpoints":["https://a.example.com"," ", "https://b.example.com"],
				"loadGenerators":["fortio","", "wrk2"]
			}],
			"totalCount":1
		}`, []string{"profile", "my-profile", "--view"})

		assert.Contains(t, output, "Endpoints: https://a.example.com, https://b.example.com\n")
		assert.Contains(t, output, "Load Generators: fortio, wrk2\n")
	})

	t.Run("view prints empty fields for blank-only lists", func(t *testing.T) {
		output := runNamedProfile(t, `{
			"profiles":[{
				"id":"906f8876-33b5-4a97-906e-7a409d3b8ae9",
				"name":"my-profile",
				"endpoints":[""," ","\t"],
				"loadGenerators":[" ","\n",""]
			}],
			"totalCount":1
		}`, []string{"profile", "my-profile", "--view"})

		assert.Contains(t, output, "Endpoints: \n")
		assert.Contains(t, output, "Load Generators: \n")
	})

	t.Run("json preserves all entries", func(t *testing.T) {
		wantEndpoints := []string{"https://a.example.com", " ", "https://b.example.com", ""}
		wantLoadGenerators := []string{"fortio", "", "wrk2", " "}
		output := runNamedProfile(t, `{
			"profiles":[{
				"id":"906f8876-33b5-4a97-906e-7a409d3b8ae9",
				"name":"my-profile",
				"endpoints":["https://a.example.com"," ", "https://b.example.com",""],
				"loadGenerators":["fortio","","wrk2"," "]
			}],
			"totalCount":1
		}`, []string{"profile", "my-profile", "-o", "json"})

		var profiles []perfprofile.PerformanceProfile
		require.NoError(t, json.Unmarshal([]byte(output), &profiles))
		require.Len(t, profiles, 1)
		assert.Equal(t, wantEndpoints, []string(profiles[0].Endpoints))
		assert.Equal(t, wantLoadGenerators, []string(profiles[0].LoadGenerators))
	})
}
