package utils

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlatformHTTPClientHasBoundedTimeout(t *testing.T) {
	assert.Equal(t, 30*time.Second, platformHTTPClient.Timeout)
}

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
	require.Error(t, err)

	_, err = GetManifestTreeURL("v0.0.0")
	require.Error(t, err)
}
