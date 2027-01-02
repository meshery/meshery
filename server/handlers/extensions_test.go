package handlers

import (
	stderrors "errors"
	"github.com/meshery/meshkit/database"
	mkerrors "github.com/meshery/meshkit/errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
)

// TestLoadExtensionFromPackageOpensPluginOnce checks that a failed plugin load
// is remembered rather than retried: a second plugin.Open of a package whose
// first load failed is a fatal runtime error that no handler can recover from.
func TestLoadExtensionFromPackageOpensPluginOnce(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	props := models.ProviderProperties{
		ProviderName:   "TestProvider",
		PackageVersion: "v0.0.0-test",
	}
	props.Extensions.GraphQL = models.GraphQLExtensions{{Path: "graphql/plugin.so"}}
	// Wrap newMockProvider so GetGenericPersister returns a non-nil handler;
	// otherwise the loadExtensionPlugin nil-persister guard short-circuits
	// before plugin.Open and this test stops exercising ErrPluginOpen.
	provider := &mockProviderWithPersister{
		mockProvider: newMockProvider(props),
		db:           &database.Handler{},
	}

	pluginPath := filepath.Join(home, ".meshery", "provider", "TestProvider", "v0.0.0-test", "graphql", "plugin.so")
	if err := os.MkdirAll(filepath.Dir(pluginPath), 0o755); err != nil {
		t.Fatal(err)
	}
	// Not a shared object, so plugin.Open fails cleanly instead of loading.
	if err := os.WriteFile(pluginPath, []byte("not a plugin"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		mx.Lock()
		delete(loadedExtensionPackages, pluginPath)
		mx.Unlock()
	})

	h := &Handler{}
	first := h.LoadExtensionFromPackage(nil, nil, provider)
	if first == nil {
		t.Fatal("expected loading an invalid plugin to fail")
	}
	var firstMk *mkerrors.Error
	if !stderrors.As(first, &firstMk) {
		t.Fatalf("expected a meshkit error, got: %T %v", first, first)
	}
	if firstMk.Code != ErrPluginOpenCode {
		t.Fatalf("code = %q, want %q (ErrPluginOpen); nil-persister guard may be short-circuiting plugin.Open", firstMk.Code, ErrPluginOpenCode)
	}
	second := h.LoadExtensionFromPackage(nil, nil, provider)
	if second != first {
		t.Fatalf("expected the first load's error to be returned again without reopening the plugin; got %v, want %v", second, first)
	}

	mx.Lock()
	recorded, ok := loadedExtensionPackages[pluginPath]
	mx.Unlock()
	if !ok || recorded != first {
		t.Fatalf("expected the load outcome to be recorded for %s", pluginPath)
	}
}

// mockExtensionProxyProvider is a test provider mock for ExtensionProxy scenarios.
type mockExtensionProxyProvider struct {
	*models.DefaultLocalProvider
	err error
}

func (m *mockExtensionProxyProvider) ExtensionProxy(req *http.Request) (*models.ExtensionProxyResponse, error) {
	return nil, m.err
}

// TestExtensionsHandler_InvalidPathReturnsBadRequest verifies that client path validation
// errors return HTTP 400 Bad Request with the structured MeshKit error.
func TestExtensionsHandler_InvalidPathReturnsBadRequest(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{
		log: log,
	}

	mockP := &mockExtensionProxyProvider{
		DefaultLocalProvider: &models.DefaultLocalProvider{},
		err:                  models.ErrInvalidExtensionProxyPath("/invalid/path"),
	}

	req := httptest.NewRequest(http.MethodGet, "/invalid/path", nil)
	rec := httptest.NewRecorder()

	h.ExtensionsHandler(rec, req, nil, nil, mockP)

	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), models.ErrInvalidExtensionProxyPathCode) {
		t.Fatalf("expected HTTP 400 with error code %q, got %d (body: %s)", models.ErrInvalidExtensionProxyPathCode, rec.Code, rec.Body.String())
	}
}

// TestExtensionsHandler_MalformedRemoteProviderURLReturnsBadGateway drives the real
// RemoteProvider.ExtensionProxy with a RemoteProviderURL that url.Parse rejects (it holds
// a control character). The parse error must come back as a 502, not a panic and not the
// 400 reserved for a bad client path.
func TestExtensionsHandler_MalformedRemoteProviderURLReturnsBadGateway(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{log: log}
	provider := &models.RemoteProvider{RemoteProviderURL: "http://remote.example\x7f", Log: log}

	req := httptest.NewRequest(http.MethodGet, "/api/extensions/api/identity/users", nil)
	req.AddCookie(&http.Cookie{Name: models.TokenCookieName, Value: "test-token"})
	rec := httptest.NewRecorder()

	h.ExtensionsHandler(rec, req, nil, nil, provider)

	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), ErrExtensionProxyCode) {
		t.Fatalf("expected HTTP 502 with error code %q, got %d (body: %s)", ErrExtensionProxyCode, rec.Code, rec.Body.String())
	}
}

// mockProviderWithPersister wraps mockProvider with a non-nil generic
// persister so tests that depend on reaching the plugin layer are not
// short-circuited by the loadExtensionPlugin nil-persister guard.
type mockProviderWithPersister struct {
	*mockProvider
	db *database.Handler
}

func (m *mockProviderWithPersister) GetGenericPersister() *database.Handler {
	return m.db
}
