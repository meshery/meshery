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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUndeployCmd(t *testing.T) {
	// create a test helper
	testContext := utils.NewTestHelper(t)

	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)
	fixturesDir := filepath.Join(currDir, "fixtures")

	_, expectedFileReadErr := os.ReadFile(invalidFilePath)

	// test scenrios for fetching data
	tests := []utils.MesheryMultiURLCommamdTest{
		{
			Name:             "given valid file when design undeploy then design is undeployed",
			Args:             []string{"undeploy", "-f", filepath.Join(fixturesDir, "sampleDesign.golden")},
			ExpectedResponse: "undeploy.output.golden",
			URLs: []utils.MockURL{
				{
					Method:       "POST",
					URL:          "/api/pattern",
					Response:     "apply.designSave.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "DELETE",
					URL:          "/api/pattern/deploy",
					Response:     "undeploy.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: false,
		},
		{
			Name:             "given valid relative file when design undeploy then design is undeployed",
			Args:             []string{"undeploy", "-f", filepath.Join("fixtures", "sampleDesign.golden")},
			ExpectedResponse: "undeploy.output.golden",
			URLs: []utils.MockURL{
				{
					Method:       "POST",
					URL:          "/api/pattern",
					Response:     "apply.designSave.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "DELETE",
					URL:          "/api/pattern/deploy",
					Response:     "undeploy.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: false,
		},
		{
			Name:             "given invalid file path when design undeploy then error is thrown",
			Args:             []string{"undeploy", "-f", invalidFilePath},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFileRead(expectedFileReadErr),
		},
		{
			Name:             "given github URL when design undeploy then design is undeployed",
			Args:             []string{"undeploy", "-f", "https://github.com/meshery/meshery/blob/master/mesheryctl/internal/cli/root/design/fixtures/sampleDesign.golden"},
			ExpectedResponse: "undeploy.output.golden",
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          "https://raw.githubusercontent.com/meshery/meshery/master/mesheryctl/internal/cli/root/design/fixtures/sampleDesign.golden",
					Response:     "sampleDesign.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          "/api/pattern",
					Response:     "apply.designSave.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "DELETE",
					URL:          "/api/pattern/deploy",
					Response:     "undeploy.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: false,
		},
		{
			Name:             "given no args when design undeploy then usage error is returned",
			Args:             []string{"undeploy"},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError: ErrUndeployDesign(
				fmt.Errorf("provide either a design ID or -f [file | URL]"),
			),
		},
		{
			Name:             "given empty file flag when design undeploy then error is thrown",
			Args:             []string{"undeploy", "-f", ""},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError: ErrUndeployDesign(
				fmt.Errorf("Usage: mesheryctl design undeploy -f [file | URL]"),
			),
		},
		{
			Name:             "given empty target when design undeploy then error is thrown",
			Args:             []string{"undeploy", "   "},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("target cannot be empty")),
		},
		{
			Name:             "given too many positional arguments when design undeploy then error is thrown",
			Args:             []string{"undeploy", "design1", "design2"},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("expected at most one positional argument, got 2")),
		},
		{
			Name:             "given both positional argument and file flag when design undeploy then error is thrown",
			Args:             []string{"undeploy", "my-design", "-f", filepath.Join(fixturesDir, "sampleDesign.golden")},
			ExpectedResponse: "",
			URLs:             []utils.MockURL{},
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrInvalidArgument(fmt.Errorf("cannot specify both a positional argument and the --file flag")),
		},
		{
			Name:             "given nonexistent design provided when design undeploy then error is thrown",
			Args:             []string{"undeploy", "-f", filepath.Join(fixturesDir, "sampleDesign.golden")},
			ExpectedResponse: "",
			URLs: []utils.MockURL{
				{
					Method:       "POST",
					URL:          "/api/pattern",
					Response:     "apply.designSave.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "DELETE",
					URL:          "/api/pattern/deploy",
					Response:     "undeploy.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "POST",
					URL:          fmt.Sprintf("%s/api/pattern", testContext.BaseURL),
					Response:     "undeploy.empty.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError:    true,
			IsOutputGolden: false,
			ExpectedError:  ErrDesignNotFound(filepath.Join(fixturesDir, "sampleDesign.golden")),
		},
	}

	// Run tests
	utils.RunMesheryctlMultiURLTests(t, update, DesignCmd, tests, currDir, "design", resetVariables)
}

func TestUndeployWithGenericURL(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	const genericURL = "https://example.com/designs/sample.yaml"
	const expectedContent = "name: sampleDesign\nservices:\n  app:\n    type: Application\n"

	t.Run("undeploy with generic HTTPS URL", func(t *testing.T) {
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		var getCalled, postCalled, deleteCalled bool
		var sentK8sManifest string

		httpmock.Reset()
		httpmock.RegisterResponder("GET", genericURL, func(req *http.Request) (*http.Response, error) {
			getCalled = true
			return httpmock.NewStringResponse(http.StatusOK, expectedContent), nil
		})
		httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern",
			func(req *http.Request) (*http.Response, error) {
				postCalled = true
				if req.Body != nil {
					defer func() { _ = req.Body.Close() }()
					bodyBytes, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					var payload struct {
						K8sManifest string `json:"K8sManifest"`
					}
					require.NoError(t, json.Unmarshal(bodyBytes, &payload))
					sentK8sManifest = payload.K8sManifest
				}
				return httpmock.NewStringResponse(http.StatusOK, `[{"name":"sampleDesign","patternFile":"name: sampleDesign\n"}]`), nil
			},
		)
		httpmock.RegisterResponder("DELETE", testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				deleteCalled = true
				return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
			},
		)

		DesignCmd.SetArgs([]string{"undeploy", "-f", genericURL})
		err := DesignCmd.Execute()
		assert.NoError(t, err)
		assert.True(t, getCalled, "expected GET request to download generic URL via fetchDesignFile")
		assert.True(t, postCalled, "expected POST request to /api/pattern")
		assert.True(t, deleteCalled, "expected DELETE request to /api/pattern/deploy")
		assert.Equal(t, expectedContent, sentK8sManifest)
	})

	t.Run("undeploy with remote URL returning 404 returns response status error", func(t *testing.T) {
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		httpmock.Reset()
		httpmock.RegisterResponder("GET", genericURL, httpmock.NewStringResponder(http.StatusNotFound, "not found"))

		DesignCmd.SetArgs([]string{"undeploy", "-f", genericURL})
		err := DesignCmd.Execute()
		utils.AssertMeshkitErrorsEqual(t, err, utils.ErrResponseStatus(http.StatusNotFound))
	})

	t.Run("undeploy with unsupported URL scheme returns error", func(t *testing.T) {
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		DesignCmd.SetArgs([]string{"undeploy", "-f", "ftp://example.com/design.yaml"})
		err := DesignCmd.Execute()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported URL scheme")
	})

	t.Run("undeploy with explicit :443 github blob URL", func(t *testing.T) {
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		const port443BlobURL = "https://github.com:443/meshery/meshery/blob/master/design.yaml"
		const rawURL = "https://raw.githubusercontent.com/meshery/meshery/master/design.yaml"

		var rawCalled, postCalled, deleteCalled bool
		var sentK8sManifest string

		httpmock.Reset()
		httpmock.RegisterResponder("GET", rawURL, func(req *http.Request) (*http.Response, error) {
			rawCalled = true
			return httpmock.NewStringResponse(http.StatusOK, expectedContent), nil
		})
		httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern",
			func(req *http.Request) (*http.Response, error) {
				postCalled = true
				if req.Body != nil {
					defer func() { _ = req.Body.Close() }()
					bodyBytes, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					var payload struct {
						K8sManifest string `json:"K8sManifest"`
					}
					require.NoError(t, json.Unmarshal(bodyBytes, &payload))
					sentK8sManifest = payload.K8sManifest
				}
				return httpmock.NewStringResponse(http.StatusOK, `[{"name":"sampleDesign","patternFile":"name: sampleDesign\n"}]`), nil
			},
		)
		httpmock.RegisterResponder("DELETE", testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				deleteCalled = true
				return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
			},
		)

		DesignCmd.SetArgs([]string{"undeploy", "-f", port443BlobURL})
		err := DesignCmd.Execute()
		assert.NoError(t, err)
		assert.True(t, rawCalled, "expected GET request to raw.githubusercontent.com")
		assert.True(t, postCalled, "expected POST request to /api/pattern")
		assert.True(t, deleteCalled, "expected DELETE request to /api/pattern/deploy")
		assert.Equal(t, expectedContent, sentK8sManifest)
	})

	t.Run("undeploy with github release-asset URL follows redirect without raw rewrite", func(t *testing.T) {
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		const assetURL = "https://github.com/example/designs/releases/download/v1/design.yaml"
		const redirectURL = "https://objects.githubusercontent.com/github-production-release-asset/design.yaml"

		var assetCalled, redirectCalled, postCalled, deleteCalled bool
		var sentK8sManifest string

		httpmock.Reset()
		httpmock.RegisterResponder("GET", assetURL, func(req *http.Request) (*http.Response, error) {
			assetCalled = true
			resp := httpmock.NewStringResponse(http.StatusFound, "")
			resp.Header.Set("Location", redirectURL)
			return resp, nil
		})
		httpmock.RegisterResponder("GET", redirectURL, func(req *http.Request) (*http.Response, error) {
			redirectCalled = true
			return httpmock.NewStringResponse(http.StatusOK, expectedContent), nil
		})
		httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern",
			func(req *http.Request) (*http.Response, error) {
				postCalled = true
				if req.Body != nil {
					defer func() { _ = req.Body.Close() }()
					bodyBytes, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					var payload struct {
						K8sManifest string `json:"K8sManifest"`
					}
					require.NoError(t, json.Unmarshal(bodyBytes, &payload))
					sentK8sManifest = payload.K8sManifest
				}
				return httpmock.NewStringResponse(http.StatusOK, `[{"name":"sampleDesign","patternFile":"name: sampleDesign\n"}]`), nil
			},
		)
		httpmock.RegisterResponder("DELETE", testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				deleteCalled = true
				return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
			},
		)

		DesignCmd.SetArgs([]string{"undeploy", "-f", assetURL})
		err := DesignCmd.Execute()
		assert.NoError(t, err)
		assert.True(t, assetCalled, "expected GET request to release-asset URL")
		assert.True(t, redirectCalled, "expected redirect follow to release-asset target")
		assert.True(t, postCalled, "expected POST request to /api/pattern")
		assert.True(t, deleteCalled, "expected DELETE request to /api/pattern/deploy")
		assert.Equal(t, expectedContent, sentK8sManifest)
	})

	t.Run("undeploy preserves whitespace-padded local filename while trimming padded URL", func(t *testing.T) {
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		var getCalled, postCalled, deleteCalled bool
		var sentK8sManifest string

		httpmock.Reset()
		httpmock.RegisterResponder("GET", genericURL, func(req *http.Request) (*http.Response, error) {
			getCalled = true
			return httpmock.NewStringResponse(http.StatusOK, expectedContent), nil
		})
		httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern",
			func(req *http.Request) (*http.Response, error) {
				postCalled = true
				if req.Body != nil {
					defer func() { _ = req.Body.Close() }()
					bodyBytes, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					var payload struct {
						K8sManifest string `json:"K8sManifest"`
					}
					require.NoError(t, json.Unmarshal(bodyBytes, &payload))
					sentK8sManifest = payload.K8sManifest
				}
				return httpmock.NewStringResponse(http.StatusOK, `[{"name":"sampleDesign","patternFile":"name: sampleDesign\n"}]`), nil
			},
		)
		httpmock.RegisterResponder("DELETE", testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				deleteCalled = true
				return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
			},
		)

		DesignCmd.SetArgs([]string{"undeploy", "-f", "  " + genericURL + "  "})
		err := DesignCmd.Execute()
		assert.NoError(t, err)
		assert.True(t, getCalled, "expected GET request for padded URL")
		assert.True(t, postCalled)
		assert.True(t, deleteCalled)
		assert.Equal(t, expectedContent, sentK8sManifest)

		// Verify a local file with a leading space in its path is read verbatim (not trimmed).
		spacedDir := t.TempDir()
		spacedPath := filepath.Join(spacedDir, " design.yaml")
		require.NoError(t, os.WriteFile(spacedPath, []byte(expectedContent), 0o600))

		postCalled, deleteCalled = false, false
		sentK8sManifest = ""
		DesignCmd.SetArgs([]string{"undeploy", "-f", spacedPath})
		err = DesignCmd.Execute()
		assert.NoError(t, err)
		assert.True(t, postCalled)
		assert.True(t, deleteCalled)
		assert.Equal(t, expectedContent, sentK8sManifest)
	})
}
