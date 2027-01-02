package models

import (
	"net/http"

	"github.com/meshery/meshery/server/models/httputil"
)

// withRemoteResponseMetadata tags err with the backend's HTTP status and, for a
// 429, the backend's Retry-After, so the handler answers with that status and
// delay instead of a fixed one. A status below 400 is ignored, and a nil err
// or resp is returned as it is.
func withRemoteResponseMetadata(err error, resp *http.Response) error {
	if err == nil || resp == nil {
		return err
	}
	err = httputil.WithProviderStatus(err, resp.StatusCode)
	if resp.StatusCode == http.StatusTooManyRequests {
		err = httputil.WithProviderRetryAfter(err, resp.Header.Get("Retry-After"))
	}
	return err
}
