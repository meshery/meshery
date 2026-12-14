package models

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// closeTrackingBody records how many times the response body was closed.
type closeTrackingBody struct {
	io.ReadCloser
	closed *atomic.Int32
}

func (b closeTrackingBody) Close() error {
	b.closed.Add(1)
	return b.ReadCloser.Close()
}

// closeTrackingTransport wraps every response body so a test can see whether
// the caller closed it.
type closeTrackingTransport struct {
	base      http.RoundTripper
	closed    *atomic.Int32
	responses *atomic.Int32
}

func (t closeTrackingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return resp, err
	}
	t.responses.Add(1)
	resp.Body = closeTrackingBody{ReadCloser: resp.Body, closed: t.closed}
	return resp, nil
}

func TestFetchCapabilitiesClosesResponseBody(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		wantErr bool
	}{
		{name: "ok", status: http.StatusOK, wantErr: false},
		{name: "not found", status: http.StatusNotFound, wantErr: true},
		{name: "internal server error", status: http.StatusInternalServerError, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{}`))
			}))
			t.Cleanup(remote.Close)

			var closed, responses atomic.Int32
			rp := newTestRemoteProvider(t, remote.URL)
			rp.requestHTTPClient = &http.Client{
				Transport: closeTrackingTransport{
					base:      http.DefaultTransport,
					closed:    &closed,
					responses: &responses,
				},
			}

			_, err := rp.fetchCapabilities(context.Background(), "test-token", true)
			if (err != nil) != tc.wantErr {
				t.Fatalf("fetchCapabilities error = %v, wantErr %v", err, tc.wantErr)
			}
			if got := responses.Load(); got != 1 {
				t.Fatalf("expected exactly one request to the remote, got %d", got)
			}
			if got := closed.Load(); got != 1 {
				t.Fatalf("response body was closed %d times, want 1", got)
			}
		})
	}
}
