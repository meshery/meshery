package design

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/pkg/errors"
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
			Args:             []string{"apply", "-f", filepath.Join(fixturesDir, "sampleDesign.golden"), "--contexts", "all"},
			ExpectedResponse: "apply.output.golden",
			URLs: append(clustersURLs(testContext.BaseURL),
				utils.MockURL{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/import",
					Response:     "apply.designSave.response.golden",
					ResponseCode: 200,
				},
				utils.MockURL{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy?" + clustersQuery,
					Response:     "apply.designDeploy.response.golden",
					ResponseCode: 200,
				},
			),
			Token:       filepath.Join(fixturesDir, "token.golden"),
			ExpectError: false,
		},
		{
			Name:             "given valid file when design apply with --skip-save then design is applied without saving",
			Args:             []string{"apply", "-f", filepath.Join(fixturesDir, "sampleDesign.golden"), "--skip-save", "--contexts", "all"},
			ExpectedResponse: "apply.output.golden",
			URLs: append(clustersURLs(testContext.BaseURL),
				utils.MockURL{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy?" + clustersQuery,
					Response:     "apply.designDeploy.response.golden",
					ResponseCode: 200,
				},
			),
			Token:       filepath.Join(fixturesDir, "token.golden"),
			ExpectError: false,
		},
		{
			Name:             "given invalid file path when design apply then error is thrown",
			Args:             []string{"apply", "-f", invalidFilePath, "--contexts", "all"},
			ExpectedResponse: "",
			URLs:             clustersURLs(testContext.BaseURL),
			Token:            filepath.Join(fixturesDir, "token.golden"),
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFileRead(errors.Errorf(errInvalidPathMsg, invalidFilePath)),
		},
		{
			Name:             "given invalid server response when design apply then error is thrown",
			Args:             []string{"apply", "-f", filepath.Join(fixturesDir, "sampleDesign.golden"), "--contexts", "all"},
			ExpectedResponse: "",
			URLs: append(clustersURLs(testContext.BaseURL),
				utils.MockURL{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/import",
					Response:     "apply.invalidJSON.response.golden",
					ResponseCode: 200,
				},
			),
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
			Args:             []string{"apply", "Istio", "Service", "Mesh", "--contexts", "all"},
			ExpectedResponse: "apply.output.golden",
			URLs: append(clustersURLs(testContext.BaseURL),
				utils.MockURL{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=Istio+Service+Mesh",
					Response:     "list.design.local.api.response.golden",
					ResponseCode: 200,
				},
				utils.MockURL{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy?" + clustersQuery,
					Response:     "apply.designDeploy.response.golden",
					ResponseCode: 200,
				},
			),
			Token:       filepath.Join(fixturesDir, "token.golden"),
			ExpectError: false,
		},
		{
			Name:             "given quoted multi-word design name when design apply then design is applied",
			Args:             []string{"apply", "Istio Service Mesh", "--contexts", "all"},
			ExpectedResponse: "apply.output.golden",
			URLs: append(clustersURLs(testContext.BaseURL),
				utils.MockURL{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=Istio+Service+Mesh",
					Response:     "list.design.local.api.response.golden",
					ResponseCode: 200,
				},
				utils.MockURL{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy?" + clustersQuery,
					Response:     "apply.designDeploy.response.golden",
					ResponseCode: 200,
				},
			),
			Token:       filepath.Join(fixturesDir, "token.golden"),
			ExpectError: false,
		},
		{
			Name:             "given a design name when the lookup returns an empty list then design not found error is returned",
			Args:             []string{"apply", "missing-design", "--contexts", "all"},
			ExpectedResponse: "",
			URLs: append(clustersURLs(testContext.BaseURL),
				utils.MockURL{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=missing-design",
					Response:     "pattern.empty.response.golden",
					ResponseCode: 200,
				},
			),
			Token:          filepath.Join(fixturesDir, "token.golden"),
			ExpectError:    true,
			IsOutputGolden: false,
			ExpectedError:  ErrDesignNotFound("missing-design"),
		},
		{
			Name:             "given a design name with special characters when design apply then the search query is URL-encoded",
			Args:             []string{"apply", "a+b&c", "--contexts", "all"},
			ExpectedResponse: "",
			URLs: append(clustersURLs(testContext.BaseURL),
				utils.MockURL{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=a%2Bb%26c",
					Response:     "pattern.empty.response.golden",
					ResponseCode: 200,
				},
			),
			Token:          filepath.Join(fixturesDir, "token.golden"),
			ExpectError:    true,
			IsOutputGolden: false,
			ExpectedError:  ErrDesignNotFound("a+b&c"),
		},
		{
			// A server, proxy or provider can answer 200 with the JSON value null (what
			// json.Marshal writes for a nil slice). It must read like an empty list.
			Name:             "given a design name when the lookup returns null then design not found error is returned",
			Args:             []string{"apply", "missing-design", "--contexts", "all"},
			ExpectedResponse: "",
			URLs: append(clustersURLs(testContext.BaseURL),
				utils.MockURL{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=missing-design",
					Response:     "pattern.null.response.golden",
					ResponseCode: 200,
				},
			),
			Token:          filepath.Join(fixturesDir, "token.golden"),
			ExpectError:    true,
			IsOutputGolden: false,
			ExpectedError:  ErrDesignNotFound("missing-design"),
		},
	}

	// Run tests
	utils.RunMesheryctlMultiURLTests(t, update, DesignCmd, tests, currDir, "design", resetVariables)
}

type applyTestSpinner struct {
	started bool
	active  bool
	stops   int
}

func (s *applyTestSpinner) Start() {
	s.started = true
	s.active = true
}

func (s *applyTestSpinner) Stop() {
	s.stops++
	s.active = false
}

func TestApplyCmdDeploymentError(t *testing.T) {
	spinner := &applyTestSpinner{}
	originalRunE := applyCmd.RunE
	t.Cleanup(func() { applyCmd.RunE = originalRunE })
	applyCmd.RunE = runApply(func(string) applySpinner { return spinner })

	testContext := utils.NewTestHelper(t)
	fixturesDir := "fixtures"
	tests := []utils.MesheryMultiURLCommamdTest{
		{
			Name: "given a deployment returns HTTP 500 when design apply then a status error is returned",
			Args: []string{"apply", "-f", filepath.Join(fixturesDir, "sampleDesign.golden"), "--skip-save", "--contexts", "all"},
			URLs: append(clustersURLs(testContext.BaseURL),
				utils.MockURL{
					Method:       http.MethodPost,
					URL:          testContext.BaseURL + "/api/pattern/deploy?" + clustersQuery,
					Response:     "apply.designDeploy.error.golden",
					ResponseCode: http.StatusInternalServerError,
				},
			),
			Token:         filepath.Join(fixturesDir, "token.golden"),
			ExpectError:   true,
			ExpectedError: utils.ErrMesheryServerInternalError(errors.New("deployment failed\n")),
		},
	}

	utils.RunMesheryctlMultiURLTests(t, update, DesignCmd, tests, ".", "design", resetVariables)
	if !spinner.started || spinner.active || spinner.stops != 1 {
		t.Errorf("deployment spinner after HTTP 500: started=%t, active=%t, stops=%d, want started and stopped exactly once", spinner.started, spinner.active, spinner.stops)
	}
}
