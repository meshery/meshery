package perf

import (
	"bytes"
	"encoding/json"
	"flag"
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
				// fetchPerformanceProfiles does: into a value of the schema
				// type. encoding/json's message depends on the target's shape:
				// from Go 1.27 a pointer target drops the struct name
				// ("Go struct field .pageSize"), so only the same target prints
				// what the command prints on every Go release. Body matches the
				// camelCase wire form in the `profile.invalidJSON.response.golden`
				// fixture.
				var response perfprofile.PerformanceProfilePage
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

func TestPerfErrorsNotDoubleLogged(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	t.Cleanup(func() { utils.StopMockery(t) })

	const profileID = "a947dff3-1415-4ca6-8922-e35b3232bd78"
	profileURL := testContext.BaseURL + "/api/performance/profiles"

	for _, tc := range []struct {
		name string
		url  string
		args []string
	}{
		{name: "perf profile", url: profileURL, args: []string{"profile"}},
		{name: "perf delete by name", url: profileURL, args: []string{"delete", "istio-test", "--yes"}},
		{name: "perf delete by uuid", url: profileURL + "/" + profileID, args: []string{"delete", profileID, "--yes"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			httpmock.Reset()
			httpmock.RegisterResponder(http.MethodGet, tc.url,
				httpmock.NewStringResponder(http.StatusInternalServerError, `{"error":"boom"}`))

			previousToken := utils.TokenFlag
			utils.TokenFlag = utils.GetToken(t)
			previousLog := utils.Log
			utils.SetupMeshkitLoggerTesting(t, false)
			var logErr bytes.Buffer
			utils.Log.UpdateErrorLogOutput(&logErr)
			t.Cleanup(func() {
				utils.Log.UpdateErrorLogOutput(os.Stderr)
				utils.Log = previousLog
				utils.ResetCommandFlags(PerfCmd, t)
				resetVariables()
				utils.TokenFlag = previousToken
			})

			var cobraErr bytes.Buffer
			prevErr := PerfCmd.ErrOrStderr()
			PerfCmd.SetErr(&cobraErr)
			t.Cleanup(func() { PerfCmd.SetErr(prevErr) })

			PerfCmd.SetArgs(tc.args)
			err := PerfCmd.Execute()
			assert.Equal(t, utils.ErrMesheryServerInternalErrorCode, meshkiterrors.GetCode(err))
			assert.Contains(t, cobraErr.String(), "Error: "+err.Error())
			assert.Equal(t, 1, strings.Count(cobraErr.String(), err.Error()), "expected Cobra stderr to render error once")
			assert.Empty(t, logErr.String(), "expected RunE not to log error before returning")
		})
	}
}
