package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/models/events"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
)

func TestFetchFileFromURL_RejectsSSRF(t *testing.T) {
	restrictedURLs := []struct {
		name string
		url  string
	}{
		{"IPv4 Loopback", "http://127.0.0.1:9081/api"},
		{"Localhost hostname", "http://localhost:9081/api"},
		{"IPv6 Loopback", "http://[::1]:9081/api"},
		{"AWS/GCP IMDS", "http://169.254.169.254/latest/meta-data/"},
		{"IPv4-mapped IPv6 IMDS", "http://[::ffff:169.254.169.254]/latest/meta-data/"},
		{"GCP metadata hostname", "http://metadata.google.internal/computeMetadata/v1/"},
		{"AWS instance-data hostname", "http://instance-data/latest/meta-data/"},
		{"Private Class A", "http://10.0.0.1/design.yaml"},
		{"Private Class B", "http://172.16.0.1/design.yaml"},
		{"Private Class C", "http://192.168.1.1/design.yaml"},
		{"File scheme", "file:///etc/passwd"},
		{"FTP scheme", "ftp://example.com/design.yaml"},
		{"Empty host", "http:///design.yaml"},
	}

	for _, tc := range restrictedURLs {
		t.Run(tc.name, func(t *testing.T) {
			_, err := fetchFileFromURL(tc.url)
			if err == nil {
				t.Fatalf("fetchFileFromURL(%q) should have failed with SSRF error, but succeeded", tc.url)
			}

			// Ensure error code is models.ErrDoRequestCode
			code := errors.GetCode(err)
			if code != models.ErrDoRequestCode {
				t.Errorf("expected error code %q, got %q (err: %v)", models.ErrDoRequestCode, code, err)
			}
		})
	}
}

func TestResolveImportVariant_URLImportSSRF(t *testing.T) {
	const restrictedURL = "http://169.254.169.254/latest/meta-data/"
	designName := "Malicious Design"

	body := pattern.MesheryPatternImportRequestBody{}
	if err := body.FromMesheryPatternImportURLPayload(pattern.MesheryPatternImportURLPayload{
		Name: &designName,
		Url:  restrictedURL,
	}); err != nil {
		t.Fatalf("failed to construct import request body: %v", err)
	}

	variant, err := resolveImportVariant(body)
	if err == nil {
		t.Fatal("expected resolveImportVariant to reject restricted URL, but it succeeded")
	}

	// Verify the variant still carries the URL so the downstream event logs the source
	if variant.File.FileName != restrictedURL {
		t.Errorf("expected variant.File.FileName to preserve %q, got %q", restrictedURL, variant.File.FileName)
	}
	if variant.Name != designName {
		t.Errorf("expected variant.Name to preserve %q, got %q", designName, variant.Name)
	}

	if !strings.Contains(err.Error(), "restricted") && !strings.Contains(err.Error(), "forbidden") && !strings.Contains(err.Error(), "unable to make") {
		t.Errorf("unexpected error message: %v", err)
	}
}

type mockImportProvider struct {
	*models.DefaultLocalProvider
	token    string
	tokenErr error
}

func (m *mockImportProvider) GetProviderToken(_ *http.Request) (string, error) {
	if m.tokenErr != nil {
		return "", m.tokenErr
	}
	if m.token != "" {
		return m.token, nil
	}
	return "test-token", nil
}

func (m *mockImportProvider) PersistEvent(event events.Event, _ string) (models.PersistedEvent, error) {
	return models.PersistedEvent{Event: &event, Disposition: models.EventCreated}, nil
}

func TestDesignFileImportHandler_NilUser_ReturnsUnauthorized(t *testing.T) {
	h := &Handler{}
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/import", strings.NewReader("{}"))
	rec := httptest.NewRecorder()

	h.DesignFileImportHandler(rec, req, nil, nil, &mockImportProvider{})

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for nil user, got %d", rec.Code)
	}
}

func TestDesignFileImportHandler_NilProvider_ReturnsInternalServerError(t *testing.T) {
	h := &Handler{}
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/import", strings.NewReader("{}"))
	rec := httptest.NewRecorder()
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	h.DesignFileImportHandler(rec, req, nil, user, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for nil provider, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrNilProviderCode {
		t.Fatalf("expected error code %s, got %s", ErrNilProviderCode, decoded.Code)
	}
}

func TestDesignFileImportHandler_NilSystemID_DoesNotPanic(t *testing.T) {
	h := &Handler{
		SystemID: nil,
		config:   &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
	}
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/import", strings.NewReader("invalid json"))
	rec := httptest.NewRecorder()
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	provider := &mockImportProvider{}

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("DesignFileImportHandler panicked on nil SystemID: %v", r)
		}
	}()

	h.DesignFileImportHandler(rec, req, nil, user, provider)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 BadRequest for invalid body, got %d", rec.Code)
	}
}

func TestDesignFileImportHandler_NilLogger_DoesNotPanic(t *testing.T) {
	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		SystemID: &systemID,
		log:      nil,
		config:   &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
	}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	provider := &mockImportProvider{}

	t.Run("nil log on invalid request body", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/pattern/import", strings.NewReader("invalid json"))
		rec := httptest.NewRecorder()
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panicked with nil logger on invalid body: %v", r)
			}
		}()
		h.DesignFileImportHandler(rec, req, nil, user, provider)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 BadRequest, got %d", rec.Code)
		}
	})

	t.Run("nil log on token retrieval failure", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/pattern/import", strings.NewReader("{}"))
		rec := httptest.NewRecorder()
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panicked with nil logger on token error: %v", r)
			}
		}()
		errProvider := &mockImportProvider{tokenErr: fmt.Errorf("token failed")}
		h.DesignFileImportHandler(rec, req, nil, user, errProvider)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 InternalServerError, got %d", rec.Code)
		}
	})

	t.Run("nil log on rejected token with nil error", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/pattern/import", strings.NewReader("{}"))
		rec := httptest.NewRecorder()
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panicked with nil logger on rejected token: %v", r)
			}
		}()
		rejectedProvider := &mockImportProvider{token: " "}
		h.DesignFileImportHandler(rec, req, nil, user, rejectedProvider)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("expected 500 InternalServerError, got %d", rec.Code)
		}
	})

	t.Run("nil log on file import reaching conversion", func(t *testing.T) {
		importBody := pattern.MesheryPatternImportRequestBody{}
		if err := importBody.FromMesheryPatternImportFilePayload(pattern.MesheryPatternImportFilePayload{
			File:     []byte("dummy content"),
			FileName: "unsupported.txt",
		}); err != nil {
			t.Fatalf("failed to construct import request body: %v", err)
		}
		rawJSON, err := json.Marshal(importBody)
		if err != nil {
			t.Fatalf("failed to marshal request body: %v", err)
		}

		req := httptest.NewRequest(http.MethodPost, "/api/pattern/import", bytes.NewReader(rawJSON))
		rec := httptest.NewRecorder()
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panicked with nil logger on file import conversion: %v", r)
			}
		}()
		h.DesignFileImportHandler(rec, req, nil, user, provider)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 BadRequest for unsupported file format, got %d", rec.Code)
		}
	})
}

func TestConvertFileToDesign_NilLogger_DoesNotPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("ConvertFileToDesign panicked with nil logger: %v", r)
		}
	}()

	fileToImport := FileToImport{
		FileName: "unsupported.txt",
		Data:     []byte("test data"),
	}

	_, _, err := ConvertFileToDesign(fileToImport, nil, nil)
	if err == nil {
		t.Fatal("expected error for unsupported file extension, got nil")
	}
}

func TestDesignFileImportHandler_RejectedToken_NilError_ReturnsInternalServerErrorWithoutPanic(t *testing.T) {
	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		SystemID: &systemID,
		config:   &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
	}
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/import", strings.NewReader("{}"))
	rec := httptest.NewRecorder()
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	provider := &mockImportProvider{token: " "}

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("DesignFileImportHandler panicked when token is rejected with nil error: %v", r)
		}
	}()

	h.DesignFileImportHandler(rec, req, nil, user, provider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 InternalServerError for rejected token, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrRetrieveUserTokenCode {
		t.Fatalf("expected error code %s, got %s", ErrRetrieveUserTokenCode, decoded.Code)
	}
}

func TestExtractSavedDesignID(t *testing.T) {
	sliceID := uuid.Must(uuid.NewV4())
	singleID := uuid.Must(uuid.NewV4())
	fallbackID := uuid.Must(uuid.NewV4())

	sliceByt, err := json.Marshal([]models.MesheryPattern{{ID: &sliceID}})
	if err != nil {
		t.Fatalf("marshal slice: %v", err)
	}
	if got, ok := extractSavedDesignID(sliceByt, nil); !ok || got != sliceID {
		t.Fatalf("expected slice ID %s, got %s (ok=%v)", sliceID, got, ok)
	}

	singleByt, err := json.Marshal(models.MesheryPattern{ID: &singleID})
	if err != nil {
		t.Fatalf("marshal single: %v", err)
	}
	if got, ok := extractSavedDesignID(singleByt, nil); !ok || got != singleID {
		t.Fatalf("expected single ID %s, got %s (ok=%v)", singleID, got, ok)
	}

	if got, ok := extractSavedDesignID([]byte("invalid"), &models.MesheryPattern{ID: &fallbackID}); !ok || got != fallbackID {
		t.Fatalf("expected fallback ID %s, got %s (ok=%v)", fallbackID, got, ok)
	}

	if got, ok := extractSavedDesignID([]byte("{}"), nil); ok || got != uuid.Nil {
		t.Fatalf("expected no ID, got %s (ok=%v)", got, ok)
	}

	if got, ok := extractSavedDesignID([]byte("[]"), nil); ok || got != uuid.Nil {
		t.Fatalf("expected no ID for empty slice, got %s (ok=%v)", got, ok)
	}

	nilFirstByt, err := json.Marshal([]models.MesheryPattern{{}, {ID: &sliceID}})
	if err != nil {
		t.Fatalf("marshal nil-first slice: %v", err)
	}
	if got, ok := extractSavedDesignID(nilFirstByt, nil); !ok || got != sliceID {
		t.Fatalf("expected second element ID %s when first is nil, got %s (ok=%v)", sliceID, got, ok)
	}
}

func TestDesignFileImportHandler_SuccessEventUsesSavedDesignIDAsActedUpon(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	seedTestComponentOfKind(t, rm, "Deployment", "apps/v1")

	systemID := uuid.Must(uuid.NewV4())
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	h := &Handler{
		SystemID:        &systemID,
		registryManager: rm,
		config:          &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
	}

	responseID := uuid.Must(uuid.NewV4())
	mutatedID := uuid.Must(uuid.NewV4())
	var persistedEvents []*events.Event
	provider := &recordingImportProvider{
		responseID: responseID,
		mutatedID:  mutatedID,
		onPersist: func(e *events.Event) {
			persistedEvents = append(persistedEvents, e)
		},
	}

	chartBytes := packageHelmChart(t, map[string]string{
		"Chart.yaml":          "apiVersion: v2\nname: shop\nversion: 0.1.0\n",
		"templates/shop.yaml": deploymentTemplate("api", "api:1"),
	})
	designName := "one"
	fileName := "a.tgz"
	var body pattern.MesheryPatternImportRequestBody
	if err := body.FromMesheryPatternImportFilePayload(pattern.MesheryPatternImportFilePayload{
		Name:     &designName,
		FileName: fileName,
		File:     chartBytes,
	}); err != nil {
		t.Fatalf("build import payload: %v", err)
	}
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/pattern/import", bytes.NewReader(payload))
	rec := httptest.NewRecorder()
	h.DesignFileImportHandler(rec, req, nil, user, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(persistedEvents) != 1 {
		t.Fatalf("expected 1 persisted event, got %d", len(persistedEvents))
	}
	ev := persistedEvents[0]
	if ev.ActedUpon != responseID {
		t.Fatalf("expected ActedUpon %s (response ID), got %s", responseID, ev.ActedUpon)
	}
	if ev.Owner == nil || *ev.Owner != user.ID {
		t.Fatalf("expected owner %s, got %v", user.ID, ev.Owner)
	}
}

type recordingImportProvider struct {
	mockImportProvider
	responseID uuid.UUID
	mutatedID  uuid.UUID
	onPersist  func(*events.Event)
}

func (p *recordingImportProvider) GetProviderToken(_ *http.Request) (string, error) {
	return "test-token", nil
}

func (p *recordingImportProvider) SaveMesheryPattern(_ string, pat *models.MesheryPattern) ([]byte, error) {
	respPattern := *pat
	respPattern.ID = &p.responseID
	pat.ID = &p.mutatedID
	return json.Marshal([]models.MesheryPattern{respPattern})
}

func (p *recordingImportProvider) PersistEvent(event events.Event, _ string) (models.PersistedEvent, error) {
	if p.onPersist != nil {
		p.onPersist(&event)
	}
	return models.PersistedEvent{}, nil
}

func TestLowerFileExtension(t *testing.T) {
	tests := map[string]string{
		"App.YAML":         "App.yaml",
		"app.yml":          "app.yml",
		"Chart.TGZ":        "Chart.tgz",
		"Chart.TAR.GZ":     "Chart.tar.gz",
		"Chart.Tar.Gz":     "Chart.tar.gz",
		"My.Design.JSON":   "My.Design.json",
		"backup.TAR":       "backup.tar",
		"notes.GZ":         "notes.gz",
		"README":           "README",
		"":                 "",
		"Archive.ZIP":      "Archive.zip",
		"https://x/A.YAML": "https://x/A.yaml",
	}
	for in, want := range tests {
		if got := lowerFileExtension(in); got != want {
			t.Errorf("lowerFileExtension(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDesignFileImportHandler_AcceptsLargeUIFileArrayImport(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	seedTestComponentOfKind(t, rm, "Deployment", "apps/v1")

	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	h := &Handler{
		registryManager: rm,
		config:          &models.HandlerConfig{EventBroadcaster: &models.Broadcast{}},
	}
	provider := &recordingImportProvider{responseID: uuid.Must(uuid.NewV4())}

	// A 4 MiB raw manifest: the largest file size the 16 MiB body cap is meant
	// to accept in the UI's number-array encoding.
	const rawFileSize = 4 << 20
	base := deploymentTemplate("api", "api:1")
	manifest := base + "#" + strings.Repeat("a", rawFileSize-len(base)-2) + "\n"
	if len(manifest) != rawFileSize {
		t.Fatalf("expected %d raw bytes, got %d", rawFileSize, len(manifest))
	}

	// Encode `file` exactly like the UI does (getUnit8ArrayDecodedFile): a JSON
	// array with one 0-255 number per byte instead of base64.
	var payload bytes.Buffer
	payload.WriteString(`{"name":"large","fileName":"large.yaml","file":[`)
	for i, b := range manifest {
		if i > 0 {
			payload.WriteByte(',')
		}
		payload.WriteString(strconv.Itoa(int(b)))
	}
	payload.WriteString(`]}`)
	if payload.Len() > maxDesignImportPayloadSize {
		t.Fatalf("UI-encoded %d-byte manifest is %d bytes, larger than the %d-byte body cap", len(manifest), payload.Len(), maxDesignImportPayloadSize)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/pattern/import", bytes.NewReader(payload.Bytes()))
	rec := httptest.NewRecorder()
	h.DesignFileImportHandler(rec, req, nil, user, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for a %d-byte manifest in UI number-array encoding (%d-byte body), got %d: %s", len(manifest), payload.Len(), rec.Code, rec.Body.String())
	}
	var saved []models.MesheryPattern
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode saved design: %v", err)
	}
	if len(saved) != 1 || !bytes.Equal(saved[0].SourceContent, []byte(manifest)) {
		t.Fatalf("expected the saved design to keep the %d-byte source content, got %d records", len(manifest), len(saved))
	}
}

func TestDesignFileImportHandler_OversizedBody_ReturnsRequestEntityTooLarge(t *testing.T) {
	h := &Handler{}
	oversized := bytes.Repeat([]byte("a"), maxDesignImportPayloadSize+1)
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/import", bytes.NewReader(oversized))
	rec := httptest.NewRecorder()
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	h.DesignFileImportHandler(rec, req, nil, user, &mockImportProvider{})

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 RequestEntityTooLarge for an oversized body, got %d", rec.Code)
	}
	decoded := decodeErrorBody(t, rec.Body.Bytes())
	if decoded.Code != ErrRequestBodyCode {
		t.Fatalf("expected error code %s, got %s", ErrRequestBodyCode, decoded.Code)
	}
}
