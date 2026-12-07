package design

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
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
	validationErrorResponse, err := os.ReadFile(filepath.Join(fixturesDir, "deploy.validationError.response.golden"))
	if err != nil {
		t.Fatalf("failed to read validation response fixture: %v", err)
	}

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
					URL:          testContext.BaseURL + "/api/pattern/deploy?verify=true",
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
					URL:          testContext.BaseURL + "/api/pattern/deploy?verify=true",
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
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=Istio%20Service%20Mesh",
					Response:     "list.design.local.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy?verify=true",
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
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=Istio Service Mesh",
					Response:     "list.design.local.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy?verify=true",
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
		{
			Name:             "given valid file when design apply uses --skip-validation then design is applied",
			Args:             []string{"apply", "-f", filepath.Join(fixturesDir, "sampleDesign.golden"), "--skip-validation"},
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
				// Override the responder from the default cases to catch an unexpected query.
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy?verify=true",
					Response:     "apply.designDeploy.response.golden",
					ResponseCode: 400,
				},
			},
			Token:       filepath.Join(fixturesDir, "token.golden"),
			ExpectError: false,
		},
		{
			Name: "reports a deployment HTTP 500 when validation is requested",
			Args: []string{"apply", "-f", filepath.Join(fixturesDir, "sampleDesign.golden"), "--skip-save"},
			URLs: []utils.MockURL{
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy?verify=true",
					Response:     "deploy.validationError.response.golden",
					ResponseCode: 500,
				},
			},
			ExpectError:   true,
			ExpectedError: ErrDesignValidationFailed(errors.New(validationErrorDetail)),
		},
		{
			Name: "reports a deployment HTTP 500 with --skip-validation",
			Args: []string{"apply", "-f", filepath.Join(fixturesDir, "sampleDesign.golden"), "--skip-save", "--skip-validation"},
			URLs: []utils.MockURL{
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy",
					Response:     "deploy.validationError.response.golden",
					ResponseCode: 500,
				},
			},
			ExpectError:   true,
			ExpectedError: utils.ErrMesheryServerInternalError(errors.New(string(validationErrorResponse))),
		},
	}

	// Run tests
	utils.RunMesheryctlMultiURLTests(t, update, DesignCmd, tests, currDir, "design", resetVariables)
}

func TestDesignDeployRequestErrorRemediation(t *testing.T) {
	err := designDeployRequestError(utils.ErrMesheryServerInternalError(errors.New("invalid spec.replicas")), false)
	remedy := meshkiterrors.GetRemedy(err)
	if !strings.Contains(remedy, "--skip-validation") {
		t.Errorf("expected remediation to mention --skip-validation, got %q", remedy)
	}
	if !strings.Contains(remedy, "mesheryctl system logs") {
		t.Errorf("expected remediation to mention mesheryctl system logs for server-side failures, got %q", remedy)
	}
}

func TestDesignDeployRequestErrorSurfacesServerDetail(t *testing.T) {
	// Body shape written by server/models/httputil.WriteMeshkitError for
	// server/handlers.ErrPatternDeploy: the actionable detail is carried in
	// longDescription, while error and probableCause describe the wrapper.
	body := `{"error":"Unable to deploy the selected design \"SampleApp\"","code":"meshery-server-1073","severity":"ALERT","probableCause":["Connection Error: There was an error connecting to the selected target platform (i.e. Kubernetes cluster(s))."],"suggestedRemediation":["Verify that the Kubernetes connection status is 'Connected' or try uploading a new kubeconfig."],"longDescription":["` + validationErrorDetail + `"]}`

	err := designDeployRequestError(utils.ErrMesheryServerInternalError(errors.New(body)), false)

	if code := meshkiterrors.GetCode(err); code != ErrDesignValidationFailedCode {
		t.Errorf("expected error code %s, got %s", ErrDesignValidationFailedCode, code)
	}
	if desc := meshkiterrors.GetLDescription(err); desc != validationErrorDetail {
		t.Errorf("expected the server's long description %q, got %q", validationErrorDetail, desc)
	}
	if remedy := meshkiterrors.GetRemedy(err); !strings.Contains(remedy, "Verify that the Kubernetes connection status is 'Connected'") {
		t.Errorf("expected the server's suggested remediation in %q", remedy)
	}
}
