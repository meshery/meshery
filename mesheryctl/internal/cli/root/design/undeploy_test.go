package design

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUndeployCmd(t *testing.T) {
	// create a test helper
	_ = utils.NewTestHelper(t)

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
	}

	// Run tests
	utils.RunMesheryctlMultiURLTests(t, update, DesignCmd, tests, currDir, "design", resetVariables)
}

func TestUndeployFileDoesNotSaveDesign(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	t.Cleanup(func() {
		utils.StopMockery(t)
		utils.ResetCommandFlags(DesignCmd, t)
		resetVariables()
	})

	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok)
	samplePath := filepath.Join(filepath.Dir(filename), "fixtures", "sampleDesign.golden")
	wantDesign, err := os.ReadFile(samplePath)
	require.NoError(t, err)

	previousToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = previousToken })

	_ = utils.SetupMeshkitLoggerTesting(t, false)

	httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/pattern",
		func(_ *http.Request) (*http.Response, error) {
			t.Fatal("unexpected POST /api/pattern call during design undeploy -f")
			return nil, nil
		})

	var capturedPayload models.MesheryPatternFileDeployPayload
	deleteCalled := false
	httpmock.RegisterResponder(http.MethodDelete, testContext.BaseURL+"/api/pattern/deploy",
		func(req *http.Request) (*http.Response, error) {
			deleteCalled = true
			body, readErr := io.ReadAll(req.Body)
			require.NoError(t, readErr)
			require.NoError(t, json.Unmarshal(body, &capturedPayload))
			return httpmock.NewStringResponse(http.StatusOK, "undeployed"), nil
		})

	DesignCmd.SetArgs([]string{"undeploy", "-f", samplePath})
	err = DesignCmd.Execute()
	require.NoError(t, err)
	assert.True(t, deleteCalled, "expected DELETE /api/pattern/deploy to be called")
	assert.Equal(t, string(wantDesign), capturedPayload.PatternFile)
	assert.Zero(t, httpmock.GetCallCountInfo()["POST "+testContext.BaseURL+"/api/pattern"])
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

		var getCalled, deleteCalled bool
		var sentK8sManifest string

		httpmock.Reset()
		httpmock.RegisterResponder("GET", genericURL, func(req *http.Request) (*http.Response, error) {
			getCalled = true
			return httpmock.NewStringResponse(http.StatusOK, expectedContent), nil
		})
		httpmock.RegisterResponder("DELETE", testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				deleteCalled = true
				if req.Body != nil {
					defer func() { _ = req.Body.Close() }()
					bodyBytes, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					var payload models.MesheryPatternFileDeployPayload
					require.NoError(t, json.Unmarshal(bodyBytes, &payload))
					sentK8sManifest = payload.PatternFile
				}
				return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
			},
		)

		DesignCmd.SetArgs([]string{"undeploy", "-f", genericURL})
		err := DesignCmd.Execute()
		assert.NoError(t, err)
		assert.True(t, getCalled, "expected GET request to download generic URL via fetchDesignFile")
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

		var rawCalled, deleteCalled bool
		var sentK8sManifest string

		httpmock.Reset()
		httpmock.RegisterResponder("GET", rawURL, func(req *http.Request) (*http.Response, error) {
			rawCalled = true
			return httpmock.NewStringResponse(http.StatusOK, expectedContent), nil
		})
		httpmock.RegisterResponder("DELETE", testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				deleteCalled = true
				if req.Body != nil {
					defer func() { _ = req.Body.Close() }()
					bodyBytes, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					var payload models.MesheryPatternFileDeployPayload
					require.NoError(t, json.Unmarshal(bodyBytes, &payload))
					sentK8sManifest = payload.PatternFile
				}
				return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
			},
		)

		DesignCmd.SetArgs([]string{"undeploy", "-f", port443BlobURL})
		err := DesignCmd.Execute()
		assert.NoError(t, err)
		assert.True(t, rawCalled, "expected GET request to raw.githubusercontent.com")
		assert.True(t, deleteCalled, "expected DELETE request to /api/pattern/deploy")
		assert.Equal(t, expectedContent, sentK8sManifest)
	})

	t.Run("undeploy with github release-asset URL follows redirect without raw rewrite", func(t *testing.T) {
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		const assetURL = "https://github.com/example/designs/releases/download/v1/design.yaml"
		const redirectURL = "https://objects.githubusercontent.com/github-production-release-asset/design.yaml"

		var assetCalled, redirectCalled, deleteCalled bool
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
		httpmock.RegisterResponder("DELETE", testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				deleteCalled = true
				if req.Body != nil {
					defer func() { _ = req.Body.Close() }()
					bodyBytes, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					var payload models.MesheryPatternFileDeployPayload
					require.NoError(t, json.Unmarshal(bodyBytes, &payload))
					sentK8sManifest = payload.PatternFile
				}
				return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
			},
		)

		DesignCmd.SetArgs([]string{"undeploy", "-f", assetURL})
		err := DesignCmd.Execute()
		assert.NoError(t, err)
		assert.True(t, assetCalled, "expected GET request to release-asset URL")
		assert.True(t, redirectCalled, "expected redirect follow to release-asset target")
		assert.True(t, deleteCalled, "expected DELETE request to /api/pattern/deploy")
		assert.Equal(t, expectedContent, sentK8sManifest)
	})

	t.Run("undeploy preserves whitespace-padded local filename while trimming padded URL", func(t *testing.T) {
		defer resetVariables()
		defer utils.ResetCommandFlags(DesignCmd, t)
		utils.TokenFlag = utils.GetToken(t)

		var getCalled, deleteCalled bool
		var sentK8sManifest string

		httpmock.Reset()
		httpmock.RegisterResponder("GET", genericURL, func(req *http.Request) (*http.Response, error) {
			getCalled = true
			return httpmock.NewStringResponse(http.StatusOK, expectedContent), nil
		})
		httpmock.RegisterResponder("DELETE", testContext.BaseURL+"/api/pattern/deploy",
			func(req *http.Request) (*http.Response, error) {
				deleteCalled = true
				if req.Body != nil {
					defer func() { _ = req.Body.Close() }()
					bodyBytes, err := io.ReadAll(req.Body)
					require.NoError(t, err)
					var payload models.MesheryPatternFileDeployPayload
					require.NoError(t, json.Unmarshal(bodyBytes, &payload))
					sentK8sManifest = payload.PatternFile
				}
				return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
			},
		)

		DesignCmd.SetArgs([]string{"undeploy", "-f", "  " + genericURL + "  "})
		err := DesignCmd.Execute()
		assert.NoError(t, err)
		assert.True(t, getCalled, "expected GET request for padded URL")
		assert.True(t, deleteCalled)
		assert.Equal(t, expectedContent, sentK8sManifest)

		// Verify a local file with a leading space in its path is read verbatim (not trimmed).
		spacedDir := t.TempDir()
		spacedPath := filepath.Join(spacedDir, " design.yaml")
		require.NoError(t, os.WriteFile(spacedPath, []byte(expectedContent), 0o600))

		deleteCalled = false
		sentK8sManifest = ""
		DesignCmd.SetArgs([]string{"undeploy", "-f", spacedPath})
		err = DesignCmd.Execute()
		assert.NoError(t, err)
		assert.True(t, deleteCalled)
		assert.Equal(t, expectedContent, sentK8sManifest)
	})
}

func TestUndeployByID(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)

	const (
		designID    = "a12b3c4d-5e6f-4890-abcd-ef1234567890"
		patternYAML = "name: sample-design\nservices:\n  app:\n    type: Application\n"
	)

	idListURL := testContext.BaseURL + "/api/pattern?populate=pattern_file&pagesize=10000"
	patternURL := testContext.BaseURL + "/api/pattern/" + designID
	deployURL := testContext.BaseURL + "/api/pattern/deploy"
	idListBody := fmt.Sprintf(`{"patterns":[{"id":%q,"name":"sample-design"}]}`, designID)
	patternBody, err := json.Marshal(map[string]string{
		"id":          designID,
		"name":        "sample-design",
		"patternFile": patternYAML,
	})
	require.NoError(t, err)

	setup := func(t *testing.T) *bytes.Buffer {
		t.Helper()
		t.Cleanup(func() {
			utils.ResetCommandFlags(DesignCmd, t)
			resetVariables()
		})
		utils.TokenFlag = utils.GetToken(t)
		httpmock.Reset()
		httpmock.RegisterResponder(http.MethodGet, idListURL,
			httpmock.NewStringResponder(http.StatusOK, idListBody))
		httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/pattern?pagesize=10000",
			httpmock.NewStringResponder(http.StatusOK, idListBody))
		return utils.SetupMeshkitLoggerTesting(t, false)
	}

	t.Run("valid design ID undeploys via DELETE /api/pattern/deploy", func(t *testing.T) {
		logBuf := setup(t)
		var getByIDCalled, deleteByIDCalled, undeployCalled bool
		var capturedPayload models.MesheryPatternFileDeployPayload

		httpmock.RegisterResponder(http.MethodGet, patternURL, func(_ *http.Request) (*http.Response, error) {
			getByIDCalled = true
			return httpmock.NewBytesResponse(http.StatusOK, patternBody), nil
		})
		httpmock.RegisterResponder(http.MethodDelete, patternURL, func(_ *http.Request) (*http.Response, error) {
			deleteByIDCalled = true
			return httpmock.NewStringResponse(http.StatusOK, "deleted"), nil
		})
		httpmock.RegisterResponder(http.MethodDelete, deployURL, func(req *http.Request) (*http.Response, error) {
			undeployCalled = true
			defer func() { _ = req.Body.Close() }()
			body, readErr := io.ReadAll(req.Body)
			require.NoError(t, readErr)
			require.NoError(t, json.Unmarshal(body, &capturedPayload))
			return httpmock.NewStringResponse(http.StatusOK, "undeployed sample-design"), nil
		})

		DesignCmd.SetArgs([]string{"undeploy", designID})
		require.NoError(t, DesignCmd.Execute())

		assert.True(t, getByIDCalled)
		assert.True(t, undeployCalled)
		assert.False(t, deleteByIDCalled)
		assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+patternURL])
		assert.Equal(t, patternYAML, capturedPayload.PatternFile)
		assert.Equal(t, designID, capturedPayload.PatternID.String())
		assert.Contains(t, logBuf.String(), "design undeployed")
		assert.Contains(t, logBuf.String(), "undeployed sample-design")
		assert.NotContains(t, logBuf.String(), "deleted")
	})

	t.Run("valid ID prefix resolves and undeploys", func(t *testing.T) {
		setup(t)
		var getByIDCalled, deleteByIDCalled, undeployCalled bool

		httpmock.RegisterResponder(http.MethodGet, patternURL, func(_ *http.Request) (*http.Response, error) {
			getByIDCalled = true
			return httpmock.NewBytesResponse(http.StatusOK, patternBody), nil
		})
		httpmock.RegisterResponder(http.MethodDelete, patternURL, func(_ *http.Request) (*http.Response, error) {
			deleteByIDCalled = true
			return httpmock.NewStringResponse(http.StatusOK, "deleted"), nil
		})
		httpmock.RegisterResponder(http.MethodDelete, deployURL, func(_ *http.Request) (*http.Response, error) {
			undeployCalled = true
			return httpmock.NewStringResponse(http.StatusOK, "undeployed"), nil
		})

		httpmock.RegisterResponder(http.MethodGet, `=~pattern.pagesize=10000`, httpmock.NewStringResponder(http.StatusOK, idListBody))
		DesignCmd.SetArgs([]string{"undeploy", "a12b3c4d"})
		require.NoError(t, DesignCmd.Execute())

		assert.True(t, getByIDCalled)
		assert.True(t, undeployCalled)
		assert.False(t, deleteByIDCalled)
	})

	t.Run("404 on GET /api/pattern/{id} returns ErrDesignNotFound", func(t *testing.T) {
		setup(t)
		httpmock.RegisterResponder(http.MethodGet, patternURL,
			httpmock.NewStringResponder(http.StatusNotFound, "not found"))

		DesignCmd.SetArgs([]string{"undeploy", designID})
		err := DesignCmd.Execute()
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrDesignNotFound(designID))
		assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+patternURL])
		assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+deployURL])
	})

	t.Run("500 on GET /api/pattern/{id} returns error without deleting", func(t *testing.T) {
		setup(t)
		httpmock.RegisterResponder(http.MethodGet, patternURL,
			httpmock.NewStringResponder(http.StatusInternalServerError, "server error"))

		DesignCmd.SetArgs([]string{"undeploy", designID})
		err := DesignCmd.Execute()
		require.Error(t, err)
		assert.Equal(t, utils.ErrMesheryServerInternalErrorCode, meshkiterrors.GetCode(err))
		assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+patternURL])
		assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+deployURL])
	})

	t.Run("empty patternFile returns error without calling DELETE", func(t *testing.T) {
		setup(t)
		httpmock.RegisterResponder(http.MethodGet, patternURL,
			httpmock.NewStringResponder(http.StatusOK, fmt.Sprintf(`{"id":%q,"name":"empty","patternFile":"   "}`, designID)))

		DesignCmd.SetArgs([]string{"undeploy", designID})
		err := DesignCmd.Execute()
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrDesignInvalidApiResponse(fmt.Sprintf("design %q has an empty pattern file", designID)))
		assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+patternURL])
		assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+deployURL])
	})

	t.Run("500 on DELETE /api/pattern/deploy returns error without logging success", func(t *testing.T) {
		logBuf := setup(t)
		httpmock.RegisterResponder(http.MethodGet, patternURL,
			httpmock.NewBytesResponder(http.StatusOK, patternBody))
		httpmock.RegisterResponder(http.MethodDelete, deployURL,
			httpmock.NewStringResponder(http.StatusInternalServerError, "undeploy failed"))

		DesignCmd.SetArgs([]string{"undeploy", designID})
		err := DesignCmd.Execute()
		require.Error(t, err)
		assert.Equal(t, utils.ErrMesheryServerInternalErrorCode, meshkiterrors.GetCode(err))
		assert.NotContains(t, logBuf.String(), "design undeployed")
		assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+patternURL])
	})

	t.Run("non-200 on DELETE /api/pattern/deploy returns response status error", func(t *testing.T) {
		logBuf := setup(t)
		httpmock.RegisterResponder(http.MethodGet, patternURL,
			httpmock.NewBytesResponder(http.StatusOK, patternBody))
		httpmock.RegisterResponder(http.MethodDelete, deployURL,
			httpmock.NewStringResponder(http.StatusNoContent, ""))

		DesignCmd.SetArgs([]string{"undeploy", designID})
		err := DesignCmd.Execute()
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, utils.ErrResponseStatus(http.StatusNoContent))
		assert.NotContains(t, logBuf.String(), "design undeployed")
		assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+patternURL])
	})

	t.Run("non-ID positional argument returns ErrDesignNotFound", func(t *testing.T) {
		setup(t)

		DesignCmd.SetArgs([]string{"undeploy", "my-design"})
		err := DesignCmd.Execute()
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrDesignNotFound("my-design"))
		assert.Zero(t, httpmock.GetCallCountInfo()["GET "+testContext.BaseURL+"/api/pattern/my-design"])
		assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+testContext.BaseURL+"/api/pattern/my-design"])
		assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+deployURL])
	})

	t.Run("ErrNotFound from pattern list lookup maps to ErrDesignNotFound", func(t *testing.T) {
		cases := []struct {
			name   string
			status int
			body   string
			arg    string
		}{
			{
				name:   "null list body with design ID",
				status: http.StatusOK,
				body:   "null",
				arg:    designID,
			},
			{
				name:   "null patterns field with non-ID arg",
				status: http.StatusOK,
				body:   `{"patterns": null}`,
				arg:    "my-design",
			},
			{
				name:   "404 on pattern list endpoint with design ID",
				status: http.StatusNotFound,
				body:   "not found",
				arg:    designID,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				setup(t)
				httpmock.RegisterResponder(http.MethodGet, idListURL,
					httpmock.NewStringResponder(tc.status, tc.body))
				httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/pattern?pagesize=10000",
					httpmock.NewStringResponder(tc.status, tc.body))

				DesignCmd.SetArgs([]string{"undeploy", tc.arg})
				err := DesignCmd.Execute()
				require.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, ErrDesignNotFound(tc.arg))
				assert.Zero(t, httpmock.GetCallCountInfo()["GET "+testContext.BaseURL+"/api/pattern/"+tc.arg])
				assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+testContext.BaseURL+"/api/pattern/"+tc.arg])
				assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+deployURL])
			})
		}
	})

	t.Run("whitespace-only argument in RunE returns ErrDesignNotFound without HTTP calls", func(t *testing.T) {
		setup(t)

		err := designUndeployCmd.RunE(designUndeployCmd, []string{"   "})
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrDesignNotFound(""))
		assert.Zero(t, httpmock.GetTotalCallCount())
	})
}

func TestUndeployExactNameBeatsIDPrefix(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	t.Cleanup(func() {
		utils.StopMockery(t)
		utils.ResetCommandFlags(DesignCmd, t)
		resetVariables()
	})
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)

	const designID = "cafe0001-0000-4000-8000-000000000001"
	idListURL := testContext.BaseURL + "/api/pattern?populate=pattern_file&pagesize=10000"
	nameListURL := testContext.BaseURL + "/api/pattern?pagesize=10000"
	searchListURL := testContext.BaseURL + "/api/pattern?pagesize=10000&search=cafe"
	patternURL := testContext.BaseURL + "/api/pattern/" + designID
	deployURL := testContext.BaseURL + "/api/pattern/deploy"

	t.Run("unique exact name undeploys resolved ID", func(t *testing.T) {
		httpmock.Reset()
		body := fmt.Sprintf(`{"patterns":[{"id":%q,"name":"cafe"}],"totalCount":1}`, designID)
		httpmock.RegisterResponder(http.MethodGet, idListURL,
			httpmock.NewStringResponder(http.StatusOK, body))
		httpmock.RegisterResponder(http.MethodGet, nameListURL,
			httpmock.NewStringResponder(http.StatusOK, body))
		httpmock.RegisterResponder(http.MethodGet, searchListURL,
			httpmock.NewStringResponder(http.StatusOK, body))
		httpmock.RegisterResponder(http.MethodGet, patternURL,
			httpmock.NewBytesResponder(http.StatusOK, []byte(fmt.Sprintf(`{"id":%q,"name":"cafe","patternFile":"name: cafe\n"}`, designID))))
		var undeployCalled bool
		httpmock.RegisterResponder(http.MethodDelete, deployURL,
			func(_ *http.Request) (*http.Response, error) {
				undeployCalled = true
				return httpmock.NewStringResponse(http.StatusOK, "undeployed"), nil
			})

		DesignCmd.SetArgs([]string{"undeploy", "cafe"})
		require.NoError(t, DesignCmd.Execute())
		assert.True(t, undeployCalled)
		assert.Equal(t, 1, httpmock.GetCallCountInfo()["GET "+patternURL])
		assert.Equal(t, 1, httpmock.GetCallCountInfo()["DELETE "+deployURL])
	})

	t.Run("duplicate exact name makes no change", func(t *testing.T) {
		httpmock.Reset()
		secondID := "cafe0002-0000-4000-8000-000000000002"
		body := fmt.Sprintf(`{"patterns":[{"id":%q,"name":"cafe"},{"id":%q,"name":"cafe"}],"totalCount":2}`, designID, secondID)
		httpmock.RegisterResponder(http.MethodGet, idListURL,
			httpmock.NewStringResponder(http.StatusOK, body))
		httpmock.RegisterResponder(http.MethodGet, nameListURL,
			httpmock.NewStringResponder(http.StatusOK, body))

		DesignCmd.SetArgs([]string{"undeploy", "cafe"})
		err := DesignCmd.Execute()
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, utils.ErrDuplicateName("cafe", []string{designID, secondID}))
		assert.Zero(t, httpmock.GetCallCountInfo()["GET "+patternURL])
		assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+deployURL])
	})

	t.Run("name prefix makes no change", func(t *testing.T) {
		httpmock.Reset()
		prefixID := "dead0001-0000-4000-8000-000000000003"
		body := fmt.Sprintf(`{"patterns":[{"id":%q,"name":"cafe-extra"}],"totalCount":1}`, prefixID)
		httpmock.RegisterResponder(http.MethodGet, idListURL,
			httpmock.NewStringResponder(http.StatusOK, body))
		httpmock.RegisterResponder(http.MethodGet, nameListURL,
			httpmock.NewStringResponder(http.StatusOK, body))
		httpmock.RegisterResponder(http.MethodGet, searchListURL,
			httpmock.NewStringResponder(http.StatusOK, body))

		prefixURL := strings.Replace(patternURL, designID, prefixID, 1)
		require.NotEqual(t, patternURL, prefixURL)
		httpmock.RegisterResponder(http.MethodGet, prefixURL,
			httpmock.NewStringResponder(http.StatusOK, "{}"))

		DesignCmd.SetArgs([]string{"undeploy", "cafe"})
		err := DesignCmd.Execute()
		require.Error(t, err)
		assert.Zero(t, httpmock.GetCallCountInfo()["GET "+prefixURL])
		assert.Zero(t, httpmock.GetCallCountInfo()["GET "+patternURL])
		assert.Zero(t, httpmock.GetCallCountInfo()["DELETE "+deployURL])
	})
}
