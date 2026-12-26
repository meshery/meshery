package design

import (
	"io"
	"os"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/require"
)

const (
	clustersConnectionsPath = "api/integrations/connections?kind=kubernetes&status=connected&pagesize=all"
	clustersContextsPath    = "api/system/kubernetes/contexts?pagesize=25&page=0"
	// clustersQuery targets the two clusters listed in
	// removal.connections.response.golden and removal.contexts.response.golden.
	clustersQuery = "contexts=east-context-id&contexts=west-context-id"
)

// clustersURLs mocks the two lists a command reads to resolve --contexts.
func clustersURLs(baseURL string) []utils.MockURL {
	return []utils.MockURL{
		{
			Method:       "GET",
			URL:          baseURL + "/" + clustersConnectionsPath,
			Response:     "removal.connections.response.golden",
			ResponseCode: 200,
		},
		{
			Method:       "GET",
			URL:          baseURL + "/" + clustersContextsPath,
			Response:     "removal.contexts.response.golden",
			ResponseCode: 200,
		},
	}
}

// mockClusters serves both cluster lists for commands that call it directly.
func mockClusters(t *testing.T, baseURL string) {
	t.Helper()
	for _, mock := range clustersURLs(baseURL) {
		httpmock.RegisterResponder(mock.Method, mock.URL, httpmock.NewStringResponder(mock.ResponseCode,
			utils.NewGoldenFile(t, mock.Response, "fixtures").Load()))
	}
}

// withStdin runs fn with input on stdin and returns what fn printed to stdout.
func withStdin(t *testing.T, input string, fn func()) string {
	t.Helper()

	stdinR, stdinW, err := os.Pipe()
	require.NoError(t, err)
	_, err = stdinW.WriteString(input)
	require.NoError(t, err)
	require.NoError(t, stdinW.Close())
	originalStdin := os.Stdin
	os.Stdin = stdinR
	t.Cleanup(func() {
		os.Stdin = originalStdin
		_ = stdinR.Close()
	})

	stdoutR, stdoutW, err := os.Pipe()
	require.NoError(t, err)
	originalStdout := os.Stdout
	os.Stdout = stdoutW

	fn()

	require.NoError(t, stdoutW.Close())
	os.Stdout = originalStdout
	printed, err := io.ReadAll(stdoutR)
	require.NoError(t, err)
	return string(printed)
}
