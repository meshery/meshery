package design

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestApplyCmd verifies the output and errors of design apply for local files.
func TestApplyCmd(t *testing.T) {
	// create a test helper
	testContext := utils.NewTestHelper(t)

	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	fixturesDir := filepath.Join(currDir, "fixtures")

	// test scenrios for fetching data
	tests := []utils.MesheryMultiURLCommamdTest{
		{
			Name:             "given valid file when design apply then design is applied",
			Args:             []string{"apply", "-f", filepath.Join(fixturesDir, "sampleDesign.golden")},
			ExpectedResponse: "apply.output.golden",
			URLs: []utils.MockURL{
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/import",
					Response:     "apply.designSave.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy",
					Response:     "apply.designDeploy.response.golden",
					ResponseCode: 200,
				},
			},
			Token:       filepath.Join(fixturesDir, "token.golden"),
			ExpectError: false,
		},
		{
			Name:             "given valid file when design apply with --skip-save then design is applied without saving",
			Args:             []string{"apply", "-f", filepath.Join(fixturesDir, "sampleDesign.golden"), "--skip-save"},
			ExpectedResponse: "apply.output.golden",
			URLs: []utils.MockURL{
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy",
					Response:     "apply.designDeploy.response.golden",
					ResponseCode: 200,
				},
			},
			Token:       filepath.Join(fixturesDir, "token.golden"),
			ExpectError: false,
		},
		{
			Name:             "given invalid file path when design apply then error is thrown",
			Args:             []string{"apply", "-f", invalidFilePath},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			Token:            filepath.Join(fixturesDir, "token.golden"),
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFileRead(errors.Errorf(errInvalidPathMsg, invalidFilePath)),
		},
		{
			Name:             "given invalid server response when design apply then error is thrown",
			Args:             []string{"apply", "-f", filepath.Join(fixturesDir, "sampleDesign.golden")},
			ExpectedResponse: "",
			URLs: []utils.MockURL{
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/import",
					Response:     "apply.invalidJSON.response.golden",
					ResponseCode: 200,
				},
			},
			Token:          filepath.Join(fixturesDir, "token.golden"),
			ExpectError:    true,
			IsOutputGolden: false,
			ExpectedError: func() error {
				// Replicate the exact JSON unmarshal error
				var response []*pattern.MesheryPattern
				innerErr := json.Unmarshal([]byte(`{ "patterns": [ { "id": "123", "name": "incomplete-json"`), &response)

				return utils.ErrUnmarshal(innerErr)
			}(),
		},
		{
			Name:             "given no args and no file flag when design apply then validation error is returned",
			Args:             []string{"apply"},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("please provide a design name or specify a file using --file")),
		},
		{
			Name:             "given empty file flag when design apply then error is returned",
			Args:             []string{"apply", "-f", ""},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("file path cannot be empty")),
		},
		{
			Name:             "given both design name and file flag when design apply then error is returned",
			Args:             []string{"apply", "my-design", "-f", filepath.Join(fixturesDir, "sampleDesign.golden")},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("cannot specify both a design name and the --file flag")),
		},
		{
			Name:             "given empty design name when design apply then validation error is returned",
			Args:             []string{"apply", ""},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("please provide a design name or specify a file using --file")),
		},
		{
			Name:             "given whitespace design name when design apply then validation error is returned",
			Args:             []string{"apply", "   "},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("please provide a design name or specify a file using --file")),
		},
		{
			Name:             "given multi-word design name as separate arguments when design apply then design is applied",
			Args:             []string{"apply", "Istio", "Service", "Mesh"},
			ExpectedResponse: "apply.output.golden",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=Istio+Service+Mesh",
					Response:     "list.design.local.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy",
					Response:     "apply.designDeploy.response.golden",
					ResponseCode: 200,
				},
			},
			Token:       filepath.Join(fixturesDir, "token.golden"),
			ExpectError: false,
		},
		{
			Name:             "given quoted multi-word design name when design apply then design is applied",
			Args:             []string{"apply", "Istio Service Mesh"},
			ExpectedResponse: "apply.output.golden",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=Istio+Service+Mesh",
					Response:     "list.design.local.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy",
					Response:     "apply.designDeploy.response.golden",
					ResponseCode: 200,
				},
			},
			Token:       filepath.Join(fixturesDir, "token.golden"),
			ExpectError: false,
		},
		{
			Name:             "given a design name when the lookup returns an empty list then design not found error is returned",
			Args:             []string{"apply", "missing-design"},
			ExpectedResponse: "",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=missing-design",
					Response:     "pattern.empty.response.golden",
					ResponseCode: 200,
				},
			},
			Token:          filepath.Join(fixturesDir, "token.golden"),
			ExpectError:    true,
			IsOutputGolden: false,
			ExpectedError:  ErrDesignNotFound("missing-design"),
		},
		{
			// A server, proxy or provider can answer 200 with the JSON value null (what
			// json.Marshal writes for a nil slice). It must read like an empty list.
			Name:             "given a design name when the lookup returns null then design not found error is returned",
			Args:             []string{"apply", "missing-design"},
			ExpectedResponse: "",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=missing-design",
					Response:     "pattern.null.response.golden",
					ResponseCode: 200,
				},
			},
			Token:          filepath.Join(fixturesDir, "token.golden"),
			ExpectError:    true,
			IsOutputGolden: false,
			ExpectedError:  ErrDesignNotFound("missing-design"),
		},
	}

	// Run tests
	utils.RunMesheryctlMultiURLTests(t, update, DesignCmd, tests, currDir, "design", resetVariables)
}

func TestApplyCmdEncodesSearchTerm(t *testing.T) {
	t.Run("whitespace-only name is rejected without making a request", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		defer utils.StopMockery(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		var requestCount int
		httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/pattern",
			func(_ *http.Request) (*http.Response, error) {
				requestCount++
				return httpmock.NewStringResponse(http.StatusOK, `{"patterns":[]}`), nil
			})

		DesignCmd.SetArgs([]string{"apply", "   "})
		err := DesignCmd.Execute()
		require.Error(t, err)
		assert.Equal(t, 0, requestCount)
	})

	tests := []struct {
		name       string
		args       []string
		wantSearch string
	}{
		{name: "reserved characters", args: []string{"apply", "a&b#c%"}, wantSearch: "a&b#c%"},
		{name: "injected query param", args: []string{"apply", "a&page=99"}, wantSearch: "a&page=99"},
		{name: "trimmed quoted spaces", args: []string{"apply", "  my design  "}, wantSearch: "my design"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			defer resetVariables()
			defer utils.ResetCommandFlags(DesignCmd, t)
			utils.TokenFlag = utils.GetToken(t)

			var queries []url.Values
			httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/pattern",
				func(req *http.Request) (*http.Response, error) {
					queries = append(queries, req.URL.Query())
					return httpmock.NewStringResponse(http.StatusOK, `{"patterns":[]}`), nil
				})

			DesignCmd.SetArgs(tt.args)
			err := DesignCmd.Execute()
			require.Error(t, err)
			utils.AssertMeshkitErrorsEqual(t, err, ErrDesignNotFound(tt.wantSearch))

			require.Len(t, queries, 1)
			assert.Equal(t, []string{tt.wantSearch}, queries[0]["search"])
			assert.Equal(t, []string{"pattern_file"}, queries[0]["populate"])
		})
	}
}
