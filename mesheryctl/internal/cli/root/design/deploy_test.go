package design

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var invalidDesignSourceType = "invalid-source"

func TestDeployCmd(t *testing.T) {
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
			Name:             "given valid file and source type when design deploy then design is deployed",
			Args:             []string{"deploy", "-f", filepath.Join(fixturesDir, "sampleDesign.golden"), "-s", "Kubernetes Manifest"},
			ExpectedResponse: "deploy.output.golden",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern/types",
					Response:     "view.designTypes.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/Kubernetes%20Manifest",
					Response:     "deploy.applicationSave.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/import",
					Response:     "apply.designSave.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy",
					Response:     "deploy.designdeploy.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: false,
		},
		{
			Name:             "given valid file and --skip-save when design deploy then design is deployed without being saved",
			Args:             []string{"deploy", "-f", filepath.Join(fixturesDir, "sampleDesign.golden"), "--skip-save", "-s", "Kubernetes Manifest"},
			ExpectedResponse: "deploy.output.golden",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern/types",
					Response:     "view.designTypes.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern",
					Response:     "apply.designSave.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy",
					Response:     "deploy.designdeploy.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/import",
					Response:     "apply.designSave.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: false,
		},
		{
			Name:             "given invalid source type when design deploy then throw error",
			Args:             []string{"deploy", "-f", filepath.Join(fixturesDir, "sampleDesign.golden"), "-s", invalidDesignSourceType},
			ExpectedResponse: "",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern/types",
					Response:     "view.designTypes.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError:    true,
			IsOutputGolden: false,
			ExpectedError:  utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --source-type '%s': valid values are helm chart, docker compose, kubernetes manifest", invalidDesignSourceType)),
		},
		{
			Name:             "given non-existent design name when design deploy then throw error",
			Args:             []string{"deploy", "nonexistent-design"},
			ExpectedResponse: "",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern/types",
					Response:     "view.designTypes.response.golden",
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
	}

	// Run tests
	utils.RunMesheryctlMultiURLTests(t, update, DesignCmd, tests, currDir, "design", resetVariables)
}

func Test_designDeploy_FlagValidation(t *testing.T) {
	tests := []struct {
		name       string
		run        func(t *testing.T) error
		want       error
		wantSubstr string
	}{
		{
			name: "given no file and no design name when design deploy then ErrDeployDesign is returned",
			run: func(t *testing.T) error {
				previous := designDeployFlags.File
				designDeployFlags.File = ""
				t.Cleanup(func() { designDeployFlags.File = previous })

				return deployDesignCmd.Args(deployDesignCmd, nil)
			},
			want: ErrDeployDesign(),
		},
		{
			name: "given whitespace-only file flag when design deploy then ErrDeployDesign is returned",
			run: func(t *testing.T) error {
				previous := designDeployFlags.File
				designDeployFlags.File = "   "
				t.Cleanup(func() { designDeployFlags.File = previous })

				return deployDesignCmd.Args(deployDesignCmd, nil)
			},
			want: ErrDeployDesign(),
		},
		{
			name: "given whitespace-only design name when design deploy then ErrInvalidArgument is returned",
			run: func(t *testing.T) error {
				previous := designDeployFlags.File
				designDeployFlags.File = ""
				t.Cleanup(func() { designDeployFlags.File = previous })

				return deployDesignCmd.Args(deployDesignCmd, []string{"   "})
			},
			wantSubstr: "design name cannot be empty",
		},
		{
			name: "given both design name and --file flag when design deploy then ErrInvalidArgument is returned",
			run: func(t *testing.T) error {
				previous := designDeployFlags.File
				designDeployFlags.File = "sampleDesign.yaml"
				t.Cleanup(func() { designDeployFlags.File = previous })

				return deployDesignCmd.Args(deployDesignCmd, []string{"my-design"})
			},
			wantSubstr: "cannot specify both a design name and the --file flag",
		},
		{
			name: "given valid file with surrounding whitespace when design deploy then whitespace is trimmed and succeeds",
			run: func(t *testing.T) error {
				previous := designDeployFlags.File
				designDeployFlags.File = "  sampleDesign.yaml  "
				t.Cleanup(func() { designDeployFlags.File = previous })

				err := deployDesignCmd.Args(deployDesignCmd, nil)
				if err != nil {
					return err
				}
				if designDeployFlags.File != "sampleDesign.yaml" {
					return fmt.Errorf("expected trimmed file 'sampleDesign.yaml', got %q", designDeployFlags.File)
				}
				return nil
			},
			want: nil,
		},
		{
			name: "given valid design name when design deploy then succeeds",
			run: func(t *testing.T) error {
				previous := designDeployFlags.File
				designDeployFlags.File = ""
				t.Cleanup(func() { designDeployFlags.File = previous })

				return deployDesignCmd.Args(deployDesignCmd, []string{"my-design"})
			},
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_ = utils.SetupMeshkitLoggerTesting(t, false)

			err := tt.run(t)
			if tt.want == nil && tt.wantSubstr == "" {
				if err != nil {
					t.Fatalf("expected nil error, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			if tt.wantSubstr != "" {
				assert.Contains(t, err.Error(), tt.wantSubstr)
				return
			}
			if err.Error() != tt.want.Error() {
				t.Fatalf("error mismatch\n got: %v\nwant: %v", err, tt.want)
			}
		})
	}
}

func TestReadPatternFromFileRemoteURLs(t *testing.T) {
	utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	const samplePatternYAML = "name: sample-design\nschemaVersion: designs.meshery.io/v1beta1\nversion: 0.0.1\ncomponents: []\nrelationships: []\n"

	t.Run("reads valid pattern from generic HTTPS URL", func(t *testing.T) {
		const genericURL = "https://example.com/designs/sample.yaml"
		httpmock.Reset()
		httpmock.RegisterResponder("GET", genericURL, httpmock.NewStringResponder(http.StatusOK, samplePatternYAML))

		pf, err := readPatternFromFile(genericURL)
		require.NoError(t, err)
		require.NotNil(t, pf)
		assert.Equal(t, "sample-design", pf.Name)
	})

	t.Run("reads valid pattern from GitHub URL", func(t *testing.T) {
		const githubURL = "https://github.com/meshery/meshery/blob/master/samples/test.yaml"
		const rawURL = "https://raw.githubusercontent.com/meshery/meshery/master/samples/test.yaml"
		httpmock.Reset()
		httpmock.RegisterResponder("GET", rawURL, httpmock.NewStringResponder(http.StatusOK, samplePatternYAML))

		pf, err := readPatternFromFile(githubURL)
		require.NoError(t, err)
		require.NotNil(t, pf)
		assert.Equal(t, "sample-design", pf.Name)
	})

	t.Run("returns ErrResponseStatus on HTTP 404", func(t *testing.T) {
		const missingURL = "https://example.com/designs/missing.yaml"
		httpmock.Reset()
		httpmock.RegisterResponder("GET", missingURL, httpmock.NewStringResponder(http.StatusNotFound, "not found"))

		_, err := readPatternFromFile(missingURL)
		utils.AssertMeshkitErrorsEqual(t, err, utils.ErrResponseStatus(http.StatusNotFound))
	})

	t.Run("rejects unsupported URL scheme", func(t *testing.T) {
		_, err := readPatternFromFile("ftp://example.com/design.yaml")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported URL scheme")
	})
}

func TestDeploySkipSaveWithRemoteURL(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer func() {
		designDeployFlags = cmdDesignDeployFlags{}
	}()
	defer utils.ResetCommandFlags(DesignCmd, t)
	utils.TokenFlag = utils.GetToken(t)

	const genericURL = "https://example.com/designs/sample.yaml"
	const samplePatternYAML = "name: sample-design\nschemaVersion: designs.meshery.io/v1beta1\nversion: 0.0.1\ncomponents: []\nrelationships: []\n"

	var getCalled, deployCalled bool
	var deployedPatternFile string

	httpmock.Reset()
	httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/pattern/types",
		httpmock.NewStringResponder(http.StatusOK, `[{"design_type":"Kubernetes Manifest"}]`))
	httpmock.RegisterResponder("GET", genericURL, func(req *http.Request) (*http.Response, error) {
		getCalled = true
		return httpmock.NewStringResponse(http.StatusOK, samplePatternYAML), nil
	})
	httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern/deploy",
		func(req *http.Request) (*http.Response, error) {
			deployCalled = true
			if req.Body != nil {
				defer func() { _ = req.Body.Close() }()
				bodyBytes, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				var payload struct {
					PatternFile string `json:"patternFile"`
				}
				require.NoError(t, json.Unmarshal(bodyBytes, &payload))
				deployedPatternFile = payload.PatternFile
			}
			return httpmock.NewStringResponse(http.StatusOK, `{"message":"deployed"}`), nil
		},
	)

	DesignCmd.SetArgs([]string{"deploy", "--skip-save", "-f", genericURL})
	err := DesignCmd.Execute()
	require.NoError(t, err)
	assert.True(t, getCalled, "expected GET request to fetch remote design")
	assert.True(t, deployCalled, "expected POST request to /api/pattern/deploy")
	assert.Contains(t, deployedPatternFile, "sample-design")
}

func TestDeployCmdTrailingSlashRemoteURL(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer func() {
		designDeployFlags = cmdDesignDeployFlags{}
	}()
	defer utils.ResetCommandFlags(DesignCmd, t)
	utils.TokenFlag = utils.GetToken(t)

	const trailingSlashURL = "https://example.com/designs/latest/"
	const samplePatternYAML = "name: sample-design\nschemaVersion: designs.meshery.io/v1beta1\nversion: 0.0.1\ncomponents: []\nrelationships: []\n"

	httpmock.Reset()
	httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/pattern/types",
		httpmock.NewStringResponder(http.StatusOK, `[{"design_type":"Kubernetes Manifest"}]`))
	httpmock.RegisterResponder("GET", trailingSlashURL,
		httpmock.NewStringResponder(http.StatusOK, samplePatternYAML))
	httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern/deploy",
		httpmock.NewStringResponder(http.StatusOK, `{"message":"deployed"}`))

	DesignCmd.SetArgs([]string{"deploy", "--skip-save", "-f", trailingSlashURL})
	err := DesignCmd.Execute()
	require.NoError(t, err)
}

func TestDeployCmdPreRunEValidation(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer func() {
		designDeployFlags = cmdDesignDeployFlags{}
	}()
	defer utils.ResetCommandFlags(DesignCmd, t)
	utils.TokenFlag = utils.GetToken(t)

	httpmock.Reset()
	httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/pattern/types",
		httpmock.NewStringResponder(http.StatusOK, `[{"design_type":"Kubernetes Manifest"}]`))

	t.Run("accepts remote URL ending in slash", func(t *testing.T) {
		designDeployFlags = cmdDesignDeployFlags{
			File: "https://example.com/designs/latest/",
		}
		err := deployDesignCmd.PreRunE(deployDesignCmd, nil)
		require.NoError(t, err)
	})

	t.Run("rejects missing local file path", func(t *testing.T) {
		designDeployFlags = cmdDesignDeployFlags{
			File: filepath.Join(t.TempDir(), "does-not-exist.yaml"),
		}
		err := deployDesignCmd.PreRunE(deployDesignCmd, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "does-not-exist.yaml")
	})
}
