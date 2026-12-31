package models

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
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

// The unauthenticated path builds its own http.Client with no Transport, so
// it goes through http.DefaultTransport. This test swaps it for the duration
// of the test, so it must not run in parallel.
func TestFetchCapabilitiesClosesResponseBodyWithoutToken(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		wantErr bool
	}{
		{name: "ok", status: http.StatusOK, wantErr: false},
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
			original := http.DefaultTransport
			http.DefaultTransport = closeTrackingTransport{
				base:      original,
				closed:    &closed,
				responses: &responses,
			}
			t.Cleanup(func() { http.DefaultTransport = original })

			rp := newTestRemoteProvider(t, remote.URL)
			_, err := rp.fetchCapabilities(context.Background(), "", true)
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

// http.Client discards a response when a RoundTripper returns one together
// with an error, so that combination cannot be produced through the client.
// readCapabilitiesResponse takes the response and the error directly, which
// lets this test cover it.
func TestReadCapabilitiesResponseClosesBodyWhenErrorComesWithResponse(t *testing.T) {
	var closed atomic.Int32
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body: closeTrackingBody{
			ReadCloser: io.NopCloser(strings.NewReader(`{}`)),
			closed:     &closed,
		},
	}

	rp := newTestRemoteProvider(t, "http://remote-provider.invalid")
	if _, err := rp.readCapabilitiesResponse(resp, errors.New("request failed"), ProviderProperties{}); err == nil {
		t.Fatal("expected an error when the request returned an error")
	}
	if got := closed.Load(); got != 1 {
		t.Fatalf("response body was closed %d times, want 1", got)
	}
}

func TestReadCapabilitiesResponseWithoutResponse(t *testing.T) {
	rp := newTestRemoteProvider(t, "http://remote-provider.invalid")
	if _, err := rp.readCapabilitiesResponse(nil, errors.New("connection refused"), ProviderProperties{}); err == nil {
		t.Fatal("expected an error when there is no response")
	}
}

// Both endpoints that load the capabilities answer a refused load with the
// remote provider's status and Retry-After. They answered every failure with 500.
func TestCapabilitiesFailureAnswersWithProviderStatus(t *testing.T) {
	endpoints := []struct {
		name string
		call func(*RemoteProvider, http.ResponseWriter)
	}{
		{"get provider capabilities", func(p *RemoteProvider, w http.ResponseWriter) {
			req := httptest.NewRequest(http.MethodGet, "/api/provider/capabilities", nil)
			p.GetProviderCapabilities(w, req.WithContext(context.WithValue(req.Context(), TokenCtxKey, "test-token")), "user")
		}},
		{"login callback", func(p *RemoteProvider, w http.ResponseWriter) {
			query := url.Values{"token": {"test-token"}, "session_cookie": {"s"}, "state": {"test-state"}}
			p.TokenHandler(w, newTokenHandlerRequest(query, "test-state"), false)
		}},
	}
	tests := []struct {
		name           string
		status         int
		retryAfter     string
		wantStatus     int
		wantRetryAfter string
	}{
		{"rate limited", http.StatusTooManyRequests, "7", http.StatusTooManyRequests, "7"},
		{"rate limited without a delay", http.StatusTooManyRequests, "", http.StatusTooManyRequests, "1"},
		{"forbidden", http.StatusForbidden, "", http.StatusForbidden, ""},
		{"a manifest that is not JSON", http.StatusOK, "", http.StatusInternalServerError, ""},
	}

	for _, ep := range endpoints {
		for _, tc := range tests {
			t.Run(ep.name+"/"+tc.name, func(t *testing.T) {
				remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if !strings.HasSuffix(r.URL.Path, "/capabilities") {
						return // the token introspection of the login callback
					}
					if tc.retryAfter != "" {
						w.Header().Set("Retry-After", tc.retryAfter)
					}
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte("not json"))
				}))
				t.Cleanup(remote.Close)

				rec := httptest.NewRecorder()
				ep.call(newTokenHandlerProvider(t, remote), rec)
				if rec.Code != tc.wantStatus {
					t.Fatalf("status = %d, want %d (body: %s)", rec.Code, tc.wantStatus, rec.Body.String())
				}
				if got := rec.Header().Get("Retry-After"); got != tc.wantRetryAfter {
					t.Errorf("Retry-After = %q, want %q", got, tc.wantRetryAfter)
				}
			})
		}
	}
}
