package models

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

func TestGetConnections_ErrorHandling(t *testing.T) {
	t.Run("returns error when reading 200 response body fails", func(t *testing.T) {
		p := newTestRemoteProvider(t, "http://127.0.0.1:9999")
		p.requestHTTPClient = &http.Client{
			Transport: connectionsRoundTripperFunc(func(_ *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       failingConnectionsReadCloser{},
					Header:     make(http.Header),
				}, nil
			}),
		}

		req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections", nil)
		res, err := p.GetConnections(req, "", 0, 10, "", "", "", nil, nil, nil, "")
		require.Error(t, err)
		require.Nil(t, res)
		require.Contains(t, err.Error(), "simulated connection body read failure")
	})

	t.Run("preserves status code when reading non-200 response body fails", func(t *testing.T) {
		p := newTestRemoteProvider(t, "http://127.0.0.1:9999")
		p.requestHTTPClient = &http.Client{
			Transport: connectionsRoundTripperFunc(func(_ *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusBadGateway,
					Body:       failingConnectionsReadCloser{},
					Header:     make(http.Header),
				}, nil
			}),
		}

		req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections", nil)
		res, err := p.GetConnections(req, "", 0, 10, "", "", "", nil, nil, nil, "")
		require.Error(t, err)
		require.Nil(t, res)
		require.Contains(t, err.Error(), "502")
		require.Contains(t, err.Error(), "simulated connection body read failure")
	})

	t.Run("returns error when response body is invalid JSON", func(t *testing.T) {
		p := newTestRemoteProvider(t, "http://127.0.0.1:9999")
		p.requestHTTPClient = &http.Client{
			Transport: connectionsRoundTripperFunc(func(_ *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader("{invalid")),
					Header:     make(http.Header),
				}, nil
			}),
		}

		req := httptest.NewRequest(http.MethodGet, "/api/integrations/connections", nil)
		res, err := p.GetConnections(req, "", 0, 10, "", "", "", nil, nil, nil, "")
		require.Error(t, err)
		require.Nil(t, res)
	})
}
