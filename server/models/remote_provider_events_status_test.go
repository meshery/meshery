package models

import (
	stderrors "errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models/httputil"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
	"golang.org/x/oauth2"
)

// remoteEventCall is one of the remote provider's event calls, reduced to the
// error it returns. MarkAllEventsRead has its own tests in
// remote_provider_test.go.
type remoteEventCall struct {
	name string
	call func(provider *RemoteProvider, token string) error
}

func remoteEventCalls() []remoteEventCall {
	eventID := uuid.Must(uuid.NewV4())
	eventIDs := []*core.Uuid{&eventID}

	return []remoteEventCall{
		{"GetEvents", func(provider *RemoteProvider, token string) error {
			_, err := provider.GetEvents(token, &events.EventsFilter{}, 1, uuid.Nil, uuid.Nil)
			return err
		}},
		{"GetEventTypes", func(provider *RemoteProvider, token string) error {
			_, err := provider.GetEventTypes(token, uuid.Nil, uuid.Nil)
			return err
		}},
		{"UpdateEventStatus", func(provider *RemoteProvider, token string) error {
			return provider.UpdateEventStatus(token, eventID, "read")
		}},
		{"BulkUpdateEventStatus", func(provider *RemoteProvider, token string) error {
			return provider.BulkUpdateEventStatus(token, eventIDs, "read")
		}},
		{"BulkDeleteEvent", func(provider *RemoteProvider, token string) error {
			return provider.BulkDeleteEvent(token, eventIDs)
		}},
		{"DeleteEvent", func(provider *RemoteProvider, token string) error {
			return provider.DeleteEvent(token, eventID)
		}},
	}
}

func assertProviderStatusAndRetryAfter(t *testing.T, err error, wantStatus int, wantRetryAfter string) {
	t.Helper()
	if err == nil {
		t.Fatalf("call returned nil, want HTTP %d error", wantStatus)
	}
	if got := httputil.StatusForProviderError(err, 0); got != wantStatus {
		t.Errorf("provider status = %d, want %d", got, wantStatus)
	}
	if got, _ := httputil.ProviderRetryAfterSeconds(err); got != wantRetryAfter {
		t.Errorf("provider Retry-After = %q, want %q", got, wantRetryAfter)
	}
}

// Every event call of the remote provider returns an error that carries the
// provider's status, and for a 429 also the delay the provider asked for, so
// the handlers can answer with both.
func TestRemoteProviderEventCallsKeepFailureStatusAndRetryAfter(t *testing.T) {
	answers := []struct {
		name           string
		status         int
		retryAfter     string // Retry-After header the provider sends, "" for none
		wantRetryAfter string
	}{
		{"403", http.StatusForbidden, "", ""},
		{"429 with Retry-After", http.StatusTooManyRequests, "23", "23"},
		{"429 without Retry-After", http.StatusTooManyRequests, "", ""},
		// The delay is only kept for a 429, the one status whose response
		// must carry it.
		{"503 with Retry-After", http.StatusServiceUnavailable, "23", ""},
	}

	for _, call := range remoteEventCalls() {
		for _, answer := range answers {
			t.Run(call.name+"/"+answer.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					if answer.retryAfter != "" {
						w.Header().Set("Retry-After", answer.retryAfter)
					}
					w.WriteHeader(answer.status)
				}))
				defer server.Close()

				provider := newTestRemoteProvider(t, server.URL)
				provider.Capabilities = Capabilities{{Feature: PersistEvents, Endpoint: "/events"}}

				err := call.call(provider, "test-user-jwt")
				assertProviderStatusAndRetryAfter(t, err, answer.status, answer.wantRetryAfter)
			})
		}
	}
}

// An expired session reaches these calls another way: the provider answers
// 401, the token refresh fails, and DoRequest returns the refresh failure
// with its status and Retry-After. The calls must not drop them either.
func TestRemoteProviderEventCallsKeepRefreshFailureStatusAndRetryAfter(t *testing.T) {
	refreshAnswers := []struct {
		name           string
		status         int
		retryAfter     string
		wantRetryAfter string
	}{
		{"refresh 401", http.StatusUnauthorized, "", ""},
		{"refresh 429 with Retry-After", http.StatusTooManyRequests, "29", "29"},
	}

	for _, call := range remoteEventCalls() {
		for _, answer := range refreshAnswers {
			t.Run(call.name+"/"+answer.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != "/refresh" {
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					if answer.retryAfter != "" {
						w.Header().Set("Retry-After", answer.retryAfter)
					}
					w.WriteHeader(answer.status)
				}))
				defer server.Close()

				provider := newTestRemoteProvider(t, server.URL)
				provider.Capabilities = Capabilities{{Feature: PersistEvents, Endpoint: "/events"}}
				token := encodeTestToken(t, oauth2.Token{AccessToken: "expired", RefreshToken: "refreshable"})

				err := call.call(provider, token)
				assertProviderStatusAndRetryAfter(t, err, answer.status, answer.wantRetryAfter)
			})
		}
	}
}

// The two calls that read the response body must keep the status of a refusal
// even when that body is cut off. A cut-off 200 carries no failure status, so
// it stays without one.
func TestRemoteProviderEventReadsKeepStatusWhenBodyIsCutOff(t *testing.T) {
	answers := []struct {
		name           string
		status         int
		retryAfter     string
		wantStatus     int
		wantRetryAfter string
	}{
		{"403", http.StatusForbidden, "", http.StatusForbidden, ""},
		{"429 with Retry-After", http.StatusTooManyRequests, "23", http.StatusTooManyRequests, "23"},
		{"200", http.StatusOK, "", 0, ""},
	}

	for _, call := range remoteEventCalls() {
		if call.name != "GetEvents" && call.name != "GetEventTypes" {
			continue
		}
		for _, answer := range answers {
			t.Run(call.name+"/"+answer.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					if answer.retryAfter != "" {
						w.Header().Set("Retry-After", answer.retryAfter)
					}
					// Fewer bytes than announced: the server closes the
					// connection and the client's read ends in an error.
					w.Header().Set("Content-Length", "64")
					w.WriteHeader(answer.status)
					_, _ = w.Write([]byte(`{"data":`))
				}))
				defer server.Close()

				provider := newTestRemoteProvider(t, server.URL)
				provider.Capabilities = Capabilities{{Feature: PersistEvents, Endpoint: "/events"}}

				err := call.call(provider, "test-user-jwt")
				// The failure must be the cut-off read itself, not a later check.
				var readErr *mkerrors.Error
				if !stderrors.As(err, &readErr) || readErr.Code != ErrDataReadCode {
					t.Fatalf("error = %v, want the body read error %s", err, ErrDataReadCode)
				}
				assertProviderStatusAndRetryAfter(t, err, answer.wantStatus, answer.wantRetryAfter)
			})
		}
	}
}

// eofTrackingBody records whether the response body was read to its end.
type eofTrackingBody struct {
	io.ReadCloser
	sawEOF *atomic.Bool
}

func (b eofTrackingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		b.sawEOF.Store(true)
	}
	return n, err
}

// The four calls that change events never read the provider's answer. They
// must still read its body to the end and close it, whatever the provider
// answered: the transport only keeps a connection whose body was drained.
func TestRemoteProviderEventWritesDrainAndCloseTheResponseBody(t *testing.T) {
	answers := []struct {
		name   string
		status int
	}{
		{"200", http.StatusOK},
		{"403", http.StatusForbidden},
	}

	for _, call := range remoteEventCalls() {
		if call.name == "GetEvents" || call.name == "GetEventTypes" {
			continue
		}
		for _, answer := range answers {
			t.Run(call.name+"/"+answer.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(answer.status)
					_, _ = w.Write([]byte(`{"message":"an answer these calls never read"}`))
				}))
				defer server.Close()

				var sawEOF atomic.Bool
				var closed, responses atomic.Int32
				provider := newTestRemoteProvider(t, server.URL)
				provider.Capabilities = Capabilities{{Feature: PersistEvents, Endpoint: "/events"}}
				provider.requestHTTPClient = &http.Client{
					Transport: closeTrackingTransport{
						base: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
							resp, err := http.DefaultTransport.RoundTrip(req)
							if err == nil {
								resp.Body = eofTrackingBody{ReadCloser: resp.Body, sawEOF: &sawEOF}
							}
							return resp, err
						}),
						closed:    &closed,
						responses: &responses,
					},
				}

				err := call.call(provider, "test-user-jwt")
				if answer.status == http.StatusOK {
					if err != nil {
						t.Fatalf("call returned %v, want nil", err)
					}
				} else {
					assertProviderStatusAndRetryAfter(t, err, answer.status, "")
				}

				if got := responses.Load(); got != 1 {
					t.Fatalf("provider answered %d requests, want 1", got)
				}
				if !sawEOF.Load() {
					t.Error("response body was not read to its end")
				}
				if got := closed.Load(); got != 1 {
					t.Errorf("response body was closed %d times, want 1", got)
				}
			})
		}
	}
}
