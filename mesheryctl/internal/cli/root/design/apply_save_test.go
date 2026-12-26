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
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	githubBlobURL = "https://github.com/meshery/meshery/blob/master/designs/sample.yaml"
	githubRawURL  = "https://raw.githubusercontent.com/meshery/meshery/master/designs/sample.yaml"
)

// designRequests records the requests a design command sends to the server.
type designRequests struct {
	importBody map[string]any
	deployBody []byte
	calls      []string
}

// sampleDesign returns the content of the sample design fixture.
func sampleDesign(t *testing.T) []byte {
	t.Helper()

	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok, "not able to get current working directory")
	content, err := os.ReadFile(filepath.Join(filepath.Dir(filename), "fixtures", "sampleDesign.golden"))
	require.NoError(t, err)
	return content
}

// mockDesignServer serves the design endpoints and the GitHub raw file, and
// fails any other request.
func mockDesignServer(t *testing.T, baseURL string, content []byte) *designRequests {
	t.Helper()

	requests := &designRequests{}
	record := func(name string, status int, body string) httpmock.Responder {
		return func(req *http.Request) (*http.Response, error) {
			requests.calls = append(requests.calls, name)
			if req.Body != nil {
				payload, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				switch name {
				case "import":
					if err := json.Unmarshal(payload, &requests.importBody); err != nil {
						return nil, err
					}
				case "deploy", "undeploy":
					requests.deployBody = payload
				}
			}
			return httpmock.NewStringResponse(status, body), nil
		}
	}

	httpmock.RegisterResponder("POST", baseURL+"/api/pattern", record("save", http.StatusOK, `[{"name":""}]`))
	httpmock.RegisterResponder("POST", baseURL+"/api/pattern/import", record("import", http.StatusOK, `[{"name":"saved"}]`))
	httpmock.RegisterResponder("POST", baseURL+"/api/pattern/deploy?"+clustersQuery, record("deploy", http.StatusOK, `{}`))
	httpmock.RegisterResponder("DELETE", baseURL+"/api/pattern/deploy?"+clustersQuery, record("undeploy", http.StatusOK, `{}`))
	httpmock.RegisterResponder("GET", baseURL+"/"+clustersConnectionsPath, record("clusters", http.StatusOK,
		utils.NewGoldenFile(t, "removal.connections.response.golden", "fixtures").Load()))
	httpmock.RegisterResponder("GET", baseURL+"/"+clustersContextsPath, record("contexts", http.StatusOK,
		utils.NewGoldenFile(t, "removal.contexts.response.golden", "fixtures").Load()))
	httpmock.RegisterResponder("GET", githubRawURL, record("github", http.StatusOK, string(content)))
	return requests
}

// TestApplyRunsAgainstTheServer verifies which requests design apply sends, so
// a design reaches the server through an endpoint that reads it.
func TestApplyRunsAgainstTheServer(t *testing.T) {
	content := sampleDesign(t)
	_, filename, _, _ := runtime.Caller(0)
	localFile := filepath.Join(filepath.Dir(filename), "fixtures", "sampleDesign.golden")

	tests := []struct {
		name      string
		file      string
		skipSave  bool
		calls     []string
		savedName string
	}{
		{name: "local file is saved then deployed", file: localFile, calls: []string{"contexts", "clusters", "import", "deploy"}, savedName: "sampleDesign.golden"},
		{name: "local file with --skip-save is only deployed", file: localFile, skipSave: true, calls: []string{"contexts", "clusters", "deploy"}},
		{name: "github url is downloaded, saved then deployed", file: githubBlobURL, calls: []string{"contexts", "clusters", "github", "import", "deploy"}, savedName: "sample.yaml"},
		{name: "github url with --skip-save is downloaded and deployed", file: githubBlobURL, skipSave: true, calls: []string{"contexts", "clusters", "github", "deploy"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			utils.TokenFlag = utils.GetToken(t)
			requests := mockDesignServer(t, testContext.BaseURL, content)

			originalFile, originalSkipSave := file, skipSave
			defer func() { file, skipSave = originalFile, originalSkipSave }()
			file, skipSave = tt.file, tt.skipSave
			require.NoError(t, applyCmd.Flags().Set("contexts", "all"))
			defer func() { _ = applyCmd.Flags().Set("contexts", "") }()

			require.NoError(t, applyCmd.RunE(applyCmd, nil))

			assert.Equal(t, tt.calls, requests.calls)
			var deployed struct {
				PatternFile string `json:"patternFile"`
			}
			require.NoError(t, json.Unmarshal(requests.deployBody, &deployed))
			assert.Equal(t, string(content), deployed.PatternFile)

			if tt.savedName != "" {
				assert.Equal(t, tt.savedName, requests.importBody["name"])
				assert.Equal(t, tt.savedName, requests.importBody["fileName"])
				assert.NotEmpty(t, requests.importBody["file"])
			}
		})
	}
}

// TestDeleteWithGithubURLUndeploysTheDownloadedDesign verifies that a design
// given by URL is undeployed from its content, without saving anything.
func TestDeleteWithGithubURLUndeploysTheDownloadedDesign(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)

	content := sampleDesign(t)
	requests := mockDesignServer(t, testContext.BaseURL, content)

	defer utils.ResetCommandFlags(DesignCmd, t)
	DesignCmd.SetArgs([]string{"delete", "--yes", "-f", githubBlobURL, "--contexts", "all"})
	require.NoError(t, DesignCmd.Execute())

	assert.Equal(t, []string{"contexts", "clusters", "github", "undeploy"}, requests.calls)
	assertUndeployPayload(t, requests.deployBody, content)
}

// TestDeleteWithLocalFileUndeploysWithDeployPayload verifies that a design
// given as a local file reaches DELETE /api/pattern/deploy as the JSON payload
// the server decodes, whether it is passed with --file or positionally.
func TestDeleteWithLocalFileUndeploysWithDeployPayload(t *testing.T) {
	_, filename, _, _ := runtime.Caller(0)
	localFile := filepath.Join(filepath.Dir(filename), "fixtures", "sampleDesign.golden")

	tests := []struct {
		name string
		args []string
	}{
		{name: "file flag", args: []string{"-f", localFile}},
		{name: "positional file argument", args: []string{localFile}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			utils.TokenFlag = utils.GetToken(t)

			content := sampleDesign(t)
			requests := mockDesignServer(t, testContext.BaseURL, content)

			defer utils.ResetCommandFlags(DesignCmd, t)
			DesignCmd.SetArgs(append([]string{"delete", "--yes", "--contexts", "all"}, tt.args...))
			require.NoError(t, DesignCmd.Execute())

			assert.Equal(t, []string{"contexts", "clusters", "undeploy"}, requests.calls)
			assertUndeployPayload(t, requests.deployBody, content)
		})
	}
}

// assertUndeployPayload checks that body is the JSON deploy payload the server's
// PatternFileHandler decodes, carrying content as its patternFile. A raw design
// body is rejected by the server with HTTP 400 (meshery-server-1049).
func assertUndeployPayload(t *testing.T, body, content []byte) {
	t.Helper()

	var payload struct {
		PatternFile string `json:"patternFile"`
	}
	require.NoError(t, json.Unmarshal(body, &payload), "undeploy body must be a JSON deploy payload, got: %.80q", body)
	assert.Equal(t, string(content), payload.PatternFile)
}

// TestFetchDesignFromGithub verifies that both GitHub URL forms resolve to the
// raw file, that no Meshery token is sent to GitHub, and that failures surface.
func TestFetchDesignFromGithub(t *testing.T) {
	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)

	var authorization []string
	httpmock.RegisterResponder("GET", githubRawURL, func(req *http.Request) (*http.Response, error) {
		authorization = append(authorization, req.Header.Get("Authorization"), req.Header.Get("Cookie"))
		return httpmock.NewStringResponse(http.StatusOK, "design content"), nil
	})

	for _, fileURL := range []string{githubBlobURL, githubRawURL} {
		content, err := fetchDesignFromGithub(fileURL)
		require.NoError(t, err)
		assert.Equal(t, "design content", string(content))
	}
	assert.Equal(t, []string{"", "", "", ""}, authorization)

	httpmock.RegisterResponder("GET", githubRawURL, httpmock.NewStringResponder(http.StatusNotFound, "404: Not Found"))
	_, err := fetchDesignFromGithub(githubRawURL)
	assert.Error(t, err, "a missing file must not be treated as design content")

	_, err = fetchDesignFromGithub("https://example.com/design.yaml")
	assert.Error(t, err, "only GitHub URLs are supported")
}

func TestFetchDesignFile_GenericURL(t *testing.T) {
	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)

	genericURL := "https://example.com/designs/sample.yaml"
	httpmock.RegisterResponder("GET", genericURL, httpmock.NewStringResponder(http.StatusOK, "generic design content"))

	content, err := fetchDesignFile(genericURL)
	require.NoError(t, err)
	assert.Equal(t, "generic design content", string(content))

	// 404 response returns error
	httpmock.RegisterResponder("GET", genericURL, httpmock.NewStringResponder(http.StatusNotFound, "404 Not Found"))
	_, err = fetchDesignFile(genericURL)
	assert.Error(t, err)

	// Non-HTTP(S) schemes are rejected cleanly
	_, err = fetchDesignFile("ftp://example.com/designs/sample.yaml")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported URL scheme")
}

func TestFetchDesignFile_GithubURL(t *testing.T) {
	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)

	httpmock.RegisterResponder("GET", githubRawURL, httpmock.NewStringResponder(http.StatusOK, "github design content"))

	content, err := fetchDesignFile(githubBlobURL)
	require.NoError(t, err)
	assert.Equal(t, "github design content", string(content))

	port443BlobURL := "https://github.com:443/meshery/meshery/blob/master/designs/sample.yaml"
	port443Content, err := fetchDesignFile(port443BlobURL)
	require.NoError(t, err)
	assert.Equal(t, "github design content", string(port443Content))

	authedRawURL := githubRawURL + "?token=secret123"
	httpmock.RegisterResponder("GET", authedRawURL, httpmock.NewStringResponder(http.StatusOK, "authed raw content"))
	authedContent, err := fetchDesignFile(authedRawURL)
	require.NoError(t, err)
	assert.Equal(t, "authed raw content", string(authedContent))

	_, err = fetchDesignFile("https://github.com:8443/meshery/meshery/blob/master/sample.yaml")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "only github urls are supported")

	releaseAssetURL := "https://github.com/example/designs/releases/download/v1/design.yaml"
	redirectTargetURL := "https://objects.githubusercontent.com/github-production-release-asset/design.yaml"
	httpmock.RegisterResponder("GET", releaseAssetURL, func(req *http.Request) (*http.Response, error) {
		resp := httpmock.NewStringResponse(http.StatusFound, "")
		resp.Header.Set("Location", redirectTargetURL)
		return resp, nil
	})
	httpmock.RegisterResponder("GET", redirectTargetURL, httpmock.NewStringResponder(http.StatusOK, "release asset content"))

	assetContent, err := fetchDesignFile(releaseAssetURL)
	require.NoError(t, err)
	assert.Equal(t, "release asset content", string(assetContent))
}

func TestIsGithubReleaseAssetURL(t *testing.T) {
	assert.True(t, isGithubReleaseAssetURL("https://github.com/example/designs/releases/download/v1/design.yaml"))
	assert.True(t, isGithubReleaseAssetURL("https://github.com:443/example/designs/releases/download/v1/design.yaml"))
	assert.True(t, isGithubReleaseAssetURL("https://github.com/example/designs/releases/latest/download/design.yaml"))
	assert.False(t, isGithubReleaseAssetURL("https://github.com/example/designs/blob/main/releases/download/v1/design.yaml"))
	assert.False(t, isGithubReleaseAssetURL("https://github.com:8443/example/designs/releases/download/v1/design.yaml"))
	assert.False(t, isGithubReleaseAssetURL(githubBlobURL))
	assert.False(t, isGithubReleaseAssetURL(githubRawURL))
}

func TestIsGithubURL(t *testing.T) {
	assert.True(t, isGithubURL(githubBlobURL))
	assert.True(t, isGithubURL(githubRawURL))
	assert.False(t, isGithubURL("https://github.com.evil.com/meshery/design.yaml"))
	assert.False(t, isGithubURL("https://gitlab.com/meshery/design.yaml"))
	assert.False(t, isGithubURL("https://example.com/design.yaml"))
	assert.False(t, isGithubURL("not-a-url"))
}

func TestDesignFileName(t *testing.T) {
	assert.Equal(t, "design.yaml", designFileName("https://example.com/designs/design.yaml?token=secret&sig=123"))
	assert.Equal(t, "design.yaml", designFileName("https://example.com/?token=secret"))
	assert.Equal(t, "design.yaml", designFileName("https://example.com"))
	assert.Equal(t, "sample.yaml", designFileName("https://example.com/sample.yaml"))
	assert.Equal(t, "local.yaml", designFileName("designs/local.yaml"))
}
