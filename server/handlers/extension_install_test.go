package handlers

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// newTestLocalProvider returns an initialized DefaultLocalProvider with
// LocalProviderType set, representing a real local provider instance for tests.
func newTestLocalProvider() *models.DefaultLocalProvider {
	lp := &models.DefaultLocalProvider{}
	lp.Initialize()
	return lp
}

// TestInstallExtensionHandler_NilProvider_ReturnsInternalServerError verifies that
// InstallExtensionHandler safely guards against a nil provider without triggering
// a SIGSEGV runtime panic, returning HTTP 500 with a structured JSON error envelope.
func TestInstallExtensionHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(`{"extType":"navigator"}`))
	rec := httptest.NewRecorder()
	userID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate user id: %v", err)
	}

	h.InstallExtensionHandler(rec, req, nil, &models.User{ID: userID}, nil)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Equal(t, "provider not initialized", errBody.Error)
}

// TestRemoveExtensionHandler_NilProvider_ReturnsInternalServerError verifies that
// RemoveExtensionHandler safely guards against a nil provider without triggering
// a SIGSEGV runtime panic, returning HTTP 500 with a structured JSON error envelope.
func TestRemoveExtensionHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/delete", strings.NewReader(`{"extType":"navigator","title":"MeshMap"}`))
	rec := httptest.NewRecorder()
	userID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate user id: %v", err)
	}

	h.RemoveExtensionHandler(rec, req, nil, &models.User{ID: userID}, nil)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Equal(t, "provider not initialized", errBody.Error)
}

// TestInstallExtensionHandler_RemoteProviderReturnsNotImplemented verifies that
// attempting to install an extension using a remote provider returns HTTP 501 Not Implemented
// with a structured JSON error envelope.
func TestInstallExtensionHandler_RemoteProviderReturnsNotImplemented(t *testing.T) {
	remote := &models.RemoteProvider{
		ProviderProperties: models.ProviderProperties{
			ProviderType: models.RemoteProviderType,
		},
	}
	h := newTestHandler(t, map[string]models.Provider{}, "")
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(`{"extType":"navigator"}`))
	rec := httptest.NewRecorder()
	userID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate user id: %v", err)
	}

	h.InstallExtensionHandler(rec, req, nil, &models.User{ID: userID}, remote)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusNotImplemented, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Contains(t, errBody.Error, "install extension is currently supported only for the local provider")
}

// TestRemoveExtensionHandler_RemoteProviderReturnsNotImplemented verifies that
// attempting to remove an extension using a remote provider returns HTTP 501 Not Implemented
// with a structured JSON error envelope.
func TestRemoveExtensionHandler_RemoteProviderReturnsNotImplemented(t *testing.T) {
	remote := &models.RemoteProvider{
		ProviderProperties: models.ProviderProperties{
			ProviderType: models.RemoteProviderType,
		},
	}
	h := newTestHandler(t, map[string]models.Provider{}, "")
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/delete", strings.NewReader(`{"extType":"navigator","title":"MeshMap"}`))
	rec := httptest.NewRecorder()
	userID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate user id: %v", err)
	}

	h.RemoveExtensionHandler(rec, req, nil, &models.User{ID: userID}, remote)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusNotImplemented, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Contains(t, errBody.Error, "remove extension is currently supported only for the local provider")
}

// TestInstallExtensionHandler_PayloadTooLarge_ReturnsEntityTooLarge verifies that
// payloads exceeding the 4MB payload limit are rejected with HTTP 413 and a structured error envelope.
func TestInstallExtensionHandler_PayloadTooLarge_ReturnsEntityTooLarge(t *testing.T) {
	provider := newTestLocalProvider()
	h := newTestHandler(t, map[string]models.Provider{}, "")
	oversizedBody := bytes.Repeat([]byte("a"), maxExtensionPayloadSize+10)
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", bytes.NewReader(oversizedBody))
	rec := httptest.NewRecorder()
	userID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate user id: %v", err)
	}

	h.InstallExtensionHandler(rec, req, nil, &models.User{ID: userID}, provider)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Contains(t, errBody.Error, "request body exceeds maximum allowed size")
}

// TestRemoveExtensionHandler_PayloadTooLarge_ReturnsEntityTooLarge verifies that
// removal payloads exceeding the 4MB payload limit are rejected with HTTP 413 and a structured error envelope.
func TestRemoveExtensionHandler_PayloadTooLarge_ReturnsEntityTooLarge(t *testing.T) {
	provider := newTestLocalProvider()
	h := newTestHandler(t, map[string]models.Provider{}, "")
	oversizedBody := bytes.Repeat([]byte("a"), maxExtensionPayloadSize+10)
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/delete", bytes.NewReader(oversizedBody))
	rec := httptest.NewRecorder()
	userID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate user id: %v", err)
	}

	h.RemoveExtensionHandler(rec, req, nil, &models.User{ID: userID}, provider)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Contains(t, errBody.Error, "request body exceeds maximum allowed size")
}

// TestInstallExtensionHandler_EmptyBody_ReturnsBadRequest verifies that
// an empty request body returns HTTP 400 Bad Request with a structured JSON error envelope.
func TestInstallExtensionHandler_EmptyBody_ReturnsBadRequest(t *testing.T) {
	provider := newTestLocalProvider()
	h := newTestHandler(t, map[string]models.Provider{}, "")
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(""))
	rec := httptest.NewRecorder()
	userID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate user id: %v", err)
	}

	h.InstallExtensionHandler(rec, req, nil, &models.User{ID: userID}, provider)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Equal(t, "empty request body", errBody.Error)
}

// TestRemoveExtensionHandler_EmptyBody_ReturnsBadRequest verifies that
// an empty request body returns HTTP 400 Bad Request with a structured JSON error envelope.
func TestRemoveExtensionHandler_EmptyBody_ReturnsBadRequest(t *testing.T) {
	provider := newTestLocalProvider()
	h := newTestHandler(t, map[string]models.Provider{}, "")
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/delete", strings.NewReader(""))
	rec := httptest.NewRecorder()
	userID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate user id: %v", err)
	}

	h.RemoveExtensionHandler(rec, req, nil, &models.User{ID: userID}, provider)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Equal(t, "empty request body", errBody.Error)
}

// TestInstallExtensionHandler_InvalidJSON_ReturnsBadRequest verifies that
// malformed JSON request bodies return HTTP 400 Bad Request with the standard MeshKit unmarshal error code.
func TestInstallExtensionHandler_InvalidJSON_ReturnsBadRequest(t *testing.T) {
	provider := newTestLocalProvider()
	h := newTestHandler(t, map[string]models.Provider{}, "")
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(`{"extType":`))
	rec := httptest.NewRecorder()
	userID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate user id: %v", err)
	}

	h.InstallExtensionHandler(rec, req, nil, &models.User{ID: userID}, provider)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Equal(t, models.ErrUnmarshalCode, errBody.Code)
	assert.NotEmpty(t, errBody.Error)
	assert.NotEmpty(t, errBody.ProbableCause)
	assert.NotEmpty(t, errBody.SuggestedRemediation)
}

// TestRemoveExtensionHandler_InvalidJSON_ReturnsBadRequest verifies that
// malformed JSON request bodies return HTTP 400 Bad Request with the standard MeshKit unmarshal error code.
func TestRemoveExtensionHandler_InvalidJSON_ReturnsBadRequest(t *testing.T) {
	provider := newTestLocalProvider()
	h := newTestHandler(t, map[string]models.Provider{}, "")
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/delete", strings.NewReader(`{"extType":`))
	rec := httptest.NewRecorder()
	userID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate user id: %v", err)
	}

	h.RemoveExtensionHandler(rec, req, nil, &models.User{ID: userID}, provider)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Equal(t, models.ErrUnmarshalCode, errBody.Code)
	assert.NotEmpty(t, errBody.Error)
	assert.NotEmpty(t, errBody.ProbableCause)
	assert.NotEmpty(t, errBody.SuggestedRemediation)
}

// TestInstallExtensionHandler_Success_ReturnsEmptyJSON verifies that installing an
// extension with valid metadata succeeds, returning HTTP 200, Content-Type: application/json,
// and an empty JSON object {}.
func TestInstallExtensionHandler_Success_ReturnsEmptyJSON(t *testing.T) {
	provider := newTestLocalProvider()
	h := newTestHandler(t, map[string]models.Provider{}, "")
	payload := `{"extType":"account","extensionMetadata":{"title":"Custom Account Extension"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(payload))
	rec := httptest.NewRecorder()

	h.InstallExtensionHandler(rec, req, nil, nil, provider)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	assert.Equal(t, "{}", strings.TrimSpace(rec.Body.String()))
	require.Len(t, provider.Extensions.Account, 1)
	assert.Equal(t, "Custom Account Extension", provider.Extensions.Account[0].Title)
}

// TestRemoveExtensionHandler_Success_ReturnsEmptyJSON verifies that removing an
// existing extension succeeds, returning HTTP 200, Content-Type: application/json,
// and an empty JSON object {}.
func TestRemoveExtensionHandler_Success_ReturnsEmptyJSON(t *testing.T) {
	provider := newTestLocalProvider()
	err := provider.InstallExtension("account", "", map[string]interface{}{"title": "Custom Account Extension"})
	require.NoError(t, err)
	require.Len(t, provider.Extensions.Account, 1)

	h := newTestHandler(t, map[string]models.Provider{}, "")
	payload := `{"extType":"account","title":"Custom Account Extension"}`
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/delete", strings.NewReader(payload))
	rec := httptest.NewRecorder()

	h.RemoveExtensionHandler(rec, req, nil, nil, provider)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	assert.Equal(t, "{}", strings.TrimSpace(rec.Body.String()))
	assert.Empty(t, provider.Extensions.Account)
}

// TestRemoveExtensionHandler_ExtensionNotFound_ReturnsInternalServerError verifies that
// attempting to remove a non-existent extension returns HTTP 500 with a structured error envelope.
func TestRemoveExtensionHandler_ExtensionNotFound_ReturnsInternalServerError(t *testing.T) {
	provider := newTestLocalProvider()
	h := newTestHandler(t, map[string]models.Provider{}, "")
	payload := `{"extType":"account","title":"NonExistentExtension"}`
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/delete", strings.NewReader(payload))
	rec := httptest.NewRecorder()

	h.RemoveExtensionHandler(rec, req, nil, nil, provider)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Contains(t, errBody.Error, "failed to remove extension")
	assert.Contains(t, errBody.Error, "not found")
}

// TestInstallExtensionHandler_UnsupportedType_ReturnsInternalServerError verifies that
// attempting to install an unsupported extension type returns HTTP 500 with a structured error envelope.
func TestInstallExtensionHandler_UnsupportedType_ReturnsInternalServerError(t *testing.T) {
	provider := newTestLocalProvider()
	h := newTestHandler(t, map[string]models.Provider{}, "")
	payload := `{"extType":"unsupported","extensionMetadata":{"title":"MyExt"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(payload))
	rec := httptest.NewRecorder()

	h.InstallExtensionHandler(rec, req, nil, nil, provider)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Contains(t, errBody.Error, "failed to install extension")
	assert.Contains(t, errBody.Error, "unsupported extension type")
}

// TestRemoveExtensionHandler_UnsupportedType_ReturnsInternalServerError verifies that
// attempting to remove an unsupported extension type returns HTTP 500 with a structured error envelope.
func TestRemoveExtensionHandler_UnsupportedType_ReturnsInternalServerError(t *testing.T) {
	provider := newTestLocalProvider()
	h := newTestHandler(t, map[string]models.Provider{}, "")
	payload := `{"extType":"unsupported","title":"MyExt"}`
	req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/delete", strings.NewReader(payload))
	rec := httptest.NewRecorder()

	h.RemoveExtensionHandler(rec, req, nil, nil, provider)
	resp := rec.Result()
	defer func() {
		_ = resp.Body.Close()
	}()

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	errBody := decodeErrorBody(t, rec.Body.Bytes())
	assert.Contains(t, errBody.Error, "failed to remove extension")
	assert.Contains(t, errBody.Error, "unsupported extension type")
}

// TestPersistLocalProviderCapabilitiesForUser_NilSafety verifies that
// persistLocalProviderCapabilitiesForUser handles nil user and nil provider
// without panicking or failing.
func TestPersistLocalProviderCapabilitiesForUser_NilSafety(t *testing.T) {
	if err := persistLocalProviderCapabilitiesForUser(nil, nil); err != nil {
		t.Fatalf("expected nil error for nil inputs, got %v", err)
	}

	userID, err := uuid.NewV4()
	if err != nil {
		t.Fatalf("failed to generate user id: %v", err)
	}
	user := &models.User{ID: userID}
	if err := persistLocalProviderCapabilitiesForUser(user, nil); err != nil {
		t.Fatalf("expected nil error for nil provider, got %v", err)
	}

	nilUser := &models.User{ID: uuid.Nil}
	if err := persistLocalProviderCapabilitiesForUser(nilUser, nil); err != nil {
		t.Fatalf("expected nil error for zero-UUID user, got %v", err)
	}
}

func TestInstallExtensionHandler_ConcurrentPersistCapabilities_NoRace(t *testing.T) {
	dsn := "file:ext_install_race_" + uuid.Must(uuid.NewV4()).String() + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&models.UserCapabilities{}))

	lp := newTestLocalProvider()
	lp.UserCapabilitiesPersister = &models.UserCapabilitiesPersister{DB: &database.Handler{DB: db}}
	h := newTestHandler(t, map[string]models.Provider{"Local": lp}, "")
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	const workers = 4
	const iterations = 20
	codes := make(chan int, workers*iterations)

	var wg sync.WaitGroup
	for g := 0; g < workers; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				payload := `{"extType":"account","extensionMetadata":{"title":"Custom Account Extension"}}`
				req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(payload))
				rec := httptest.NewRecorder()
				h.InstallExtensionHandler(rec, req, nil, user, lp)
				codes <- rec.Code
			}
		}()
	}
	wg.Wait()
	close(codes)

	for code := range codes {
		require.Equal(t, http.StatusOK, code)
	}
}

func TestExtensionHandlers_ConcurrentPersistDoesNotOverwriteWithStaleSnapshot(t *testing.T) {
	dsn := "file:ext_persist_order_" + uuid.Must(uuid.NewV4()).String() + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&models.UserCapabilities{}))

	lp := newTestLocalProvider()
	lp.UserCapabilitiesPersister = &models.UserCapabilitiesPersister{DB: &database.Handler{DB: db}}
	h := newTestHandler(t, map[string]models.Provider{"Local": lp}, "")
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	seedReq := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(`{"extType":"account","extensionMetadata":{"title":"ExtA"}}`))
	seedRec := httptest.NewRecorder()
	h.InstallExtensionHandler(seedRec, seedReq, nil, user, lp)
	require.Equal(t, http.StatusOK, seedRec.Code)

	write1Started := make(chan struct{})
	req2Done := make(chan struct{})
	var arrivals atomic.Int32
	require.NoError(t, db.Callback().Update().Before("gorm:begin_transaction").Register("test:stale-persist-order", func(tx *gorm.DB) {
		if arrivals.Add(1) == 1 {
			close(write1Started)
			select {
			case <-req2Done:
			case <-time.After(50 * time.Millisecond):
			}
		}
	}))

	var rec1Code, rec2Code int
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/install", strings.NewReader(`{"extType":"account","extensionMetadata":{"title":"ExtB"}}`))
		rec := httptest.NewRecorder()
		h.InstallExtensionHandler(rec, req, nil, user, lp)
		rec1Code = rec.Code
	}()

	select {
	case <-write1Started:
	case <-time.After(5 * time.Second):
		t.Fatal("first DB write never started")
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(req2Done)
		req := httptest.NewRequest(http.MethodPost, "/api/provider/extension/remove", strings.NewReader(`{"extType":"account","title":"ExtB"}`))
		rec := httptest.NewRecorder()
		h.RemoveExtensionHandler(rec, req, nil, user, lp)
		rec2Code = rec.Code
	}()

	wg.Wait()
	require.Equal(t, http.StatusOK, rec1Code)
	require.Equal(t, http.StatusOK, rec2Code)

	inMemory := lp.GetProviderProperties()
	require.Len(t, inMemory.Extensions.Account, 1)
	require.Equal(t, "ExtA", inMemory.Extensions.Account[0].Title)

	persisted, err := lp.ReadCapabilitiesForUser(user.ID.String())
	require.NoError(t, err)
	require.Len(t, persisted.Extensions.Account, 1)
	assert.Equal(t, "ExtA", persisted.Extensions.Account[0].Title)
}
