package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/httputil"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type fakeLoadTestProvider struct {
	*models.DefaultLocalProvider
}

func (f *fakeLoadTestProvider) GetPerformanceProfile(req *http.Request, profileID string) ([]byte, error) {
	profile := models.PerformanceProfile{
		Metadata: map[string]interface{}{},
	}
	return json.Marshal(profile)
}

type errorLoadTestProvider struct {
	*models.DefaultLocalProvider
	err error
}

func (e *errorLoadTestProvider) GetPerformanceProfile(req *http.Request, profileID string) ([]byte, error) {
	return nil, e.err
}

// TestErrParseBoolNilError verifies that ErrParseBool handles a nil error gracefully
// without panicking on err.Error().
func TestErrParseBoolNilError(t *testing.T) {
	err := ErrParseBool(nil, "sample-bool-field")
	if err == nil {
		t.Fatal("expected non-nil error from ErrParseBool, got nil")
	}
	if meshkiterrors.GetCode(err) != ErrParseBoolCode {
		t.Fatalf("expected code %s, got %s", ErrParseBoolCode, meshkiterrors.GetCode(err))
	}
}

func TestLoadTestBlankName(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	provider := &fakeLoadTestProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	tests := []struct {
		name string
		req  *http.Request
	}{
		{"query parameter", httptest.NewRequest(http.MethodGet, "/api/perf/profile/run?name=", nil)},
		{"SMP configuration", httptest.NewRequest(http.MethodPost, "/api/perf/profile/run", bytes.NewBufferString(`{"test":{"name":"","clients":[{"load_generator":"fortio"}]}}`))},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.LoadTestHandler(rec, tc.req, nil, nil, provider)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			var body struct {
				Code  string `json:"code"`
				Error string `json:"error"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			assert.Equal(t, ErrBlankNameCode, body.Code)
			assert.Contains(t, body.Error, "name field is blank")
		})
	}
}

// TestLoadTestMalformedInputIsBadRequest verifies that unparseable load test input returns 400.
func TestLoadTestMalformedInputIsBadRequest(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	provider := &fakeLoadTestProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	tests := []struct {
		name        string
		req         func() *http.Request
		code        string
		errContains string
	}{
		{
			name: "truncated JSON config",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, "/api/perf/profile/run", bytes.NewBufferString(`{"test": {"name": "x", `))
				r.Header.Set("Content-Type", "application/json")
				return r
			},
			code: models.ErrUnmarshalCode,
		},
		{
			name: "badly indented YAML config",
			req: func() *http.Request {
				return httptest.NewRequest(http.MethodPost, "/api/perf/profile/run", bytes.NewBufferString("test:\n  name: x\n   duration: 30s\n"))
			},
			code:        models.ErrUnmarshalCode,
			errContains: "yaml:",
		},
		{
			name: "query string with an invalid escape",
			req: func() *http.Request {
				return httptest.NewRequest(http.MethodGet, "/api/perf/profile/run?name=t&url=http://example.com&headers=%zz", nil)
			},
			code: ErrParseBoolCode,
		},
		{
			name: "headers that are not JSON",
			req: func() *http.Request {
				return httptest.NewRequest(http.MethodGet, "/api/perf/profile/run?name=t&url=example.com&headers=%7Bbad", nil)
			},
			code:        ErrParseBoolCode,
			errContains: "headers",
		},
		{
			name: "cookies that are not JSON",
			req: func() *http.Request {
				return httptest.NewRequest(http.MethodGet, "/api/perf/profile/run?name=t&url=example.com&cookies=%7Bbad", nil)
			},
			code:        ErrParseBoolCode,
			errContains: "cookies",
		},
		{
			name: "header value that is not a string",
			req: func() *http.Request {
				return httptest.NewRequest(http.MethodGet, "/api/perf/profile/run?name=t&url=example.com&headers=%7B%22a%22%3A1%7D", nil)
			},
			code:        ErrParseBoolCode,
			errContains: "headers",
		},
		{
			name: "headers is null",
			req: func() *http.Request {
				return httptest.NewRequest(http.MethodGet, "/api/perf/profile/run?name=t&url=example.com&headers=null", nil)
			},
			code:        ErrParseBoolCode,
			errContains: "headers",
		},
		{
			name: "cookies is null",
			req: func() *http.Request {
				return httptest.NewRequest(http.MethodGet, "/api/perf/profile/run?name=t&url=example.com&cookies=null", nil)
			},
			code:        ErrParseBoolCode,
			errContains: "cookies",
		},
		{
			name: "header value is null",
			req: func() *http.Request {
				return httptest.NewRequest(http.MethodGet, "/api/perf/profile/run?name=t&url=example.com&headers=%7B%22a%22%3Anull%7D", nil)
			},
			code:        ErrParseBoolCode,
			errContains: "headers",
		},
		{
			name: "cookie value is null",
			req: func() *http.Request {
				return httptest.NewRequest(http.MethodGet, "/api/perf/profile/run?name=t&url=example.com&cookies=%7B%22a%22%3Anull%7D", nil)
			},
			code:        ErrParseBoolCode,
			errContains: "cookies",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.LoadTestHandler(rec, tc.req(), nil, nil, provider)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			var body struct {
				Code  string `json:"code"`
				Error string `json:"error"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body), rec.Body.String())
			assert.Equal(t, tc.code, body.Code)
			if tc.errContains != "" {
				assert.Contains(t, rec.Body.String(), tc.errContains)
			}
		})
	}
}

// TestLoadTestHandlerInvalidURL verifies that LoadTestHandler returns HTTP 400 with
// ErrInvalidLTURLCode when supplied with a schemeless or relative URL, without panicking.
func TestLoadTestHandlerInvalidURL(t *testing.T) {
	testCases := []struct {
		name string
		url  string
	}{
		{
			name: "Schemeless URL",
			url:  "example.com",
		},
		{
			name: "Host and port without scheme",
			url:  "example.com:8080",
		},
		{
			name: "Relative Path",
			url:  "/relative/endpoint",
		},
		{
			name: "Empty URL",
			url:  "",
		},
		{
			name: "Malformed URL with parse error",
			url:  "http://[::1]:namedport",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{
				log: newTestLogger(t),
			}

			provider := &fakeLoadTestProvider{
				DefaultLocalProvider: &models.DefaultLocalProvider{},
			}

			req := httptest.NewRequest(http.MethodGet, "/api/perf/profile/run?name=test-test&url="+tc.url, nil)
			rec := httptest.NewRecorder()

			h.LoadTestHandler(rec, req, nil, nil, provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status 400 Bad Request, got %d. Body: %s", rec.Code, rec.Body.String())
			}

			var body struct {
				Code  string `json:"code"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("failed to decode response JSON: %v", err)
			}

			if body.Code != ErrInvalidLTURLCode {
				t.Fatalf("expected error code %s, got %s", ErrInvalidLTURLCode, body.Code)
			}
		})
	}
}

// TestLoadTestUsingSMPHandlerInvalidURL verifies that LoadTestUsingSMPHandler rejects
// non-absolute or malformed URLs in the SMP performance configuration with HTTP 400.
func TestLoadTestUsingSMPHandlerInvalidURL(t *testing.T) {
	testCases := []struct {
		name string
		urls []string
	}{
		{
			name: "Schemeless URL",
			urls: []string{"example.com"},
		},
		{
			name: "Host and port without scheme",
			urls: []string{"example.com:8080"},
		},
		{
			name: "Malformed URL with parse error",
			urls: []string{"http://[::1]:namedport"},
		},
		{
			name: "Invalid URL after a valid endpoint",
			urls: []string{"https://meshery.io", "/relative/endpoint"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			h := &Handler{
				log: newTestLogger(t),
			}

			rawJSON := map[string]interface{}{
				"test": map[string]interface{}{
					"name":     "test-smp",
					"duration": "1s",
					"clients": []map[string]interface{}{
						{
							"endpointUrls": tc.urls,
						},
					},
				},
			}

			payloadBytes, err := json.Marshal(rawJSON)
			if err != nil {
				t.Fatalf("failed to marshal SMP config: %v", err)
			}

			req := httptest.NewRequest(http.MethodPost, "/api/perf/profile/run", bytes.NewReader(payloadBytes))
			rec := httptest.NewRecorder()
			provider := &fakeLoadTestProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}

			h.LoadTestUsingSMPHandler(rec, req, nil, nil, provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status 400 Bad Request, got %d. Body: %s", rec.Code, rec.Body.String())
			}

			var body struct {
				Code  string `json:"code"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("failed to decode response JSON: %v", err)
			}

			if body.Code != ErrInvalidLTURLCode {
				t.Fatalf("expected error code %s, got %s", ErrInvalidLTURLCode, body.Code)
			}
		})
	}
}

func TestBuildLoadTestTargetsIncludesEveryClientAndEndpoint(t *testing.T) {
	var perfTest models.PerformanceTestConfigFile
	err := json.Unmarshal([]byte(`{
		"test": {
			"name": "multi-client",
			"duration": "1s",
			"clients": [
				{"connections": 3, "rps": 7, "endpointUrls": ["https://one.example", "https://two.example"]},
				{"connections": 5, "rps": 11, "endpointUrls": ["https://three.example"]}
			]
		}
	}`), &perfTest)
	require.NoError(t, err)

	targets, err := buildLoadTestTargets(&perfTest, &models.LoadTestOptions{
		Duration:      time.Second,
		LoadGenerator: models.FortioLG,
	})
	require.NoError(t, err)
	require.Len(t, targets, 3)

	assert.Equal(t, 0, targets[0].clientIndex)
	assert.Equal(t, "https://one.example", targets[0].options.URL)
	assert.Equal(t, 3, targets[0].options.HTTPNumThreads)
	assert.Equal(t, float64(7), targets[0].options.HTTPQPS)
	assert.Equal(t, 0, targets[1].clientIndex)
	assert.Equal(t, "https://two.example", targets[1].options.URL)
	assert.Equal(t, 1, targets[2].clientIndex)
	assert.Equal(t, "https://three.example", targets[2].options.URL)
	assert.Equal(t, 5, targets[2].options.HTTPNumThreads)
	assert.Equal(t, float64(11), targets[2].options.HTTPQPS)
}

func TestBuildLoadTestTargetsRejectsInvalidEndpointFromLaterClient(t *testing.T) {
	var perfTest models.PerformanceTestConfigFile
	err := json.Unmarshal([]byte(`{
		"test": {
			"name": "multi-client",
			"clients": [
				{"endpointUrls": ["https://one.example"]},
				{"endpointUrls": ["/invalid"]}
			]
		}
	}`), &perfTest)
	require.NoError(t, err)

	_, err = buildLoadTestTargets(&perfTest, &models.LoadTestOptions{})
	require.Error(t, err)
	invalidURL, ok := err.(invalidLoadTestEndpointError)
	require.True(t, ok)
	assert.Equal(t, "/invalid", invalidURL.endpoint)
}

func TestBuildLoadTestTargetsRejectsClientWithoutEndpoints(t *testing.T) {
	var perfTest models.PerformanceTestConfigFile
	err := json.Unmarshal([]byte(`{
		"test": {
			"name": "multi-client",
			"clients": [
				{"endpointUrls": ["https://one.example"]},
				{"connections": 2}
			]
		}
	}`), &perfTest)
	require.NoError(t, err)

	_, err = buildLoadTestTargets(&perfTest, &models.LoadTestOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "client 2")
}

// mockLoadTestProvider provides configurable performance profile responses for unit tests.
type mockLoadTestProvider struct {
	models.Provider
	profileData []byte
	profileErr  error
}

// GetPerformanceProfile returns mock performance profile bytes or configured error.
func (m *mockLoadTestProvider) GetPerformanceProfile(_ *http.Request, _ string) ([]byte, error) {
	if m.profileErr != nil {
		return nil, m.profileErr
	}
	return m.profileData, nil
}

// TestLoadTestHandler_CertificateTempFileCleanedUpOnExit verifies that temporary certificate
// files created when cert=true are properly closed and unlinked upon handler exit.
func TestLoadTestHandler_CertificateTempFileCleanedUpOnExit(t *testing.T) {
	certContent := "-----BEGIN CERTIFICATE-----\ntest-cert-data\n-----END CERTIFICATE-----"
	profile := models.PerformanceProfile{
		Name: "test-profile",
		Metadata: map[string]interface{}{
			"ca_certificate": map[string]interface{}{
				"name": "meshery-test-ca.crt",
				"file": certContent,
			},
		},
	}
	profileBytes, err := json.Marshal(profile)
	require.NoError(t, err)

	provider := &mockLoadTestProvider{profileData: profileBytes}
	h := &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}

	profileID := uuid.Must(uuid.NewV4()).String()
	req := httptest.NewRequest(http.MethodPost, "/api/perf/profile/"+profileID+"/run?cert=true&name=test-run&url=:", nil)
	req = mux.SetURLVars(req, map[string]string{
		"id": profileID,
	})
	rec := httptest.NewRecorder()

	h.LoadTestHandler(rec, req, nil, nil, provider)

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), ErrInvalidLTURLCode)

	// Verify that any temp certificate created with pattern "meshery-test-ca-*.crt" was deleted
	tempDir := os.TempDir()
	matches, err := filepath.Glob(filepath.Join(tempDir, "meshery-test-ca-*.crt"))
	require.NoError(t, err)
	assert.Empty(t, matches, "expected temporary certificate file to be removed upon handler exit")
}

// TestLoadTestHandler_CertificateInvalidFile_NoPanic ensures LoadTestHandler returns HTTP 400
// without panicking when certificate file data is not a string, and cleans up any temp files.
func TestLoadTestHandler_CertificateInvalidFile_NoPanic(t *testing.T) {
	testCases := []struct {
		name     string
		fileData interface{}
	}{
		{
			name:     "nil file data",
			fileData: nil,
		},
		{
			name:     "integer file data",
			fileData: 12345,
		},
		{
			name:     "map file data",
			fileData: map[string]interface{}{"key": "value"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			profile := models.PerformanceProfile{
				Name: "test-profile",
				Metadata: map[string]interface{}{
					"ca_certificate": map[string]interface{}{
						"name": "meshery-panic-test.crt",
						"file": tc.fileData,
					},
				},
			}
			profileBytes, err := json.Marshal(profile)
			require.NoError(t, err)

			provider := &mockLoadTestProvider{profileData: profileBytes}
			h := &Handler{
				config: &models.HandlerConfig{},
				log:    newTestLogger(t),
			}

			profileID := uuid.Must(uuid.NewV4()).String()
			req := httptest.NewRequest(http.MethodPost, "/api/perf/profile/"+profileID+"/run?cert=true&name=test-run&url=:", nil)
			req = mux.SetURLVars(req, map[string]string{
				"id": profileID,
			})
			rec := httptest.NewRecorder()

			// Must not panic on invalid type assertion
			assert.NotPanics(t, func() {
				h.LoadTestHandler(rec, req, nil, nil, provider)
			})

			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Contains(t, rec.Body.String(), ErrCreateFileCode)

			// Verify temp file is cleaned up
			tempDir := os.TempDir()
			matches, err := filepath.Glob(filepath.Join(tempDir, "meshery-panic-test-*.crt"))
			require.NoError(t, err)
			assert.Empty(t, matches, "expected temporary certificate file to be removed even on error")
		})
	}
}

// TestLoadTestHandler_CertificateNameEdgeCases_NoPanic ensures LoadTestHandler does not panic
// when ca_certificate.name lacks an extension, is empty, or contains multi-byte UTF-8 characters.
func TestLoadTestHandler_CertificateNameEdgeCases_NoPanic(t *testing.T) {
	testCases := []struct {
		name     string
		certName string
	}{
		{
			name:     "filename without extension",
			certName: "meshery-noext-test-ca",
		},
		{
			name:     "empty filename",
			certName: "",
		},
		{
			name:     "UTF-8 filename with dot",
			certName: "meshery-café-test.crt",
		},
		{
			name:     "path traversal filename stripped to base name",
			certName: "../../evil.crt",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			t.Setenv("TMP", tmp)
			t.Setenv("TEMP", tmp)

			profile := models.PerformanceProfile{
				Name: "test-profile",
				Metadata: map[string]interface{}{
					"ca_certificate": map[string]interface{}{
						"name": tc.certName,
						"file": "-----BEGIN CERTIFICATE-----\ntest\n-----END CERTIFICATE-----",
					},
				},
			}
			profileBytes, err := json.Marshal(profile)
			require.NoError(t, err)

			provider := &mockLoadTestProvider{profileData: profileBytes}
			h := &Handler{
				config: &models.HandlerConfig{},
				log:    newTestLogger(t),
			}

			profileID := uuid.Must(uuid.NewV4()).String()
			req := httptest.NewRequest(http.MethodPost, "/api/perf/profile/"+profileID+"/run?cert=true&name=test-run&url=:", nil)
			req = mux.SetURLVars(req, map[string]string{
				"id": profileID,
			})
			rec := httptest.NewRecorder()

			assert.NotPanics(t, func() {
				h.LoadTestHandler(rec, req, nil, nil, provider)
			})

			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Contains(t, rec.Body.String(), ErrInvalidLTURLCode)

			entries, err := os.ReadDir(tmp)
			require.NoError(t, err)
			assert.Empty(t, entries, "expected temporary certificate file to be removed upon handler exit")
		})
	}
}

// TestLoadTestHandler_CertificateUnsetParam_DoesNotCreateTempFile confirms that requests
// without the cert=true query parameter allocate zero temporary certificate files.
func TestLoadTestHandler_CertificateUnsetParam_DoesNotCreateTempFile(t *testing.T) {
	profile := models.PerformanceProfile{
		Name: "test-profile",
		Metadata: map[string]interface{}{
			"ca_certificate": map[string]interface{}{
				"name": "meshery-nocert-test.crt",
				"file": "some-cert",
			},
		},
	}
	profileBytes, err := json.Marshal(profile)
	require.NoError(t, err)

	provider := &mockLoadTestProvider{profileData: profileBytes}
	h := &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}

	// Request without cert=true param
	profileID := uuid.Must(uuid.NewV4()).String()
	req := httptest.NewRequest(http.MethodPost, "/api/perf/profile/"+profileID+"/run?name=test-run&url=:", nil)
	req = mux.SetURLVars(req, map[string]string{
		"id": profileID,
	})
	rec := httptest.NewRecorder()

	assert.NotPanics(t, func() {
		h.LoadTestHandler(rec, req, nil, nil, provider)
	})

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), ErrInvalidLTURLCode)

	tempDir := os.TempDir()
	matches, err := filepath.Glob(filepath.Join(tempDir, "meshery-nocert-test-*.crt"))
	require.NoError(t, err)
	assert.Empty(t, matches)
}

// TestLoadTestHandler_ClientDisconnect_NoPanic verifies that when a client cancels or disconnects
// mid-stream during an active performance test, loadTestHelperHandler exits cleanly without
// panicking on a closed channel or leaking background producer/consumer goroutines (Issue #18503).
func TestLoadTestHandler_ClientDisconnect_NoPanic(t *testing.T) {
	t.Run("MidStreamClientDisconnect", func(t *testing.T) {
		var once sync.Once
		clientCtx, cancelClient := context.WithCancel(context.Background())
		defer cancelClient()

		// Target server simulates the service under load.
		// When Fortio issues its first request, we cancel the client request context
		// to simulate the client closing their browser tab mid-test.
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			once.Do(func() {
				cancelClient()
			})
			w.WriteHeader(http.StatusOK)
		}))
		defer target.Close()

		profile, err := json.Marshal(models.PerformanceProfile{
			Name:     "client-disconnect-profile",
			Metadata: map[string]interface{}{},
		})
		require.NoError(t, err)

		provider := &savedProfileProvider{profile: profile}
		h := &Handler{
			config: &models.HandlerConfig{},
			log:    newTestLogger(t),
		}

		query := url.Values{
			"name": {"disconnect-midstream-test"},
			"url":  {target.URL},
			"t":    {"1"},
			"dur":  {"s"},
			"c":    {"1"},
			"qps":  {"5"},
		}
		profileID := uuid.Must(uuid.NewV4()).String()
		req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/"+profileID+"/run?"+query.Encode(), nil).WithContext(clientCtx)
		req = mux.SetURLVars(req, map[string]string{"id": profileID})
		rec := httptest.NewRecorder()

		assert.NotPanics(t, func() {
			h.LoadTestHandler(rec, req, &models.Preference{}, &models.User{}, provider)
		})

		// Give background producer and consumer goroutines time to complete Fortio run
		// and finish draining before closing target server
		time.Sleep(1200 * time.Millisecond)
	})

	t.Run("PreCancelledClientContext", func(t *testing.T) {
		clientCtx, cancelClient := context.WithCancel(context.Background())
		cancelClient() // Already cancelled before request handler executes

		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer target.Close()

		profile, err := json.Marshal(models.PerformanceProfile{
			Name:     "client-precancel-profile",
			Metadata: map[string]interface{}{},
		})
		require.NoError(t, err)

		provider := &savedProfileProvider{profile: profile}
		h := &Handler{
			config: &models.HandlerConfig{},
			log:    newTestLogger(t),
		}

		query := url.Values{
			"name": {"disconnect-precancel-test"},
			"url":  {target.URL},
			"t":    {"1"},
			"dur":  {"s"},
			"c":    {"1"},
			"qps":  {"5"},
		}
		profileID := uuid.Must(uuid.NewV4()).String()
		req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/"+profileID+"/run?"+query.Encode(), nil).WithContext(clientCtx)
		req = mux.SetURLVars(req, map[string]string{"id": profileID})
		rec := httptest.NewRecorder()

		assert.NotPanics(t, func() {
			h.LoadTestHandler(rec, req, &models.Preference{}, &models.User{}, provider)
		})

		time.Sleep(1200 * time.Millisecond)
	})

	t.Run("RealHTTPServerDisconnect", func(t *testing.T) {
		profile, err := json.Marshal(models.PerformanceProfile{
			Name:     "client-disconnect-realhttp-profile",
			Metadata: map[string]interface{}{},
		})
		require.NoError(t, err)

		provider := &savedProfileProvider{profile: profile}
		h := &Handler{
			config: &models.HandlerConfig{},
			log:    newTestLogger(t),
		}

		profileID := uuid.Must(uuid.NewV4()).String()

		var once sync.Once
		clientCtx, cancelClient := context.WithCancel(context.Background())
		defer cancelClient()

		targetHit := make(chan struct{})

		// Target server simulates the destination under load.
		// Signals targetHit on the first request so the test can order client cancellation
		// after http.DefaultClient.Do has successfully received response headers.
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			once.Do(func() {
				close(targetHit)
			})
			w.WriteHeader(http.StatusOK)
		}))
		defer target.Close()

		// Host LoadTestHandler on a real HTTP server to verify the net/http ResponseWriter
		// lifecycle does not encounter writes after handler return on disconnect.
		handlerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			req = mux.SetURLVars(req, map[string]string{"id": profileID})
			h.LoadTestHandler(w, req, &models.Preference{}, &models.User{}, provider)
		}))
		defer handlerServer.Close()

		query := url.Values{
			"name": {"disconnect-realhttp-test"},
			"url":  {target.URL},
			"t":    {"1"},
			"dur":  {"s"},
			"c":    {"1"},
			"qps":  {"5"},
		}

		req, err := http.NewRequestWithContext(clientCtx, http.MethodGet, handlerServer.URL+"/api/user/performance/profiles/"+profileID+"/run?"+query.Encode(), nil)
		require.NoError(t, err)

		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		require.NotNil(t, resp)
		assert.Equal(t, http.StatusOK, resp.StatusCode)
		defer func() {
			_ = resp.Body.Close()
		}()

		// Wait until Fortio is actively making requests to the target server after Do returns headers,
		// then cancel the client context mid-stream.
		select {
		case <-targetHit:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for target to receive request")
		}
		cancelClient()

		// Wait for Fortio and background draining to finish cleanly
		time.Sleep(1200 * time.Millisecond)
	})
}

func TestLoadTestHandler_InvalidProfileID(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	provider := &fakeLoadTestProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}

	req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/not-a-valid-uuid/run?name=test&url=http://example.com", nil)
	req = mux.SetURLVars(req, map[string]string{"id": "not-a-valid-uuid"})
	rec := httptest.NewRecorder()

	h.LoadTestHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for invalid profile id; body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), models.ErrInvalidUUIDValueCode) {
		t.Errorf("expected error body to contain %s, got: %s", models.ErrInvalidUUIDValueCode, rec.Body.String())
	}
}

func TestLoadTestHandler_NilProfileID(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	provider := &fakeLoadTestProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}

	nilID := uuid.Nil.String()
	req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/"+nilID+"/run?name=test&url=http://example.com", nil)
	req = mux.SetURLVars(req, map[string]string{"id": nilID})
	rec := httptest.NewRecorder()

	h.LoadTestHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 for nil profile id; body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), models.ErrInvalidUUIDValueCode) {
		t.Errorf("expected error body to contain %s, got: %s", models.ErrInvalidUUIDValueCode, rec.Body.String())
	}
}

func TestLoadTestHandler_InvalidProfileIDRejectedBeforeSMPDispatch(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	provider := &fakeLoadTestProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	smpBody := `{"test":{"name":"smp-test","duration":"1s","clients":[{"endpointUrls":["http://example.com"]}]}}`

	for _, tc := range []struct {
		name string
		id   string
	}{
		{"malformed UUID with SMP body", "not-a-valid-uuid"},
		{"zero UUID with SMP body", uuid.Nil.String()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/user/performance/profiles/"+tc.id+"/run", bytes.NewBufferString(smpBody))
			req = mux.SetURLVars(req, map[string]string{"id": tc.id})
			rec := httptest.NewRecorder()

			h.LoadTestHandler(rec, req, nil, nil, provider)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 before SMP dispatch; body: %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), models.ErrInvalidUUIDValueCode) {
				t.Errorf("expected error body to contain %s, got: %s", models.ErrInvalidUUIDValueCode, rec.Body.String())
			}
		})
	}

	// Preserve body-based SMP dispatch when profileID is empty.
	t.Run("empty profile ID still dispatches to SMP handler", func(t *testing.T) {
		invalidURLBody := `{"test":{"name":"smp-test","duration":"1s","clients":[{"endpointUrls":["example.com"]}]}}`
		req := httptest.NewRequest(http.MethodPost, "/api/perf/profile/run", bytes.NewBufferString(invalidURLBody))
		rec := httptest.NewRecorder()

		h.LoadTestHandler(rec, req, nil, nil, provider)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 from SMP handler; body: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), ErrInvalidLTURLCode) {
			t.Errorf("expected error body to contain %s (proving SMP dispatch ran), got: %s", ErrInvalidLTURLCode, rec.Body.String())
		}
	})
}

func TestLoadTestHandler_NotFoundProfileID(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	testUUID := uuid.Must(uuid.NewV4()).String()

	tests := []struct {
		name string
		err  error
	}{
		{"gorm record not found", gorm.ErrRecordNotFound},
		{"meshkit result not found", models.ErrResultNotFound(fmt.Errorf("profile not found"))},
		{"provider 404 status", httputil.WithProviderStatus(fmt.Errorf("remote profile not found"), http.StatusNotFound)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provider := &errorLoadTestProvider{
				DefaultLocalProvider: &models.DefaultLocalProvider{},
				err:                  tc.err,
			}

			req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/"+testUUID+"/run?name=test&url=http://example.com", nil)
			req = mux.SetURLVars(req, map[string]string{"id": testUUID})
			rec := httptest.NewRecorder()

			h.LoadTestHandler(rec, req, nil, nil, provider)

			if rec.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404 for not found profile; body: %s", rec.Code, rec.Body.String())
			}

			var body struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("failed to decode response JSON: %v; body: %s", err, rec.Body.String())
			}
			if body.Code != models.ErrResultNotFoundCode {
				t.Errorf("code = %q, want %q; body: %s", body.Code, models.ErrResultNotFoundCode, rec.Body.String())
			}
		})
	}
}

func TestLoadTestHandler_NilProvider(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}

	testUUID := uuid.Must(uuid.NewV4()).String()
	req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/"+testUUID+"/run?name=test&url=http://example.com", nil)
	req = mux.SetURLVars(req, map[string]string{"id": testUUID})
	rec := httptest.NewRecorder()

	h.LoadTestHandler(rec, req, nil, nil, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 for nil provider; body: %s", rec.Code, rec.Body.String())
	}
	assert.Contains(t, rec.Body.String(), ErrNilProviderCode)
}

func TestLoadTestUsingSMPHandler_NilProvider(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}

	req := httptest.NewRequest(http.MethodPost, "/api/perf/profile/run", bytes.NewBufferString(`{"test":{"name":"smp-test","clients":[{"endpointUrls":["http://example.com"]}]}}`))
	rec := httptest.NewRecorder()

	h.LoadTestUsingSMPHandler(rec, req, nil, nil, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 for nil provider; body: %s", rec.Code, rec.Body.String())
	}
	assert.Contains(t, rec.Body.String(), ErrNilProviderCode)
}

func TestLoadTestHandler_NilLogger_DoesNotPanic(t *testing.T) {
	h := &Handler{log: nil}
	provider := &fakeLoadTestProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}

	// Test 1: Invalid URL error path with nil logger
	req := httptest.NewRequest(http.MethodGet, "/api/perf/profile/run?name=test&url=invalid-url", nil)
	rec := httptest.NewRecorder()
	require.NotPanics(t, func() {
		h.LoadTestHandler(rec, req, nil, nil, provider)
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Test 2: Invalid profile ID path with nil logger
	req = httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/invalid-id/run?name=test&url=http://example.com", nil)
	req = mux.SetURLVars(req, map[string]string{"id": "invalid-id"})
	rec = httptest.NewRecorder()
	require.NotPanics(t, func() {
		h.LoadTestHandler(rec, req, nil, nil, provider)
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Test 3: Blank name error path with nil logger
	req = httptest.NewRequest(http.MethodGet, "/api/perf/profile/run?name=", nil)
	rec = httptest.NewRecorder()
	require.NotPanics(t, func() {
		h.LoadTestHandler(rec, req, nil, nil, provider)
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestGetSMPServiceMeshes_NilRegistryManager(t *testing.T) {
	h := &Handler{
		log:             newTestLogger(t),
		registryManager: nil,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/perf/service-mesh", nil)
	rec := httptest.NewRecorder()

	require.NotPanics(t, func() {
		h.GetSMPServiceMeshes(rec, req, nil, nil, nil)
	})
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Body.String(), ErrRetrieveDataCode)
}

func TestGetSMPServiceMeshes_NilReceiverAndLogger_DoesNotPanic(t *testing.T) {
	var nilH *Handler
	h := &Handler{
		log:             nil,
		registryManager: nil,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/perf/service-mesh", nil)
	for _, tc := range []*Handler{nilH, h} {
		rec := httptest.NewRecorder()
		require.NotPanics(t, func() {
			tc.GetSMPServiceMeshes(rec, req, nil, nil, nil)
		})
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
		assert.Contains(t, rec.Body.String(), ErrRetrieveDataCode)
	}
}

func TestLoadTestHandlerInvalidQueryParams(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	provider := &fakeLoadTestProvider{DefaultLocalProvider: &models.DefaultLocalProvider{}}
	tests := []struct {
		name string
		url  string
	}{
		{
			name: "non-numeric t",
			url:  "/api/perf/profile/run?name=test&url=https://example.com&t=abc",
		},
		{
			name: "non-numeric c",
			url:  "/api/perf/profile/run?name=test&url=https://example.com&c=xyz",
		},
		{
			name: "duration overflow",
			url:  "/api/perf/profile/run?name=test&url=https://example.com&t=9223372037&dur=s",
		},
		{
			name: "duration overflow minutes",
			url:  "/api/perf/profile/run?name=test&url=https://example.com&t=153722868&dur=m",
		},
		{
			name: "duration overflow hours",
			url:  "/api/perf/profile/run?name=test&url=https://example.com&t=2562048&dur=h",
		},
		{
			name: "non-numeric qps",
			url:  "/api/perf/profile/run?name=test&url=https://example.com&qps=abc",
		},
		{
			name: "NaN qps",
			url:  "/api/perf/profile/run?name=test&url=https://example.com&qps=NaN",
		},
		{
			name: "unsigned Inf qps",
			url:  "/api/perf/profile/run?name=test&url=https://example.com&qps=Inf",
		},
		{
			name: "Infinity qps",
			url:  "/api/perf/profile/run?name=test&url=https://example.com&qps=Infinity",
		},
		{
			name: "positive Inf qps",
			url:  "/api/perf/profile/run?name=test&url=https://example.com&qps=%2BInf",
		},
		{
			name: "negative Inf qps",
			url:  "/api/perf/profile/run?name=test&url=https://example.com&qps=-Inf",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.url, nil)
			rec := httptest.NewRecorder()
			h.LoadTestHandler(rec, req, nil, nil, provider)
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			var body struct {
				Code string `json:"code"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
			assert.Equal(t, ErrParseBoolCode, body.Code)
		})
	}
}

func TestLoadTestHandlerPreservesDefaultQueryParams(t *testing.T) {
	tests := []struct {
		name  string
		query url.Values
	}{
		{
			name: "omitted t c dur qps use defaults",
			query: url.Values{
				"name": {"defaults-omitted"},
			},
		},
		{
			name: "non-positive t c qps clamp to defaults",
			query: url.Values{
				"name": {"defaults-clamped"},
				"t":    {"0"},
				"c":    {"-1"},
				"qps":  {"-5"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			target := &methodRecorder{methods: map[string]bool{}}
			srv := httptest.NewServer(target)
			defer srv.Close()

			profile, err := json.Marshal(models.PerformanceProfile{
				Name:     "defaults-profile",
				Metadata: map[string]interface{}{},
			})
			require.NoError(t, err)

			h := &Handler{
				config: &models.HandlerConfig{},
				log:    newTestLogger(t),
			}
			query := url.Values{}
			for k, v := range tc.query {
				query[k] = v
			}
			query.Set("url", srv.URL)

			profileID := uuid.Must(uuid.NewV4()).String()
			req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/"+profileID+"/run?"+query.Encode(), nil)
			req = mux.SetURLVars(req, map[string]string{"id": profileID})
			rec := httptest.NewRecorder()

			h.LoadTestHandler(rec, req, &models.Preference{}, &models.User{}, &savedProfileProvider{profile: profile})

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")
			assert.Contains(t, rec.Body.String(), `"status":"success"`)
			assert.Equal(t, []string{http.MethodGet}, target.seen())
		})
	}
}

type blockingPublishProvider struct {
	savedProfileProvider
	onPublish func(req *http.Request, result *models.MesheryResult)
}

func (p *blockingPublishProvider) PublishResults(req *http.Request, result *models.MesheryResult, _ string) (string, error) {
	if p.onPublish != nil {
		p.onPublish(req, result)
	}
	return uuid.Must(uuid.NewV4()).String(), nil
}

type closeTrackingReadCloser struct {
	io.Reader
	closed atomic.Bool
}

func (c *closeTrackingReadCloser) Close() error {
	c.closed.Store(true)
	return nil
}

type nonFlusherResponseWriter struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (w *nonFlusherResponseWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *nonFlusherResponseWriter) WriteHeader(statusCode int) {
	w.status = statusCode
}

func (w *nonFlusherResponseWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.body.Write(b)
}

func TestLoadTestHandler_ClientDisconnect_PreservesCACertUntilWorkerCompletes(t *testing.T) {
	tlsTarget := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer tlsTarget.Close()

	caPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: tlsTarget.Certificate().Raw,
	}))

	tmpDir := t.TempDir()
	t.Setenv("TMPDIR", tmpDir)

	certPrefix := "disconnect-ca-lifetime-"
	profile, err := json.Marshal(models.PerformanceProfile{
		Name: "disconnect-tls-profile",
		Metadata: map[string]interface{}{
			"ca_certificate": map[string]interface{}{
				"name": certPrefix + ".pem",
				"file": caPEM,
			},
		},
	})
	require.NoError(t, err)

	publishStarted := make(chan struct{}, 1)
	releasePublish := make(chan struct{})
	var (
		mu             sync.Mutex
		capturedResult *models.MesheryResult
		caFilesAtPub   []string
	)

	provider := &blockingPublishProvider{
		savedProfileProvider: savedProfileProvider{profile: profile},
		onPublish: func(_ *http.Request, result *models.MesheryResult) {
			files, _ := filepath.Glob(filepath.Join(tmpDir, certPrefix+"*"))
			mu.Lock()
			capturedResult = result
			caFilesAtPub = files
			mu.Unlock()
			select {
			case publishStarted <- struct{}{}:
			default:
			}
			<-releasePublish
		},
	}

	h := &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}

	clientCtx, cancel := context.WithCancel(context.Background())
	cancel()

	query := url.Values{
		"name": {"disconnect-tls-test"},
		"url":  {tlsTarget.URL},
		"t":    {"1"},
		"dur":  {"s"},
		"c":    {"1"},
		"qps":  {"5"},
		"cert": {"true"},
	}
	profileID := uuid.Must(uuid.NewV4()).String()
	trackedBody := &closeTrackingReadCloser{Reader: strings.NewReader("")}
	req := httptest.NewRequest(http.MethodPost, "/api/user/performance/profiles/"+profileID+"/run?"+query.Encode(), trackedBody).WithContext(clientCtx)
	req = mux.SetURLVars(req, map[string]string{"id": profileID})
	rec := httptest.NewRecorder()

	h.LoadTestHandler(rec, req, &models.Preference{}, &models.User{}, provider)
	require.True(t, trackedBody.closed.Load(), "handler must close original request body on return")

	select {
	case <-publishStarted:
	case <-time.After(5 * time.Second):
		close(releasePublish)
		t.Fatal("timed out waiting for PublishResults; CA cert was likely deleted before Fortio read it")
	}

	mu.Lock()
	assert.Len(t, caFilesAtPub, 1, "temp CA cert must remain on disk until the worker finishes")
	require.NotNil(t, capturedResult)
	retCodes, ok := capturedResult.Result["RetCodes"].(map[string]interface{})
	require.True(t, ok, "expected Fortio RetCodes in result map, got %#v", capturedResult.Result["RetCodes"])
	assert.Greater(t, retCodes["200"], float64(0), "expected HTTP 200 responses using the temp CA cert")
	mu.Unlock()

	close(releasePublish)

	require.Eventually(t, func() bool {
		files, globErr := filepath.Glob(filepath.Join(tmpDir, certPrefix+"*"))
		return globErr == nil && len(files) == 0
	}, 5*time.Second, 20*time.Millisecond, "worker must remove temp CA cert after finishing")
}

func TestLoadTestHandler_ClientDisconnect_IsolatesRequestForPublishResults(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	profile, err := json.Marshal(models.PerformanceProfile{
		Name:     "disconnect-req-isolation",
		Metadata: map[string]interface{}{},
	})
	require.NoError(t, err)

	publishDone := make(chan struct{}, 1)
	var (
		mu                 sync.Mutex
		publishedReq       *http.Request
		publishedCtxEr     error
		publishedCook      string
		publishedBody      io.ReadCloser
		publishedGetBody   func() (io.ReadCloser, error)
		publishedMultipart *multipart.Form
		publishedK8sCtxs   []models.K8sContext
		capturedResult     *models.MesheryResult
	)

	provider := &blockingPublishProvider{
		savedProfileProvider: savedProfileProvider{profile: profile},
		onPublish: func(req *http.Request, result *models.MesheryResult) {
			ctxs, _ := req.Context().Value(models.KubeClustersKey).([]models.K8sContext)
			mu.Lock()
			publishedReq = req
			publishedCtxEr = req.Context().Err()
			publishedCook = req.Header.Get("Cookie")
			publishedBody = req.Body
			publishedGetBody = req.GetBody
			publishedMultipart = req.MultipartForm
			publishedK8sCtxs = slices.Clone(ctxs)
			capturedResult = result
			mu.Unlock()
			select {
			case publishDone <- struct{}{}:
			default:
			}
		},
	}

	h := &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}

	k8sContexts := []models.K8sContext{{Name: "original-ctx"}}
	clientCtx, cancel := context.WithCancel(context.Background())
	clientCtx = context.WithValue(clientCtx, models.KubeClustersKey, k8sContexts)
	cancel()

	query := url.Values{
		"name": {"disconnect-req-isolation-test"},
		"url":  {target.URL},
		"t":    {"1"},
		"dur":  {"s"},
		"c":    {"1"},
		"qps":  {"5"},
	}
	profileID := uuid.Must(uuid.NewV4()).String()
	trackedBody := &closeTrackingReadCloser{Reader: strings.NewReader("")}
	req := httptest.NewRequest(http.MethodPost, "/api/user/performance/profiles/"+profileID+"/run?"+query.Encode(), trackedBody).WithContext(clientCtx)
	req.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("")), nil
	}
	req.MultipartForm = &multipart.Form{Value: map[string][]string{"field": {"value"}}}
	req.Header.Set("Cookie", "token=original-token")
	req = mux.SetURLVars(req, map[string]string{"id": profileID})
	rec := httptest.NewRecorder()

	h.LoadTestHandler(rec, req, &models.Preference{}, &models.User{}, provider)
	require.True(t, trackedBody.closed.Load(), "handler must close original request body on return")

	// Mutate the original request and context slice after the handler returns to
	// verify isolation and catch any shared-state race under -race.
	req.Header.Set("Cookie", "token=mutated-after-return")
	k8sContexts[0].Name = "mutated-ctx"

	select {
	case <-publishDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for PublishResults")
	}

	mu.Lock()
	defer mu.Unlock()
	require.NotNil(t, publishedReq)
	assert.NotSame(t, req, publishedReq, "worker must not receive the original *http.Request")
	assert.Equal(t, http.NoBody, publishedBody, "cloned request must detach the original req.Body")
	assert.Nil(t, publishedGetBody, "cloned request must clear req.GetBody")
	assert.Nil(t, publishedMultipart, "cloned request must clear req.MultipartForm")
	assert.NoError(t, publishedCtxEr, "cloned request context must be detached from client cancellation")
	assert.Equal(t, "token=original-token", publishedCook, "cloned request headers must remain isolated after return")
	require.Len(t, publishedK8sCtxs, 1, "cloned request context must retain KubeClustersKey")
	assert.Equal(t, "original-ctx", publishedK8sCtxs[0].Name, "cloned request context must hold an isolated KubeClustersKey snapshot")
	require.NotNil(t, capturedResult)
	assert.Equal(t, "disconnect-req-isolation-test", capturedResult.Name)
}

func TestLoadTestHandler_NonFlusher_CleansUpCACertOnEarlyReturn(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("TMPDIR", tmpDir)

	certPrefix := "non-flusher-ca-"
	profile, err := json.Marshal(models.PerformanceProfile{
		Name: "non-flusher-profile",
		Metadata: map[string]interface{}{
			"ca_certificate": map[string]interface{}{
				"name": certPrefix + ".pem",
				"file": "dummy-cert-bytes",
			},
		},
	})
	require.NoError(t, err)

	h := &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}

	query := url.Values{
		"name": {"non-flusher-test"},
		"url":  {"https://example.com"},
		"t":    {"1"},
		"dur":  {"s"},
		"c":    {"1"},
		"cert": {"true"},
	}
	profileID := uuid.Must(uuid.NewV4()).String()
	req := httptest.NewRequest(http.MethodGet, "/api/user/performance/profiles/"+profileID+"/run?"+query.Encode(), nil)
	req = mux.SetURLVars(req, map[string]string{"id": profileID})
	w := &nonFlusherResponseWriter{}

	h.LoadTestHandler(w, req, &models.Preference{}, &models.User{}, &savedProfileProvider{profile: profile})

	assert.Equal(t, http.StatusInternalServerError, w.status)
	assert.Contains(t, w.body.String(), ErrEventStreamingNotSupportedCode)
	files, err := filepath.Glob(filepath.Join(tmpDir, certPrefix+"*"))
	require.NoError(t, err)
	assert.Empty(t, files, "temp CA cert must be removed when handoff to worker does not happen")
}

func TestJSONToMap(t *testing.T) {
	h := &Handler{}

	got, err := h.jsonToMap("")
	if err != nil || got != nil {
		t.Fatalf("empty value: expected nil map and nil error, got %v, %v", got, err)
	}

	got, err = h.jsonToMap(" \n ")
	if err != nil || got != nil {
		t.Fatalf("blank value: expected nil map and nil error, got %v, %v", got, err)
	}

	got, err = h.jsonToMap(`{"X-Test":"1"}`)
	if err != nil {
		t.Fatalf("valid object: unexpected error: %v", err)
	}
	if got == nil || (*got)["X-Test"] != "1" {
		t.Fatalf("valid object: expected X-Test=1, got %v", got)
	}

	got, err = h.jsonToMap(`{}`)
	if err != nil || got == nil || len(*got) != 0 {
		t.Fatalf("empty object: expected empty non-nil map and nil error, got %v, %v", got, err)
	}

	if got, err = h.jsonToMap("null"); err == nil || got != nil {
		t.Fatalf("null value: expected nil map and error, got %v, %v", got, err)
	}

	if got, err = h.jsonToMap(`{"a":null}`); err == nil || got != nil {
		t.Fatalf("object with null value: expected nil map and error, got %v, %v", got, err)
	}
}
