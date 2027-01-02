package models

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/meshery/meshkit/logger"
	"github.com/meshery/schemas/models/core"
	"github.com/sirupsen/logrus"
)

func TestRemoteSavePerformanceProfileRedactsCertificateInLogsAndErrors(t *testing.T) {
	const certSecret = "-----BEGIN CERTIFICATE-----\nSECRET-CERT-DATA\n-----END CERTIFICATE-----"
	profile := &PerformanceProfile{
		Name: "tls-profile",
		Metadata: core.Map{
			"ca_certificate": map[string]interface{}{
				"name": "ca.crt",
				"file": certSecret,
			},
		},
	}
	responseJSON := []byte(fmt.Sprintf(
		`{"name":"tls-profile","metadata":{"ca_certificate":{"name":"ca.crt","file":%q}}}`,
		certSecret,
	))

	newProvider := func(t *testing.T, status int) (*RemoteProvider, *bytes.Buffer, *atomic.Bool) {
		t.Helper()
		var receivedSecret atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			receivedSecret.Store(bytes.Contains(body, []byte("SECRET-CERT-DATA")))
			w.WriteHeader(status)
			_, _ = w.Write(responseJSON)
		}))
		t.Cleanup(srv.Close)

		var logBuf bytes.Buffer
		log, err := logger.New("test", logger.Options{
			Output:      &logBuf,
			ErrorOutput: &logBuf,
			LogLevel:    int(logrus.DebugLevel),
		})
		if err != nil {
			t.Fatalf("logger.New: %v", err)
		}
		provider := &RemoteProvider{
			RemoteProviderURL: srv.URL,
			TokenStore:        make(map[string]string),
			Log:               log,
			ProviderProperties: ProviderProperties{
				ProviderName: "test-remote",
				Capabilities: Capabilities{{
					Feature:  PersistPerformanceProfiles,
					Endpoint: "/api/performance/profiles",
				}},
			},
		}
		return provider, &logBuf, &receivedSecret
	}

	t.Run("success", func(t *testing.T) {
		provider, logBuf, receivedSecret := newProvider(t, http.StatusOK)
		body, err := provider.SavePerformanceProfile("test-token", profile)
		if err != nil {
			t.Fatalf("SavePerformanceProfile: %v", err)
		}
		if !receivedSecret.Load() {
			t.Fatal("expected provider request to carry the certificate file")
		}
		if !strings.Contains(logBuf.String(), "performance profile") {
			t.Fatalf("expected save logs to include profile marker, got: %s", logBuf.String())
		}
		if strings.Contains(logBuf.String(), "SECRET-CERT-DATA") {
			t.Fatalf("save logs leaked certificate file data: %s", logBuf.String())
		}
		if !bytes.Contains(body, []byte("SECRET-CERT-DATA")) {
			t.Fatalf("expected save success response to retain raw profile for handler cert gating, got: %s", body)
		}
	})

	t.Run("error", func(t *testing.T) {
		provider, logBuf, receivedSecret := newProvider(t, http.StatusInternalServerError)
		body, err := provider.SavePerformanceProfile("test-token", profile)
		if err == nil {
			t.Fatal("expected SavePerformanceProfile to fail for non-OK provider response")
		}
		if !receivedSecret.Load() {
			t.Fatal("expected provider request to carry the certificate file")
		}
		if strings.Contains(err.Error(), "SECRET-CERT-DATA") {
			t.Fatalf("save error leaked certificate file data: %v", err)
		}
		if strings.Contains(logBuf.String(), "SECRET-CERT-DATA") {
			t.Fatalf("save logs leaked certificate file data: %s", logBuf.String())
		}
		if bytes.Contains(body, []byte("SECRET-CERT-DATA")) {
			t.Fatalf("save error response leaked certificate file data: %s", body)
		}
	})
}

func TestRemotePerformanceProfileErrorsDoNotExposeResponseBodies(t *testing.T) {
	const secret = "SECRET"
	responses := []struct {
		name string
		body string
	}{
		{
			name: "nested certificate metadata",
			body: `{"error":{"metadata":{"ca_certificate":{"file":"SECRET"}}}}`,
		},
		{
			name: "malformed JSON",
			body: `{"error":{"metadata":{"ca_certificate":{"file":"SECRET"`,
		},
		{
			name: "unsupported valid JSON shape",
			body: `{"unexpected":{"value":"SECRET"}}`,
		},
	}
	operations := []struct {
		name string
		call func(*RemoteProvider) ([]byte, error)
	}{
		{
			name: "save",
			call: func(provider *RemoteProvider) ([]byte, error) {
				profile := &PerformanceProfile{
					Name: "tls-profile",
					Metadata: core.Map{
						"ca_certificate": map[string]interface{}{
							"name": "ca.crt",
							"file": secret,
						},
					},
				}
				return provider.SavePerformanceProfile("test-token", profile)
			},
		},
		{
			name: "list",
			call: func(provider *RemoteProvider) ([]byte, error) {
				return provider.GetPerformanceProfiles("test-token", "0", "10", "", "")
			},
		},
		{
			name: "get",
			call: func(provider *RemoteProvider) ([]byte, error) {
				req := httptest.NewRequest(http.MethodGet, "/api/performance/profiles/profile-id", nil)
				req.AddCookie(&http.Cookie{Name: TokenCookieName, Value: "test-token"})
				return provider.GetPerformanceProfile(req, "profile-id")
			},
		},
	}

	for _, response := range responses {
		for _, operation := range operations {
			t.Run(response.name+"/"+operation.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusBadGateway)
					_, _ = w.Write([]byte(response.body))
				}))
				t.Cleanup(srv.Close)

				var logBuf bytes.Buffer
				log, err := logger.New("test", logger.Options{
					Output:      &logBuf,
					ErrorOutput: &logBuf,
					LogLevel:    int(logrus.DebugLevel),
				})
				if err != nil {
					t.Fatalf("logger.New: %v", err)
				}
				provider := &RemoteProvider{
					RemoteProviderURL: srv.URL,
					TokenStore:        make(map[string]string),
					Log:               log,
					ProviderProperties: ProviderProperties{
						ProviderName: "test-remote",
						Capabilities: Capabilities{{
							Feature:  PersistPerformanceProfiles,
							Endpoint: "/api/performance/profiles",
						}},
					},
				}

				body, err := operation.call(provider)
				if err == nil {
					t.Fatal("expected remote profile operation to fail")
				}
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("remote error leaked response data: %v", err)
				}
				if strings.Contains(logBuf.String(), secret) {
					t.Fatalf("remote logs leaked response data: %s", logBuf.String())
				}
				if bytes.Contains(body, []byte(secret)) {
					t.Fatalf("returned body leaked response data: %s", body)
				}
				if !strings.Contains(err.Error(), "502") {
					t.Fatalf("expected error to retain HTTP status diagnostic, got: %v", err)
				}
			})
		}
	}
}

func TestRemoteSavePerformanceProfileDoesNotLogSuccessResponseBody(t *testing.T) {
	responseBodies := []struct {
		name string
		body string
	}{
		{
			name: "supported profile response",
			body: `{"id":"profile-id","metadata":{"ca_certificate":{"name":"ca.crt","file":"SECRET"}}}`,
		},
		{
			name: "unsupported JSON envelope",
			body: `{"unsupported":{"metadata":{"ca_certificate":{"name":"ca.crt","file":"SECRET"}}}}`,
		},
	}

	for _, response := range responseBodies {
		t.Run(response.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(response.body))
			}))
			t.Cleanup(srv.Close)

			var logBuf bytes.Buffer
			log, err := logger.New("test", logger.Options{
				Output:      &logBuf,
				ErrorOutput: &logBuf,
				LogLevel:    int(logrus.DebugLevel),
			})
			if err != nil {
				t.Fatalf("logger.New: %v", err)
			}
			provider := &RemoteProvider{
				RemoteProviderURL: srv.URL,
				TokenStore:        make(map[string]string),
				Log:               log,
				ProviderProperties: ProviderProperties{
					ProviderName: "test-remote",
					Capabilities: Capabilities{{
						Feature:  PersistPerformanceProfiles,
						Endpoint: "/api/performance/profiles",
					}},
				},
			}

			profile := &PerformanceProfile{
				Name:     "tls-profile",
				Metadata: core.Map{},
			}
			body, err := provider.SavePerformanceProfile("test-token", profile)
			if err != nil {
				t.Fatalf("SavePerformanceProfile: %v", err)
			}
			if string(body) != response.body {
				t.Fatalf("response body = %q, want %q", body, response.body)
			}
			if strings.Contains(logBuf.String(), "SECRET") {
				t.Fatalf("success logs leaked certificate data: %s", logBuf.String())
			}
			if strings.Contains(logBuf.String(), response.body) {
				t.Fatalf("success logs included the raw response body: %s", logBuf.String())
			}
			if !strings.Contains(logBuf.String(), "performance profile sent to remote provider") {
				t.Fatalf("success logs omitted the expected message: %s", logBuf.String())
			}
		})
	}
}
