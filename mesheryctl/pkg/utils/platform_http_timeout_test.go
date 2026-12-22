package utils

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlatformHTTPClientHasBoundedTimeout(t *testing.T) {
	assert.Equal(t, 30*time.Second, platformHTTPClient.Timeout)
}

// Note: this test mutates package-level platformHTTPClient and githubBaseURL,
// so it must not be run with t.Parallel().
func TestListManifestsAndGetManifestTreeURLFailOnTimeout(t *testing.T) {
	unblock := make(chan struct{})
	t.Cleanup(func() { close(unblock) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-unblock:
		}
	}))
	t.Cleanup(srv.Close)

	prevClient := platformHTTPClient
	platformHTTPClient = &http.Client{Timeout: 50 * time.Millisecond}
	t.Cleanup(func() { platformHTTPClient = prevClient })

	prevGitHubBaseURL := githubBaseURL
	githubBaseURL = srv.URL
	t.Cleanup(func() { githubBaseURL = prevGitHubBaseURL })

	_, err := ListManifests(srv.URL)
	var listURLErr *url.Error
	require.ErrorAs(t, err, &listURLErr)
	assert.True(t, listURLErr.Timeout())

	_, err = GetManifestTreeURL("v0.0.0")
	var treeURLErr *url.Error
	require.ErrorAs(t, err, &treeURLErr)
	assert.True(t, treeURLErr.Timeout())
}
