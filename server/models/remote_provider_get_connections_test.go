package models

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type failingConnectionsReadCloser struct{}

func (f failingConnectionsReadCloser) Read([]byte) (int, error) {
	return 0, errors.New("simulated connection body read failure")
}

func (f failingConnectionsReadCloser) Close() error {
	return nil
}

type connectionsRoundTripperFunc func(*http.Request) (*http.Response, error)

func (f connectionsRoundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newConnectionsTestProvider(t *testing.T, rt http.RoundTripper) (*RemoteProvider, *http.Request) {
	t.Helper()
	p := newTestRemoteProvider(t, "http://127.0.0.1:9999")
	p.Capabilities = Capabilities{
		{
			Feature:  PersistConnection,
			Endpoint: "/api/integrations/connections",
		},
	}
	p.requestHTTPClient = &http.Client{Transport: rt}

	req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections", nil)
	req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})
	return p, req
}

func TestGetConnections_PropagatesRequestContext(t *testing.T) {
	deadline := time.Now().Add(time.Minute)
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	defer cancel()

	var outboundDeadline time.Time
	var outboundErr error
	p, req := newConnectionsTestProvider(t, connectionsRoundTripperFunc(func(outbound *http.Request) (*http.Response, error) {
		outboundDeadline, _ = outbound.Context().Deadline()
		// Cancel while the request is in flight, before the transport returns.
		cancel()
		outboundErr = outbound.Context().Err()
		return nil, context.Canceled
	}))

	page, err := p.GetConnections(req.WithContext(ctx), "", 0, 10, "", "", "", nil, nil, nil, "")
	require.Error(t, err)
	require.Nil(t, page)
	require.ErrorIs(t, outboundErr, context.Canceled)
	require.True(t, outboundDeadline.Equal(deadline), "got deadline %v, want %v", outboundDeadline, deadline)
}

func TestGetConnections_ErrorHandling(t *testing.T) {
	t.Run("returns error when reading 200 response body fails", func(t *testing.T) {
		p, req := newConnectionsTestProvider(t, connectionsRoundTripperFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       failingConnectionsReadCloser{},
				Header:     make(http.Header),
			}, nil
		}))

		res, err := p.GetConnections(req, "", 0, 10, "", "", "", nil, nil, nil, "")
		require.Error(t, err)
		require.Nil(t, res)
		require.Contains(t, err.Error(), "simulated connection body read failure")
	})

	t.Run("preserves status code when reading non-200 response body fails", func(t *testing.T) {
		p, req := newConnectionsTestProvider(t, connectionsRoundTripperFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusBadGateway,
				Body:       failingConnectionsReadCloser{},
				Header:     make(http.Header),
			}, nil
		}))

		res, err := p.GetConnections(req, "", 0, 10, "", "", "", nil, nil, nil, "")
		require.Error(t, err)
		require.Nil(t, res)
		require.Contains(t, err.Error(), "502")
		require.Contains(t, err.Error(), "simulated connection body read failure")
	})

	t.Run("returns JSON syntax error when response body is invalid JSON", func(t *testing.T) {
		p, req := newConnectionsTestProvider(t, connectionsRoundTripperFunc(func(_ *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("{invalid")),
				Header:     make(http.Header),
			}, nil
		}))

		res, err := p.GetConnections(req, "", 0, 10, "", "", "", nil, nil, nil, "")
		require.Error(t, err)
		require.Nil(t, res)
		var syntaxErr *json.SyntaxError
		require.ErrorAs(t, err, &syntaxErr)
	})
}
