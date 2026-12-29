package design

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	serverutils "github.com/meshery/meshery/server/helpers/utils"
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
		name            string
		file            string
		expectError     bool
		wantCode        string
		wantContains    string
		wantNotContains []string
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
			name:        "valid uppercase HTTPS scheme passes PreRunE validation",
			file:        "HTTPS://example.com/design.yaml",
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
			name:        "scheme-only URL without hostname is rejected in PreRunE validation",
			file:        "https://",
			expectError: true,
			wantCode:    utils.ErrFlagsInvalidCode,
		},
		{
			name:            "ftp URL is rejected without echoing raw URL or credentials",
			file:            "ftp://user:secretpass@example.com/designs/sample.yaml?token=topsecret",
			expectError:     true,
			wantCode:        utils.ErrFlagsInvalidCode,
			wantContains:    `unsupported URL scheme "ftp"`,
			wantNotContains: []string{"user", "secretpass", "example.com", "topsecret", "ftp://"},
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
			for _, forbidden := range tt.wantNotContains {
				assert.NotContains(t, err.Error(), forbidden)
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

	t.Run("preserves escaped filename in GitHub blob URL", func(t *testing.T) {
		httpmock.Activate()
		t.Cleanup(httpmock.DeactivateAndReset)

		escapedBlob := "https://github.com/acme/designs/blob/main/design%23prod.yaml"
		escapedRaw := "https://raw.githubusercontent.com/acme/designs/main/design%23prod.yaml"
		httpmock.RegisterResponder("GET", escapedRaw, httpmock.NewStringResponder(http.StatusOK, designContent))

		pf, err := readPatternFromFile(escapedBlob)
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

	t.Run("deploys host-root URL without --skip-save using fallback design name", func(t *testing.T) {
		testContext := utils.InitTestEnvironment(t)
		defer utils.StopMockery(t)
		_ = utils.SetupMeshkitLoggerTesting(t, false)
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		remoteURL := "https://example.com/?design=sample"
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
					"name":         "design.yaml",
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
		assert.True(t, importCalled, "expected POST /api/pattern/import for host-root URL without --skip-save")
		assert.True(t, deployCalled, "expected POST /api/pattern/deploy?verify=true")
		assert.Equal(t, remoteURL, importBody["url"])
		assert.Equal(t, "design.yaml", importBody["name"])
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

func TestFetchDesignFileSecurityAndLimits(t *testing.T) {
	t.Run("blocks direct loopback and restricted destination URLs without dialing", func(t *testing.T) {
		var hit atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hit.Store(true)
			_, _ = w.Write([]byte("name: secret"))
		}))
		defer srv.Close()

		_, err := fetchDesignFile(srv.URL + "/design.yaml")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "restricted")
		assert.False(t, hit.Load(), "loopback server must not be contacted")

		for _, restrictedURL := range []string{
			"http://localhost:9081/design.yaml",
			"http://169.254.169.254/latest/meta-data/",
			"http://10.0.0.1/design.yaml",
			"http://[::1]/design.yaml",
		} {
			_, err := fetchDesignFile(restrictedURL)
			require.Error(t, err, "expected error for %s", restrictedURL)
			assert.Contains(t, err.Error(), "restricted")
		}
	})

	t.Run("blocks unsafe redirects on both generic and GitHub download paths", func(t *testing.T) {
		httpmock.Activate()
		t.Cleanup(httpmock.DeactivateAndReset)

		restrictedTargets := []string{
			"http://127.0.0.1/secret.yaml",
			"http://localhost:9081/secret.yaml",
			"http://169.254.169.254/latest/meta-data/",
			"http://10.0.0.1/internal.yaml",
			"http://[::1]/secret.yaml",
			"file:///etc/passwd",
		}

		for _, target := range restrictedTargets {
			httpmock.Reset()
			var targetHit atomic.Bool
			httpmock.RegisterResponder("GET", target, func(_ *http.Request) (*http.Response, error) {
				targetHit.Store(true)
				return httpmock.NewStringResponse(http.StatusOK, "leaked"), nil
			})

			// Generic download path redirect
			genericStart := "https://example.com/designs/redirect.yaml"
			httpmock.RegisterResponder("GET", genericStart, func(_ *http.Request) (*http.Response, error) {
				resp := httpmock.NewStringResponse(http.StatusFound, "")
				resp.Header.Set("Location", target)
				return resp, nil
			})

			_, err := fetchDesignFile(genericStart)
			require.Error(t, err, "generic redirect to %s must be blocked", target)
			assert.Contains(t, err.Error(), "redirect blocked")
			assert.False(t, targetHit.Load(), "redirect target %s must not be requested", target)

			// GitHub download path redirect
			httpmock.RegisterResponder("GET", githubRawURL, func(_ *http.Request) (*http.Response, error) {
				resp := httpmock.NewStringResponse(http.StatusFound, "")
				resp.Header.Set("Location", target)
				return resp, nil
			})

			_, err = fetchDesignFromGithub(githubBlobURL)
			require.Error(t, err, "github redirect to %s must be blocked", target)
			assert.Contains(t, err.Error(), "redirect blocked")
			assert.False(t, targetHit.Load(), "github redirect target %s must not be requested", target)
		}

		// Legitimate public HTTPS redirect remains allowed.
		httpmock.Reset()
		publicStart := "https://example.com/designs/old.yaml"
		publicTarget := "https://cdn.example.com/designs/new.yaml"
		httpmock.RegisterResponder("GET", publicStart, func(_ *http.Request) (*http.Response, error) {
			resp := httpmock.NewStringResponse(http.StatusFound, "")
			resp.Header.Set("Location", publicTarget)
			return resp, nil
		})
		httpmock.RegisterResponder("GET", publicTarget, httpmock.NewStringResponder(http.StatusOK, "name: redirected-ok"))

		content, err := fetchDesignFile(publicStart)
		require.NoError(t, err)
		assert.Equal(t, "name: redirected-ok", string(content))
	})

	t.Run("safe HTTP client blocks real server redirect to loopback and metadata targets", func(t *testing.T) {
		var secretHit atomic.Bool
		secretSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			secretHit.Store(true)
			_, _ = w.Write([]byte("secret"))
		}))
		defer secretSrv.Close()

		redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, secretSrv.URL, http.StatusFound)
		}))
		defer redirector.Close()

		client := serverutils.NewSafeHTTPClientWithAllowPrivate(5*time.Second, true)
		_, err := fetchDesignURL(client, redirector.URL, maxRemoteDesignFileSize)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "redirect blocked")
		assert.False(t, secretHit.Load())
	})

	t.Run("rejects oversized responses on both generic and GitHub download paths", func(t *testing.T) {
		httpmock.Activate()
		t.Cleanup(httpmock.DeactivateAndReset)

		oversized := strings.Repeat("a", int(maxRemoteDesignFileSize)+1)
		genericURL := "https://example.com/designs/huge.yaml"
		httpmock.RegisterResponder("GET", genericURL, httpmock.NewStringResponder(http.StatusOK, oversized))
		httpmock.RegisterResponder("GET", githubRawURL, httpmock.NewStringResponder(http.StatusOK, oversized))

		_, err := fetchDesignFile(genericURL)
		require.Error(t, err)
		assert.Equal(t, ErrInvalidDesignFileCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "exceeds maximum allowed size")

		_, err = fetchDesignFromGithub(githubBlobURL)
		require.Error(t, err)
		assert.Equal(t, ErrInvalidDesignFileCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "exceeds maximum allowed size")
	})

	t.Run("enforces response size limit for Content-Length and chunked unknown-length responses", func(t *testing.T) {
		const limit int64 = 1024
		client := serverutils.NewSafeHTTPClientWithAllowPrivate(5*time.Second, true)

		// Explicit Content-Length above limit is rejected immediately.
		explicitSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "2048")
			w.WriteHeader(http.StatusOK)
		}))
		defer explicitSrv.Close()

		_, err := fetchDesignURL(client, explicitSrv.URL, limit)
		require.Error(t, err)
		assert.Equal(t, ErrInvalidDesignFileCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "exceeds maximum allowed size")

		// Unknown-length chunked response above limit is rejected before parsing.
		chunkedOverSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			flusher, ok := w.(http.Flusher)
			require.True(t, ok)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(strings.Repeat("x", 600)))
			flusher.Flush()
			_, _ = w.Write([]byte(strings.Repeat("y", 500)))
			flusher.Flush()
		}))
		defer chunkedOverSrv.Close()

		_, err = fetchDesignURL(client, chunkedOverSrv.URL, limit)
		require.Error(t, err)
		assert.Equal(t, ErrInvalidDesignFileCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "exceeds maximum allowed size")

		// Chunked response exactly at limit succeeds.
		chunkedExactSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			flusher, ok := w.(http.Flusher)
			require.True(t, ok)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(strings.Repeat("z", int(limit))))
			flusher.Flush()
		}))
		defer chunkedExactSrv.Close()

		body, err := fetchDesignURL(client, chunkedExactSrv.URL, limit)
		require.NoError(t, err)
		assert.Len(t, body, int(limit))
	})
}
