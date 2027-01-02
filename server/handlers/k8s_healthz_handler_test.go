package handlers

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
)

// mockProvider embeds DefaultLocalProvider and overrides specific methods for testing
type mockProvider struct {
	*models.DefaultLocalProvider
	props models.ProviderProperties
}

func newMockProvider(props models.ProviderProperties) *mockProvider {
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	return &mockProvider{
		DefaultLocalProvider: base,
		props:                props,
	}
}

func (m *mockProvider) GetProviderProperties() models.ProviderProperties {
	return m.props
}

func (m *mockProvider) PackageLocation() string {
	return m.props.PackageLocation()
}

func (m *mockProvider) SetProviderProperties(props models.ProviderProperties) {
	m.props = props
}

func TestK8sHealthzHandler(t *testing.T) {
	// Setup test logger
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("Failed to create logger: %v", err)
	}

	tests := []struct {
		name             string
		verbose          bool
		setupProviders   func() map[string]models.Provider
		expectedStatus   int
		expectedBody     string
		expectedContains []string // strings that should be in the response
	}{
		{
			name:    "Healthy - capabilities loaded",
			verbose: false,
			setupProviders: func() map[string]models.Provider {
				provider := &models.DefaultLocalProvider{}
				provider.Initialize()
				return map[string]models.Provider{
					"Local": provider,
				}
			},
			expectedStatus: http.StatusOK,
			expectedBody:   "ok",
		},
		{
			name:    "Healthy - capabilities loaded, verbose mode shows extension info",
			verbose: true,
			setupProviders: func() map[string]models.Provider {
				provider := &models.DefaultLocalProvider{}
				provider.Initialize()
				return map[string]models.Provider{
					"Local": provider,
				}
			},
			expectedStatus:   http.StatusOK,
			expectedContains: []string{"[+]capabilities ok", "[i]extension", "healthz check passed"},
		},
		{
			name:    "Unhealthy - no capabilities loaded (extension status doesn't affect health)",
			verbose: false,
			setupProviders: func() map[string]models.Provider {
				// Create a mock provider with no capabilities
				provider := newMockProvider(models.ProviderProperties{
					ProviderName: "test-provider",
					Capabilities: models.Capabilities{},
				})
				return map[string]models.Provider{
					"test": provider,
				}
			},
			expectedStatus:   http.StatusServiceUnavailable,
			expectedContains: []string{"healthz check failed", "capabilities", "not loaded"},
		},
		{
			name:    "Unhealthy - no capabilities loaded, verbose mode shows extension info",
			verbose: true,
			setupProviders: func() map[string]models.Provider {
				provider := newMockProvider(models.ProviderProperties{
					ProviderName: "test-provider",
					Capabilities: models.Capabilities{},
				})
				return map[string]models.Provider{
					"test": provider,
				}
			},
			expectedStatus:   http.StatusServiceUnavailable,
			expectedContains: []string{"[-]capabilities failed", "not loaded", "[i]extension"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Create handler with test config
			providers := tt.setupProviders()
			handlerConfig := &models.HandlerConfig{
				Providers: providers,
			}
			handler := &Handler{
				config: handlerConfig,
				log:    log,
			}

			// Create test request with optional verbose parameter
			url := "/healthz/ready"
			if tt.verbose {
				url += "?verbose=1"
			}
			req := httptest.NewRequest(http.MethodGet, url, nil)
			w := httptest.NewRecorder()

			// Call handler
			handler.K8sHealthzHandler(w, req)

			// Check response status
			if w.Code != tt.expectedStatus {
				t.Errorf("Expected status %d, got %d", tt.expectedStatus, w.Code)
			}

			// Check content type
			contentType := w.Header().Get("Content-Type")
			if !strings.HasPrefix(contentType, "text/plain") {
				t.Errorf("Expected Content-Type to start with 'text/plain', got '%s'", contentType)
			}

			// Check response body
			body := w.Body.String()
			if tt.expectedBody != "" && body != tt.expectedBody {
				t.Errorf("Expected body '%s', got '%s'", tt.expectedBody, body)
			}

			// Check expected content strings
			for _, expected := range tt.expectedContains {
				if !strings.Contains(body, expected) {
					t.Errorf("Expected body to contain '%s', got '%s'", expected, body)
				}
			}

			t.Logf("Response body: %s", body)
		})
	}
}

func TestK8sHealthzHandler_ExtensionInfo(t *testing.T) {
	// Setup test logger
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("Failed to create logger: %v", err)
	}

	// Create a temp directory structure for testing
	tempDir, err := os.MkdirTemp("", "meshery-test-*")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(tempDir); err != nil {
			t.Fatalf("Failed to clean temp dir: %v", err)
		}
	})

	// Create extension file structure
	packagePath := path.Join(tempDir, "provider", "test-provider", "1.0.0")
	err = os.MkdirAll(packagePath, 0755)
	if err != nil {
		t.Fatalf("Failed to create package path: %v", err)
	}

	// Create a dummy extension file
	extensionFile := path.Join(packagePath, "extension.so")
	err = os.WriteFile(extensionFile, []byte("dummy"), 0644)
	if err != nil {
		t.Fatalf("Failed to create extension file: %v", err)
	}

	// Create a mock provider with capabilities and extensions
	provider := newMockProvider(models.ProviderProperties{
		ProviderName:   "test-provider",
		PackageVersion: "1.0.0",
		Capabilities: models.Capabilities{
			{
				Feature:  models.SyncPrefs,
				Endpoint: "/user/preferences",
			},
		},
		Extensions: models.Extensions{
			Navigator: models.NavigatorExtensions{
				{
					Title: "Test Extension",
					Href: models.Href{
						URI: "/extension/test",
					},
				},
			},
			GraphQL: models.GraphQLExtensions{
				{
					Component: "graphql",
					Path:      "extension.so",
					Type:      "navigator",
				},
			},
		},
	})

	handlerConfig := &models.HandlerConfig{
		Providers: map[string]models.Provider{
			"test": provider,
		},
	}
	handler := &Handler{
		config: handlerConfig,
		log:    log,
	}

	// Test 1: Without verbose - should be healthy even if extension not found (informational only)
	req := httptest.NewRequest(http.MethodGet, "/healthz/ready", nil)
	w := httptest.NewRecorder()
	handler.K8sHealthzHandler(w, req)

	// Should be healthy because extension status doesn't affect health
	if w.Code != http.StatusOK {
		t.Errorf("Expected status %d, got %d (extension status should not affect health)", http.StatusOK, w.Code)
	}

	body := w.Body.String()
	// Non-verbose mode shouldn't mention extensions in error messages
	if body != "ok" {
		t.Errorf("Expected 'ok', got: %s", body)
	}

	t.Logf("Extension check response (non-verbose): %s", body)

	// Test 2: With verbose mode - should show extension info
	req = httptest.NewRequest(http.MethodGet, "/healthz/ready?verbose=1", nil)
	w = httptest.NewRecorder()
	handler.K8sHealthzHandler(w, req)

	body = w.Body.String()
	if !strings.Contains(body, "[+]capabilities ok") {
		t.Errorf("Expected verbose output to show capabilities check, got: %s", body)
	}
	// Should show informational extension status with [i] prefix
	if !strings.Contains(body, "[i]extension") {
		t.Errorf("Expected verbose output to show extension info with [i] prefix, got: %s", body)
	}

	t.Logf("Extension check response (verbose): %s", body)
}

func TestK8sHealthzHandler_GraphQLExtensionWithoutNavigator(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("Failed to create test logger: %v", err)
	}

	home := t.TempDir()
	t.Setenv("HOME", home)

	packageLocation := filepath.Join(home, ".meshery", "provider", "graphql-only-provider", "1.0.0")
	extensionFile := filepath.Join(packageLocation, "graphql", "plugin.so")
	if err := os.MkdirAll(filepath.Dir(extensionFile), 0755); err != nil {
		t.Fatalf("Failed to create extension directory: %v", err)
	}
	if err := os.WriteFile(extensionFile, []byte("dummy"), 0644); err != nil {
		t.Fatalf("Failed to create extension file: %v", err)
	}

	newGraphQLOnlyHandler := func(graphqlPaths ...string) *Handler {
		graphqlExtensions := make(models.GraphQLExtensions, 0, len(graphqlPaths))
		for _, graphqlPath := range graphqlPaths {
			graphqlExtensions = append(graphqlExtensions, models.GraphQLExtension{
				Component: "query",
				Path:      graphqlPath,
				Type:      "backend",
			})
		}

		provider := newMockProvider(models.ProviderProperties{
			ProviderName:   "graphql-only-provider",
			PackageVersion: "1.0.0",
			Capabilities: models.Capabilities{
				{
					Feature:  models.SyncPrefs,
					Endpoint: "/user/preferences",
				},
			},
			Extensions: models.Extensions{
				GraphQL: graphqlExtensions,
			},
		})

		return &Handler{
			config: &models.HandlerConfig{
				Providers: map[string]models.Provider{"graphql-only": provider},
			},
			log: log,
		}
	}

	t.Run("detects GraphQL plugin file", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/healthz/ready?verbose=1", nil)
		w := httptest.NewRecorder()
		newGraphQLOnlyHandler("graphql/plugin.so").K8sHealthzHandler(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "[i]extension extension package found") {
			t.Errorf("GraphQL-only extension file should be detected; response: %s", w.Body.String())
		}
	})

	t.Run("uses working directory when HOME is empty", func(t *testing.T) {
		workingDir := t.TempDir()
		t.Chdir(workingDir)
		t.Setenv("HOME", "")
		t.Setenv("USERPROFILE", "")
		t.Setenv("HOMEDRIVE", "")
		t.Setenv("HOMEPATH", "")

		relativeExtensionFile := filepath.Join(
			".meshery", "provider", "graphql-only-provider", "1.0.0", "graphql", "cwd-plugin.so",
		)
		if err := os.MkdirAll(filepath.Dir(relativeExtensionFile), 0755); err != nil {
			t.Fatalf("Failed to create relative extension directory: %v", err)
		}
		if err := os.WriteFile(relativeExtensionFile, []byte("dummy"), 0644); err != nil {
			t.Fatalf("Failed to create relative extension file: %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/healthz/ready?verbose=1", nil)
		w := httptest.NewRecorder()
		newGraphQLOnlyHandler("graphql/cwd-plugin.so").K8sHealthzHandler(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "[i]extension extension package found") {
			t.Errorf("a plugin under the working directory should be detected when HOME is empty; response: %s", w.Body.String())
		}

		req = httptest.NewRequest(http.MethodGet, "/healthz/ready?verbose=1", nil)
		w = httptest.NewRecorder()
		newGraphQLOnlyHandler("graphql/plugin.so").K8sHealthzHandler(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "[i]extension extension package not found") {
			t.Errorf("a plugin only under the previous HOME should not be detected when HOME is empty; response: %s", w.Body.String())
		}
	})

	t.Run("detects plugin in first GraphQL entry regardless of later entries", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/healthz/ready?verbose=1", nil)
		w := httptest.NewRecorder()
		newGraphQLOnlyHandler("graphql/plugin.so", "graphql/missing.so").K8sHealthzHandler(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "[i]extension extension package found") {
			t.Errorf("an existing first-entry plugin should be detected; response: %s", w.Body.String())
		}
	})

	t.Run("does not fall back when first GraphQL entry is a directory", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/healthz/ready?verbose=1", nil)
		w := httptest.NewRecorder()
		newGraphQLOnlyHandler("graphql", "graphql/plugin.so").K8sHealthzHandler(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "[i]extension extension package not found") {
			t.Errorf("a directory in the first entry must not fall back to the second entry; response: %s", w.Body.String())
		}
	})

	t.Run("detects first-entry symlink to regular plugin file", func(t *testing.T) {
		symlinkPath := filepath.Join(packageLocation, "graphql", "plugin-link.so")
		if err := os.Symlink(extensionFile, symlinkPath); err != nil {
			t.Fatalf("Failed to create plugin symlink: %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/healthz/ready?verbose=1", nil)
		w := httptest.NewRecorder()
		newGraphQLOnlyHandler("graphql/plugin-link.so").K8sHealthzHandler(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "[i]extension extension package found") {
			t.Errorf("a symlink to a regular plugin file should be detected; response: %s", w.Body.String())
		}
	})

	t.Run("checks literal whitespace in GraphQL plugin path", func(t *testing.T) {
		whitespacePath := filepath.Join(packageLocation, " graphql ")
		if err := os.WriteFile(whitespacePath, []byte("dummy"), 0644); err != nil {
			t.Fatalf("Failed to create whitespace-named plugin file: %v", err)
		}

		req := httptest.NewRequest(http.MethodGet, "/healthz/ready?verbose=1", nil)
		w := httptest.NewRecorder()
		newGraphQLOnlyHandler(" graphql ").K8sHealthzHandler(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "[i]extension extension package found") {
			t.Errorf("an existing literal whitespace path should be detected without trimming; response: %s", w.Body.String())
		}
	})

	t.Run("does not detect plugin in second GraphQL entry when first is missing", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/healthz/ready?verbose=1", nil)
		w := httptest.NewRecorder()
		newGraphQLOnlyHandler("graphql/missing.so", "graphql/plugin.so").K8sHealthzHandler(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "[i]extension extension package not found") {
			t.Errorf("a plugin only in the second entry should not be detected; response: %s", w.Body.String())
		}
	})

	t.Run("does not trim whitespace around GraphQL plugin path", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/healthz/ready?verbose=1", nil)
		w := httptest.NewRecorder()
		newGraphQLOnlyHandler(" graphql/plugin.so ").K8sHealthzHandler(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "[i]extension extension package not found") {
			t.Errorf("a whitespace-wrapped path should not be detected when the loader uses it verbatim; response: %s", w.Body.String())
		}
	})

	for _, tc := range []struct {
		name        string
		graphqlPath string
	}{
		{name: "empty path", graphqlPath: ""},
		{name: "whitespace path", graphqlPath: "   "},
		{name: "dot directory path", graphqlPath: "."},
		{name: "subdirectory path", graphqlPath: "graphql"},
	} {
		t.Run("ignores "+tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/healthz/ready?verbose=1", nil)
			w := httptest.NewRecorder()
			newGraphQLOnlyHandler(tc.graphqlPath).K8sHealthzHandler(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusOK, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), "[i]extension extension package not found") {
				t.Errorf("invalid GraphQL path %q should not be detected; response: %s", tc.graphqlPath, w.Body.String())
			}
		})
	}
}

func TestK8sHealthzHandler_NilGuards(t *testing.T) {
	t.Run("nil handler receiver returns 503 without panicking", func(t *testing.T) {
		var h *Handler
		req := httptest.NewRequest(http.MethodGet, "/healthz/ready", nil)
		w := httptest.NewRecorder()

		h.K8sHealthzHandler(w, req)

		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("Expected status %d, got %d", http.StatusServiceUnavailable, w.Code)
		}
		if !strings.Contains(w.Body.String(), "provider capabilities not loaded") {
			t.Errorf("Expected capabilities failure message, got: %s", w.Body.String())
		}
	})

	t.Run("nil handler config returns 503 without panicking", func(t *testing.T) {
		h := &Handler{}
		req := httptest.NewRequest(http.MethodGet, "/healthz/ready", nil)
		w := httptest.NewRecorder()

		h.K8sHealthzHandler(w, req)

		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("Expected status %d, got %d", http.StatusServiceUnavailable, w.Code)
		}
	})

	t.Run("nil provider entry in config.Providers is skipped without panicking", func(t *testing.T) {
		h := &Handler{
			config: &models.HandlerConfig{
				Providers: map[string]models.Provider{
					"nil-provider": nil,
				},
			},
		}
		req := httptest.NewRequest(http.MethodGet, "/healthz/ready?verbose=1", nil)
		w := httptest.NewRecorder()

		h.K8sHealthzHandler(w, req)

		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("Expected status %d, got %d", http.StatusServiceUnavailable, w.Code)
		}
	})

	t.Run("nil logger with healthy provider returns 200 without panicking", func(t *testing.T) {
		provider := newMockProvider(models.ProviderProperties{
			Capabilities: models.Capabilities{
				{
					Feature:  models.SyncPrefs,
					Endpoint: "/user/preferences",
				},
			},
		})
		h := &Handler{
			config: &models.HandlerConfig{
				Providers: map[string]models.Provider{
					"test": provider,
				},
			},
		}
		req := httptest.NewRequest(http.MethodGet, "/healthz/ready", nil)
		w := httptest.NewRecorder()

		h.K8sHealthzHandler(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("Expected status %d, got %d", http.StatusOK, w.Code)
		}
		if w.Body.String() != "ok" {
			t.Errorf("Expected 'ok', got: %s", w.Body.String())
		}
	})

	t.Run("typed nil provider entry in config.Providers is skipped without panicking", func(t *testing.T) {
		var typedNilProvider *mockProvider
		h := &Handler{
			config: &models.HandlerConfig{
				Providers: map[string]models.Provider{
					"typed-nil-provider": typedNilProvider,
				},
			},
		}
		req := httptest.NewRequest(http.MethodGet, "/healthz/ready?verbose=1", nil)
		w := httptest.NewRecorder()

		h.K8sHealthzHandler(w, req)

		if w.Code != http.StatusServiceUnavailable {
			t.Fatalf("Expected status %d, got %d", http.StatusServiceUnavailable, w.Code)
		}
	})

	t.Run("nil logger with failing ResponseWriter returns 200 without panicking", func(t *testing.T) {
		provider := newMockProvider(models.ProviderProperties{
			Capabilities: models.Capabilities{
				{
					Feature:  models.SyncPrefs,
					Endpoint: "/user/preferences",
				},
			},
		})
		h := &Handler{
			config: &models.HandlerConfig{
				Providers: map[string]models.Provider{
					"test": provider,
				},
			},
		}

		for _, target := range []string{"/healthz/ready", "/healthz/ready?verbose=1"} {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			w := &failingHealthzResponseWriter{header: make(http.Header)}

			h.K8sHealthzHandler(w, req)

			if w.statusCode != http.StatusOK {
				t.Fatalf("Expected status %d for %s, got %d", http.StatusOK, target, w.statusCode)
			}
		}
	})
}

type failingHealthzResponseWriter struct {
	header     http.Header
	statusCode int
}

func (f *failingHealthzResponseWriter) Header() http.Header {
	return f.header
}

func (f *failingHealthzResponseWriter) WriteHeader(statusCode int) {
	f.statusCode = statusCode
}

func (f *failingHealthzResponseWriter) Write(_ []byte) (int, error) {
	return 0, http.ErrHandlerTimeout
}
