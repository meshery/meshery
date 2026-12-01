package design

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sampleEvaluateDesignYAML = `name: sample-design
schemaVersion: designs.meshery.io/v1beta1
version: 0.0.1
components: []
relationships: []
`

func resetEvaluateFlags() {
	evaluateFlags.File = ""
	evaluateFlags.OutputFile = ""
	evaluateFlags.OutputFormat = "yaml"
}

func TestReadDesignFromFileRemoteURLs(t *testing.T) {
	utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	t.Run("reads valid design from generic HTTPS URL", func(t *testing.T) {
		const genericURL = "https://example.com/designs/sample.yaml"
		httpmock.Reset()
		httpmock.RegisterResponder("GET", genericURL, httpmock.NewStringResponder(http.StatusOK, sampleEvaluateDesignYAML))

		pf, err := readDesignFromFile(genericURL)
		require.NoError(t, err)
		assert.Equal(t, "sample-design", pf.Name)
	})

	t.Run("reads valid design from GitHub URL", func(t *testing.T) {
		const githubURL = "https://github.com/meshery/meshery/blob/master/samples/test.yaml"
		const rawURL = "https://raw.githubusercontent.com/meshery/meshery/master/samples/test.yaml"
		httpmock.Reset()
		httpmock.RegisterResponder("GET", rawURL, httpmock.NewStringResponder(http.StatusOK, sampleEvaluateDesignYAML))

		pf, err := readDesignFromFile(githubURL)
		require.NoError(t, err)
		assert.Equal(t, "sample-design", pf.Name)
	})

	t.Run("returns ErrResponseStatus when remote URL returns 404", func(t *testing.T) {
		const missingURL = "https://example.com/designs/missing.yaml"
		httpmock.Reset()
		httpmock.RegisterResponder("GET", missingURL, httpmock.NewStringResponder(http.StatusNotFound, "not found"))

		_, err := readDesignFromFile(missingURL)
		utils.AssertMeshkitErrorsEqual(t, err, utils.ErrResponseStatus(http.StatusNotFound))
	})

	t.Run("redacts query-string tokens when remote request fails", func(t *testing.T) {
		const secretURL = "https://example.com/designs/sample.yaml?token=super-secret-token"
		httpmock.Reset()
		// No responder registered so client.Get returns a *url.Error containing the URL.
		_, err := readDesignFromFile(secretURL)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "super-secret-token")
		assert.NotContains(t, err.Error(), "token=")
	})

	t.Run("redacts query-string tokens from malformed redirect Location errors", func(t *testing.T) {
		const redirectURL = "https://example.com/designs/redirect.yaml"
		httpmock.Reset()
		httpmock.RegisterResponder("GET", redirectURL, func(_ *http.Request) (*http.Response, error) {
			resp := httpmock.NewStringResponse(http.StatusFound, "")
			resp.Header.Set("Location", "/bad%zz?token=super-secret-token")
			return resp, nil
		})

		_, err := readDesignFromFile(redirectURL)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "super-secret-token")
		assert.NotContains(t, err.Error(), "token=")
		assert.Contains(t, err.Error(), redirectURL)
	})

	t.Run("rejects unsupported URL scheme", func(t *testing.T) {
		_, err := readDesignFromFile("ftp://example.com/design.yaml")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported URL scheme")
	})

	t.Run("rejects hostless unsupported URL scheme such as file://", func(t *testing.T) {
		_, err := readDesignFromFile("file:///tmp/design.yaml")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported URL scheme")
	})

	t.Run("does not treat Windows drive path as URL scheme", func(t *testing.T) {
		assert.False(t, hasExplicitURLScheme(`C:\nonexistent\design.yaml`))
		assert.False(t, hasExplicitURLScheme(`C:/nonexistent/design.yaml`))
		assert.True(t, hasExplicitURLScheme("file:///tmp/design.yaml"))
	})

	t.Run("reads existing local file whose name contains a colon", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("Windows filenames cannot contain colons")
		}
		tmpDir := t.TempDir()
		origDir, err := os.Getwd()
		require.NoError(t, err)
		require.NoError(t, os.Chdir(tmpDir))
		t.Cleanup(func() { _ = os.Chdir(origDir) })

		const colonFilename = "design:v1.yaml"
		require.NoError(t, os.WriteFile(colonFilename, []byte(sampleEvaluateDesignYAML), 0o600))

		pf, err := readDesignFromFile(colonFilename)
		require.NoError(t, err)
		assert.Equal(t, "sample-design", pf.Name)
	})

	t.Run("returns ErrFileRead for missing local file", func(t *testing.T) {
		missingPath := filepath.Join(t.TempDir(), "does-not-exist.yaml")
		_, expectedErr := os.ReadFile(missingPath)
		_, err := readDesignFromFile(missingPath)
		utils.AssertMeshkitErrorsEqual(t, err, utils.ErrFileRead(expectedErr))
	})
}

func TestEvaluateCmdPreRunEValidation(t *testing.T) {
	utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	mesheryctlflags.InitValidators(DesignCmd)

	tests := []struct {
		name      string
		args      []string
		wantError bool
	}{
		{
			name:      "missing file and positional arg returns error",
			args:      []string{"evaluate", "-o", "out.yaml"},
			wantError: true,
		},
		{
			name:      "whitespace-only file flag returns error",
			args:      []string{"evaluate", "-f", "   ", "-o", "out.yaml"},
			wantError: true,
		},
		{
			name:      "whitespace-only positional arg returns error",
			args:      []string{"evaluate", " \t ", "-o", "out.yaml"},
			wantError: true,
		},
		{
			name:      "both file flag and positional arg returns error",
			args:      []string{"evaluate", "design-id", "-f", "https://example.com/design.yaml", "-o", "out.yaml"},
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer resetEvaluateFlags()
			defer utils.ResetCommandFlags(DesignCmd, t)
			utils.TokenFlag = utils.GetToken(t)

			DesignCmd.SetArgs(tt.args)
			err := DesignCmd.Execute()
			if tt.wantError {
				utils.AssertMeshkitErrorsEqual(t, err, ErrEvaluateDesign())
			} else {
				assert.NoError(t, err)
			}
		})
	}

	t.Run("remote URL ending in slash passes PreRunE validation", func(t *testing.T) {
		defer resetEvaluateFlags()
		defer utils.ResetCommandFlags(DesignCmd, t)
		mesheryctlflags.InitValidators(evaluateCmd)
		evaluateFlags.File = "https://example.com/designs/latest/"
		evaluateFlags.OutputFile = "out.yaml"
		evaluateFlags.OutputFormat = "yaml"

		err := evaluateCmd.PreRunE(evaluateCmd, nil)
		require.NoError(t, err)
	})
}

func TestEvaluateCmdWithGenericURL(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	mesheryctlflags.InitValidators(DesignCmd)
	defer resetEvaluateFlags()
	defer utils.ResetCommandFlags(DesignCmd, t)

	utils.TokenFlag = utils.GetToken(t)

	const genericURL = "https://example.com/designs/sample.yaml"
	outFile := filepath.Join(t.TempDir(), "evaluated.yaml")

	var getCalled, evalCalled bool
	httpmock.Reset()
	httpmock.RegisterResponder("GET", genericURL, func(req *http.Request) (*http.Response, error) {
		getCalled = true
		return httpmock.NewStringResponse(http.StatusOK, sampleEvaluateDesignYAML), nil
	})
	httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/registry/relationships/evaluate",
		func(req *http.Request) (*http.Response, error) {
			evalCalled = true
			if req.Body != nil {
				defer func() { _ = req.Body.Close() }()
				bodyBytes, err := io.ReadAll(req.Body)
				require.NoError(t, err)
				var reqPayload map[string]interface{}
				require.NoError(t, json.Unmarshal(bodyBytes, &reqPayload))
				assert.Contains(t, reqPayload, "design")
			}
			return httpmock.NewStringResponse(http.StatusOK, `{"design":{"name":"sample-design","schemaVersion":"designs.meshery.io/v1beta1","version":"0.0.1"},"actions":[]}`), nil
		},
	)

	DesignCmd.SetArgs([]string{"evaluate", "-f", genericURL, "-o", outFile})
	err := DesignCmd.Execute()
	require.NoError(t, err)
	assert.True(t, getCalled, "expected GET request to download remote URL")
	assert.True(t, evalCalled, "expected POST request to relationships/evaluate")

	written, err := os.ReadFile(outFile)
	require.NoError(t, err)
	assert.Contains(t, string(written), "sample-design")
}
