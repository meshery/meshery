package models

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshkit/database"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// A base URL containing a control character makes url.Parse fail. Before the
// guard, both shipping paths dereferenced the nil *url.URL and panicked instead
// of returning an error.
const malformedProviderBaseURL = "http://\x7f"
const unsupportedSchemeProviderBaseURL = "ftp://example.invalid"
const missingHostnameProviderBaseURL = "http://:8080"
const queryProviderBaseURL = "http://host.example?tenant=1"
const fragmentProviderBaseURL = "http://host.example#section"
const nonNumericPortProviderBaseURL = "http://host.example:not-a-port"
const outOfRangePortProviderBaseURL = "http://host.example:99999"
const emptyPortProviderBaseURL = "http://127.0.0.1:"

func TestShipResultsMalformedProviderBaseURLReturnsError(t *testing.T) {
	provider := &DefaultLocalProvider{
		ProviderBaseURL: malformedProviderBaseURL,
		Log:             newTestLogger(t),
	}

	var (
		resultID string
		err      error
	)
	require.NotPanics(t, func() {
		resultID, err = provider.shipResults(httptest.NewRequest(http.MethodPost, "/", nil), []byte(`{"id":"ignored"}`))
	})
	require.Error(t, err)
	assert.Equal(t, ErrUrlParseCode, meshkiterrors.GetCode(err))
	assert.Empty(t, resultID)
}

func TestPublishMetricsMalformedProviderBaseURLReturnsError(t *testing.T) {
	provider := &DefaultLocalProvider{
		ProviderBaseURL: malformedProviderBaseURL,
		Log:             newTestLogger(t),
	}

	var err error
	require.NotPanics(t, func() {
		err = provider.PublishMetrics("", &MesheryResult{Name: "metrics", Result: map[string]interface{}{"qps": 1.0}})
	})
	require.Error(t, err)
	assert.Equal(t, ErrUrlParseCode, meshkiterrors.GetCode(err))
}

func TestShipResultsUnsupportedSchemeReturnsUrlParseError(t *testing.T) {
	provider := &DefaultLocalProvider{
		ProviderBaseURL: unsupportedSchemeProviderBaseURL,
		Log:             newTestLogger(t),
	}

	_, err := provider.shipResults(httptest.NewRequest(http.MethodPost, "/", nil), []byte(`{"id":"ignored"}`))
	require.Error(t, err)
	assert.Equal(t, ErrUrlParseCode, meshkiterrors.GetCode(err))
}

func TestPublishMetricsUnsupportedSchemeReturnsUrlParseError(t *testing.T) {
	provider := &DefaultLocalProvider{
		ProviderBaseURL: unsupportedSchemeProviderBaseURL,
		Log:             newTestLogger(t),
	}

	err := provider.PublishMetrics("", &MesheryResult{Name: "metrics", Result: map[string]interface{}{"qps": 1.0}})
	require.Error(t, err)
	assert.Equal(t, ErrUrlParseCode, meshkiterrors.GetCode(err))
}

func TestShipResultsTransportFailureReturnsDoRequestError(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := remote.URL
	remote.Close()

	provider := &DefaultLocalProvider{
		ProviderBaseURL: closedURL,
		Log:             newTestLogger(t),
	}

	var (
		resultID string
		err      error
	)
	require.NotPanics(t, func() {
		resultID, err = provider.shipResults(httptest.NewRequest(http.MethodPost, "/", nil), []byte(`{"id":"ignored"}`))
	})
	require.Error(t, err)
	assert.Equal(t, ErrDoRequestCode, meshkiterrors.GetCode(err))
	assert.Empty(t, resultID)
}

func TestProviderShippingPathsRejectInvalidBaseURL(t *testing.T) {
	for _, tt := range []struct {
		name    string
		baseURL string
	}{
		{name: "missing hostname", baseURL: missingHostnameProviderBaseURL},
		{name: "query", baseURL: queryProviderBaseURL},
		{name: "fragment", baseURL: fragmentProviderBaseURL},
		{name: "non-numeric port", baseURL: nonNumericPortProviderBaseURL},
		{name: "out-of-range port", baseURL: outOfRangePortProviderBaseURL},
		{name: "empty port", baseURL: emptyPortProviderBaseURL},
	} {
		t.Run(tt.name, func(t *testing.T) {
			provider := &DefaultLocalProvider{
				ProviderBaseURL: tt.baseURL,
				Log:             newTestLogger(t),
			}

			_, err := provider.shipResults(httptest.NewRequest(http.MethodPost, "/", nil), []byte(`{"id":"ignored"}`))
			require.Error(t, err)
			assert.Equal(t, ErrUrlParseCode, meshkiterrors.GetCode(err))

			err = provider.PublishMetrics("", &MesheryResult{Name: "metrics", Result: map[string]interface{}{"qps": 1.0}})
			require.Error(t, err)
			assert.Equal(t, ErrUrlParseCode, meshkiterrors.GetCode(err))
		})
	}
}

func TestProviderShippingPathsAcceptCaseInsensitiveSchemes(t *testing.T) {
	tests := []struct {
		name   string
		scheme string
	}{
		{name: "uppercase HTTP", scheme: "HTTP"},
		{name: "mixed-case HTTP", scheme: "hTtP"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests := make(chan string, 2)
			remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests <- r.Method + " " + r.URL.Path
				if r.Method == http.MethodPost {
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"id":"result-id"}`))
				}
			}))
			defer remote.Close()

			baseURL := tt.scheme + strings.TrimPrefix(remote.URL, "http")
			provider := &DefaultLocalProvider{
				ProviderBaseURL: baseURL,
				Log:             newTestLogger(t),
			}

			_, err := provider.shipResults(httptest.NewRequest(http.MethodPost, "/", nil), []byte(`{"id":"ignored"}`))
			require.NoError(t, err)
			require.NoError(t, provider.PublishMetrics("", &MesheryResult{Name: "metrics", Result: map[string]interface{}{"qps": 1.0}}))

			assert.Equal(t, "POST /api/performance/results", <-requests)
			assert.Equal(t, "PUT /result/metrics", <-requests)
		})
	}
}

func TestProviderShippingURLNormalizesHTTPScheme(t *testing.T) {
	got, err := providerShippingURL("HtTpS://host.example", "result/metrics")
	require.NoError(t, err)
	assert.Equal(t, "https://host.example/result/metrics", got.String())
}

// Shipping is best effort: an unshippable result must still be persisted
// locally so it never disappears from the profile's results.
func TestPublishResultsUnshippableProviderStillPersistsLocally(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
	}{
		{name: "malformed URL", baseURL: malformedProviderBaseURL},
		{name: "unsupported scheme", baseURL: unsupportedSchemeProviderBaseURL},
		{name: "missing hostname", baseURL: missingHostnameProviderBaseURL},
		{name: "query", baseURL: queryProviderBaseURL},
		{name: "fragment", baseURL: fragmentProviderBaseURL},
		{name: "non-numeric port", baseURL: nonNumericPortProviderBaseURL},
		{name: "out-of-range port", baseURL: outOfRangePortProviderBaseURL},
		{name: "empty port", baseURL: emptyPortProviderBaseURL},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			require.NoError(t, err)
			require.NoError(t, db.AutoMigrate(&MesheryResult{}))

			preferences, err := NewMapPreferencePersister()
			require.NoError(t, err)

			provider := &DefaultLocalProvider{
				MapPreferencePersister: preferences,
				ProviderBaseURL:        tt.baseURL,
				ResultPersister:        &MesheryResultsPersister{DB: &database.Handler{DB: db}},
				Log:                    newTestLogger(t),
			}

			preference := NewDefaultPreference()
			preference.AnonymousPerfResults = true
			require.NoError(t, provider.WriteToPersister(LocalProviderUser().ID.String(), preference))

			var resultID string
			require.NotPanics(t, func() {
				resultID, err = provider.PublishResults(
					httptest.NewRequest(http.MethodPost, "/", nil),
					&MesheryResult{Name: "test", Result: map[string]interface{}{"qps": 1.0}},
					uuid.Must(uuid.NewV4()).String(),
				)
			})
			require.NoError(t, err)

			var saved int64
			require.NoError(t, db.Table("meshery_results").Where("id = ?", resultID).Count(&saved).Error)
			assert.Equal(t, int64(1), saved, "the result must be saved locally even when shipping fails")
		})
	}
}
