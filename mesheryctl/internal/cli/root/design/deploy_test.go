package design

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/patterns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
			Name:             "given valid file when design deploy then design is deployed",
			Args:             []string{"deploy", "-f", filepath.Join(fixturesDir, "sampleDesign.golden")},
			ExpectedResponse: "deploy.output.golden",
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
					Response:     "deploy.designdeploy.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: false,
		},
		{
			Name:             "given valid file when design deploy uses --skip-validation then design is deployed",
			Args:             []string{"deploy", "-f", filepath.Join(fixturesDir, "sampleDesign.golden"), "--skip-validation"},
			ExpectedResponse: "deploy.output.golden",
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
					Response:     "deploy.designdeploy.response.golden",
					ResponseCode: 200,
				},
				// Override the responder from the default cases to catch an unexpected query.
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy?verify=true",
					Response:     "deploy.designdeploy.response.golden",
					ResponseCode: 400,
				},
			},
			ExpectError: false,
		},
		{
			Name:             "given valid file and --skip-save when design deploy then design is deployed without being saved",
			Args:             []string{"deploy", "-f", filepath.Join(fixturesDir, "sampleDesign.golden"), "--skip-save"},
			ExpectedResponse: "deploy.output.golden",
			URLs: []utils.MockURL{
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/deploy?verify=true",
					Response:     "deploy.designdeploy.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: false,
		},
		{
			Name:             "given non-existent design name when design deploy then throw error",
			Args:             []string{"deploy", "nonexistent-design"},
			ExpectedResponse: "",
			URLs: []utils.MockURL{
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
			Name:             "given malformed pattern file when design deploy by name then throw parse error",
			Args:             []string{"deploy", "malformed-design"},
			ExpectedResponse: "",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=malformed-design",
					Response:     "deploy.invalidPattern.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError:    true,
			IsOutputGolden: false,
			// Keep this malformed input in sync with deploy.invalidPattern.response.golden.
			ExpectedError: func() error {
				_, err := patterns.GetPatternFormat("{\n  invalid: [yaml")
				return ErrParseDesignFile(err)
			}(),
		},
		{
			Name:             "given malformed imported pattern file when design deploy then throw parse error",
			Args:             []string{"deploy", "-f", filepath.Join(fixturesDir, "sampleDesign.golden")},
			ExpectedResponse: "",
			URLs: []utils.MockURL{
				{
					Method:       "POST",
					URL:          testContext.BaseURL + "/api/pattern/import",
					Response:     "deploy.invalidImport.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError:    true,
			IsOutputGolden: false,
			// Keep this malformed input in sync with deploy.invalidImport.response.golden.
			ExpectedError: func() error {
				_, err := patterns.GetPatternFormat("{\n  invalid: [yaml")
				return ErrParseDesignFile(err)
			}(),
		},
	}

	// Run tests
	utils.RunMesheryctlMultiURLTests(t, update, DesignCmd, tests, currDir, "design", resetVariables)

	// Multiple-patterns lookup branch: user selects index 1 whose patternFile is malformed.
	t.Run("given multiple patterns with malformed selected pattern when design deploy by name then throw parse error", func(t *testing.T) {
		stdinR, stdinW, err := os.Pipe()
		assert.NoError(t, err)
		origStdin := os.Stdin
		os.Stdin = stdinR
		t.Cleanup(func() { os.Stdin = origStdin })

		_, err = stdinW.WriteString("1\n")
		assert.NoError(t, err)
		assert.NoError(t, stdinW.Close())

		multiTests := []utils.MesheryMultiURLCommamdTest{
			{
				Name:             "multiple patterns with malformed selected pattern",
				Args:             []string{"deploy", "malformed-multi-design"},
				ExpectedResponse: "",
				URLs: []utils.MockURL{
					{
						Method:       "GET",
						URL:          testContext.BaseURL + "/api/pattern?populate=pattern_file&search=malformed-multi-design",
						Response:     "deploy.invalidMultiPattern.response.golden",
						ResponseCode: 200,
					},
				},
				ExpectError:    true,
				IsOutputGolden: false,
				// Keep this malformed input in sync with deploy.invalidMultiPattern.response.golden.
				ExpectedError: func() error {
					_, err := patterns.GetPatternFormat("{\n  invalid: [yaml")
					return ErrParseDesignFile(err)
				}(),
			},
		}

		utils.RunMesheryctlMultiURLTests(t, update, DesignCmd, multiTests, currDir, "design", resetVariables)
	})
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

func TestDeployCmdPreRunEValidation(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok, "not able to get current working directory")
	localFile := filepath.Join(filepath.Dir(filename), "fixtures", "sampleDesign.golden")

	tests := []struct {
		name         string
		file         string
		expectError  bool
		wantCode     string
		wantContains string
	}{
		{
			name:        "valid http URL passes PreRunE validation",
			file:        "http://example.com/designs/sample.yaml",
			expectError: false,
		},
		{
			name:        "valid https URL passes PreRunE validation",
			file:        "https://example.com/designs/sample.yaml",
			expectError: false,
		},
		{
			name:        "valid https URL ending with trailing slash passes PreRunE validation",
			file:        "https://example.com/designs/current/",
			expectError: false,
		},
		{
			name:        "existing local file passes PreRunE validation",
			file:        localFile,
			expectError: false,
		},
		{
			name:         "missing local file fails PreRunE file existence check",
			file:         invalidFilePath,
			expectError:  true,
			wantCode:     utils.ErrFlagsInvalidCode,
			wantContains: invalidFilePath,
		},
		{
			name:         "ftp URL is rejected in PreRunE validation",
			file:         "ftp://example.com/designs/sample.yaml",
			expectError:  true,
			wantCode:     utils.ErrFlagsInvalidCode,
			wantContains: "unsupported URL scheme",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			prev := designDeployFlags
			designDeployFlags = cmdDesignDeployFlags{File: tt.file}
			t.Cleanup(func() { designDeployFlags = prev })

			err := deployDesignCmd.PreRunE(deployDesignCmd, nil)
			if !tt.expectError {
				assert.NoError(t, err)
				return
			}

			require.Error(t, err)
			assert.Equal(t, tt.wantCode, meshkiterrors.GetCode(err))
			if tt.wantContains != "" {
				assert.Contains(t, err.Error(), tt.wantContains)
			}
		})
	}
}

func TestReadPatternFromFileRemoteURLs(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok, "not able to get current working directory")
	localFile := filepath.Join(filepath.Dir(filename), "fixtures", "sampleDesign.golden")
	designBytes, err := os.ReadFile(localFile)
	require.NoError(t, err)
	designContent := string(designBytes)

	t.Run("reads local design file", func(t *testing.T) {
		pf, err := readPatternFromFile(localFile)
		require.NoError(t, err)
		assert.Equal(t, "SampleApp", pf.Name)
	})

	t.Run("returns ErrFileRead for missing local file", func(t *testing.T) {
		_, err := readPatternFromFile(invalidFilePath)
		require.Error(t, err)
		assert.Equal(t, utils.ErrFileReadCode, meshkiterrors.GetCode(err))
	})

	t.Run("reads design from HTTP URL", func(t *testing.T) {
		httpmock.Activate()
		t.Cleanup(httpmock.DeactivateAndReset)

		httpURL := "http://example.com/designs/sample.yaml"
		httpmock.RegisterResponder("GET", httpURL, httpmock.NewStringResponder(http.StatusOK, designContent))

		pf, err := readPatternFromFile(httpURL)
		require.NoError(t, err)
		assert.Equal(t, "SampleApp", pf.Name)
	})

	t.Run("reads design from HTTPS URL", func(t *testing.T) {
		httpmock.Activate()
		t.Cleanup(httpmock.DeactivateAndReset)

		httpsURL := "https://example.com/designs/current/"
		httpmock.RegisterResponder("GET", httpsURL, httpmock.NewStringResponder(http.StatusOK, designContent))

		pf, err := readPatternFromFile(httpsURL)
		require.NoError(t, err)
		assert.Equal(t, "SampleApp", pf.Name)
	})

	t.Run("reads design from GitHub blob URL", func(t *testing.T) {
		httpmock.Activate()
		t.Cleanup(httpmock.DeactivateAndReset)

		httpmock.RegisterResponder("GET", githubRawURL, httpmock.NewStringResponder(http.StatusOK, designContent))

		pf, err := readPatternFromFile(githubBlobURL)
		require.NoError(t, err)
		assert.Equal(t, "SampleApp", pf.Name)
	})

	t.Run("returns response status error on HTTP 404", func(t *testing.T) {
		httpmock.Activate()
		t.Cleanup(httpmock.DeactivateAndReset)

		notFoundURL := "https://example.com/designs/missing.yaml"
		httpmock.RegisterResponder("GET", notFoundURL, httpmock.NewStringResponder(http.StatusNotFound, "404 Not Found"))

		_, err := readPatternFromFile(notFoundURL)
		require.Error(t, err)
		assert.Equal(t, utils.ErrResponseStatusCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "404")
	})

	t.Run("rejects unsupported FTP URL scheme", func(t *testing.T) {
		_, err := readPatternFromFile("ftp://example.com/designs/sample.yaml")
		require.Error(t, err)
		assert.Equal(t, ErrInvalidDesignFileCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "unsupported URL scheme")
	})
}

func TestDeployRemoteURLs(t *testing.T) {
	designBytes := sampleDesign(t)
	designContent := string(designBytes)

	t.Run("deploys remote HTTP URL with --skip-save without calling import", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		defer utils.StopMockery(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		remoteURL := "http://example.com/designs/sample.yaml"
		var getCalled, importCalled, deployCalled bool
		var deployPayload struct {
			PatternFile string `json:"patternFile"`
		}

		httpmock.RegisterResponder("GET", remoteURL, func(req *http.Request) (*http.Response, error) {
			getCalled = true
			return httpmock.NewStringResponse(http.StatusOK, designContent), nil
		})
		httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern/import", func(req *http.Request) (*http.Response, error) {
			importCalled = true
			return httpmock.NewStringResponse(http.StatusOK, `[]`), nil
		})
		httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern/deploy?verify=true", func(req *http.Request) (*http.Response, error) {
			deployCalled = true
			bodyBytes, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(bodyBytes, &deployPayload))
			return httpmock.NewStringResponse(http.StatusOK, "deployed application myapp"), nil
		})

		DesignCmd.SetArgs([]string{"deploy", "--skip-save", "-f", remoteURL})
		err := DesignCmd.Execute()
		require.NoError(t, err)
		assert.True(t, getCalled, "expected GET request to fetch remote HTTP URL")
		assert.False(t, importCalled, "did not expect /api/pattern/import call when --skip-save is set")
		assert.True(t, deployCalled, "expected POST /api/pattern/deploy?verify=true call")
		assert.Contains(t, deployPayload.PatternFile, "name: SampleApp")
	})

	t.Run("deploys remote HTTPS URL with --skip-save", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		defer utils.StopMockery(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		remoteURL := "https://example.com/designs/current/"
		var getCalled, deployCalled bool
		var deployPayload struct {
			PatternFile string `json:"patternFile"`
		}

		httpmock.RegisterResponder("GET", remoteURL, func(req *http.Request) (*http.Response, error) {
			getCalled = true
			return httpmock.NewStringResponse(http.StatusOK, designContent), nil
		})
		httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern/deploy?verify=true", func(req *http.Request) (*http.Response, error) {
			deployCalled = true
			bodyBytes, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(bodyBytes, &deployPayload))
			return httpmock.NewStringResponse(http.StatusOK, "deployed application myapp"), nil
		})

		DesignCmd.SetArgs([]string{"deploy", "--skip-save", "-f", remoteURL})
		err := DesignCmd.Execute()
		require.NoError(t, err)
		assert.True(t, getCalled, "expected GET request to fetch remote HTTPS URL")
		assert.True(t, deployCalled, "expected POST /api/pattern/deploy?verify=true call")
		assert.Contains(t, deployPayload.PatternFile, "name: SampleApp")
	})

	t.Run("deploys remote HTTPS URL without --skip-save via import then deploy", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		defer utils.StopMockery(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		remoteURL := "https://example.com/designs/sample.yaml"
		var importCalled, deployCalled bool
		var importBody map[string]any

		httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern/import", func(req *http.Request) (*http.Response, error) {
			importCalled = true
			bodyBytes, err := io.ReadAll(req.Body)
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(bodyBytes, &importBody))
			respJSON, err := json.Marshal([]map[string]any{
				{
					"id":           "3817ec9a-1d83-4f6f-9154-0fd4408ba9f0",
					"name":         "sample.yaml",
					"pattern_file": designContent,
				},
			})
			require.NoError(t, err)
			return httpmock.NewStringResponse(http.StatusOK, string(respJSON)), nil
		})
		httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern/deploy?verify=true", func(req *http.Request) (*http.Response, error) {
			deployCalled = true
			return httpmock.NewStringResponse(http.StatusOK, "deployed application myapp"), nil
		})

		DesignCmd.SetArgs([]string{"deploy", "-f", remoteURL})
		err := DesignCmd.Execute()
		require.NoError(t, err)
		assert.True(t, importCalled, "expected POST /api/pattern/import for remote URL without --skip-save")
		assert.True(t, deployCalled, "expected POST /api/pattern/deploy?verify=true")
		assert.Equal(t, remoteURL, importBody["url"])
	})

	t.Run("returns 404 error when remote URL with --skip-save responds 404", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		defer utils.StopMockery(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		notFoundURL := "https://example.com/designs/not-found.yaml"
		var deployCalled bool

		httpmock.RegisterResponder("GET", notFoundURL, httpmock.NewStringResponder(http.StatusNotFound, "404 Not Found"))
		httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern/deploy?verify=true", func(req *http.Request) (*http.Response, error) {
			deployCalled = true
			return httpmock.NewStringResponse(http.StatusOK, "{}"), nil
		})

		DesignCmd.SetArgs([]string{"deploy", "--skip-save", "-f", notFoundURL})
		err := DesignCmd.Execute()
		require.Error(t, err)
		assert.Equal(t, utils.ErrResponseStatusCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "404")
		assert.False(t, deployCalled, "deploy endpoint must not be called when remote fetch fails with 404")
	})

	t.Run("rejects FTP URL in design deploy --skip-save", func(t *testing.T) {
		_ = utils.InitTestEnvironment(t)
		defer utils.StopMockery(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		DesignCmd.SetArgs([]string{"deploy", "--skip-save", "-f", "ftp://example.com/designs/sample.yaml"})
		err := DesignCmd.Execute()
		require.Error(t, err)
		assert.Equal(t, utils.ErrFlagsInvalidCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "unsupported URL scheme")
	})

	t.Run("rejects missing local file in design deploy --skip-save", func(t *testing.T) {
		_ = utils.InitTestEnvironment(t)
		defer utils.StopMockery(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		DesignCmd.SetArgs([]string{"deploy", "--skip-save", "-f", invalidFilePath})
		err := DesignCmd.Execute()
		require.Error(t, err)
		assert.Equal(t, utils.ErrFlagsInvalidCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), invalidFilePath)
	})
}
