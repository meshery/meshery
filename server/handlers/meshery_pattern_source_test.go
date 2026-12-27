package handlers

import (
	"archive/tar"
	"bytes"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/stretchr/testify/require"
)

type mockPatternSourceProvider struct {
	*models.DefaultLocalProvider
	token         string
	sourceContent []byte
	sourceErr     error
}

func newMockPatternSourceProvider(token string, content []byte, err error) *mockPatternSourceProvider {
	base := &models.DefaultLocalProvider{}
	base.Initialize()
	return &mockPatternSourceProvider{
		DefaultLocalProvider: base,
		token:                token,
		sourceContent:        content,
		sourceErr:            err,
	}
}

func (m *mockPatternSourceProvider) GetProviderToken(r *http.Request) (string, error) {
	return m.token, nil
}

func (m *mockPatternSourceProvider) GetDesignSourceContent(token, designID string) ([]byte, error) {
	if m.sourceErr != nil {
		return nil, m.sourceErr
	}
	return m.sourceContent, nil
}

func TestDownloadMesheryPatternHandler_InvalidPathUUID_ReturnsBadRequest(t *testing.T) {
	tests := []struct {
		name string
		id   string
	}{
		{name: "empty id", id: ""},
		{name: "malformed id", id: "not-a-uuid"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

			req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+tc.id, nil)
			req = mux.SetURLVars(req, map[string]string{"id": tc.id})
			rec := httptest.NewRecorder()

			h.DownloadMesheryPatternHandler(rec, req, nil, authUser, newMockPatternSourceProvider("test-token", nil, nil))

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status 400 Bad Request, got %d (body: %s)", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), models.ErrInvalidUUIDValueCode) {
				t.Errorf("expected response to contain %q, got %s", models.ErrInvalidUUIDValueCode, rec.Body.String())
			}
		})
	}
}

func TestGetMesheryPatternSourceHandler_InvalidPathUUID_ReturnsBadRequest(t *testing.T) {
	tests := []struct {
		name string
		id   string
	}{
		{name: "empty id", id: ""},
		{name: "malformed id", id: "not-a-uuid"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

			req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+tc.id+"/k8smanifest", nil)
			req = mux.SetURLVars(req, map[string]string{"id": tc.id, "sourcetype": "k8smanifest"})
			rec := httptest.NewRecorder()

			h.GetMesheryPatternSourceHandler(rec, req, nil, authUser, newMockPatternSourceProvider("test-token", nil, nil))

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected status 400 Bad Request, got %d (body: %s)", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), models.ErrInvalidUUIDValueCode) {
				t.Errorf("expected response to contain %q, got %s", models.ErrInvalidUUIDValueCode, rec.Body.String())
			}
		})
	}
}

func TestGetMesheryPatternSourceHandler_Success_Yaml(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	patID := uuid.Must(uuid.NewV4())
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}
	sampleYAML := []byte("apiVersion: v1\nkind: Pod\nmetadata:\n  name: test-pod\n")

	mockProvider := newMockPatternSourceProvider("test-token", sampleYAML, nil)

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/pattern/download/%s/k8smanifest", patID.String()), nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String(), "sourcetype": "k8smanifest"})
	rec := httptest.NewRecorder()

	h.GetMesheryPatternSourceHandler(rec, req, nil, authUser, mockProvider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 OK, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if contentType := rec.Header().Get("Content-Type"); contentType != "application/x-yaml" {
		t.Errorf("expected Content-Type application/x-yaml, got %s", contentType)
	}
	if !bytes.Equal(rec.Body.Bytes(), sampleYAML) {
		t.Errorf("expected body %q, got %q", string(sampleYAML), rec.Body.String())
	}
}

func TestGetMesheryPatternSourceHandler_Success_HelmChart(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	patID := uuid.Must(uuid.NewV4())
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}
	sampleTar := []byte("fake-tar-binary-content")

	mockProvider := newMockPatternSourceProvider("test-token", sampleTar, nil)

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/pattern/download/%s/helmchart", patID.String()), nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String(), "sourcetype": "helmchart"})
	rec := httptest.NewRecorder()

	h.GetMesheryPatternSourceHandler(rec, req, nil, authUser, mockProvider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200 OK, got %d (body: %s)", rec.Code, rec.Body.String())
	}
	if contentType := rec.Header().Get("Content-Type"); contentType != "application/x-tar" {
		t.Errorf("expected Content-Type application/x-tar, got %s", contentType)
	}
	if !bytes.Equal(rec.Body.Bytes(), sampleTar) {
		t.Errorf("expected body %q, got %q", string(sampleTar), rec.Body.String())
	}
}

func TestGetMesheryPatternSourceHandler_NotFound_Returns404(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	patID := uuid.Must(uuid.NewV4())
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	notFoundErr := models.ErrResultNotFound(fmt.Errorf("design not found"))
	mockProvider := newMockPatternSourceProvider("test-token", nil, notFoundErr)

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/pattern/download/%s/k8smanifest", patID.String()), nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String(), "sourcetype": "k8smanifest"})
	rec := httptest.NewRecorder()

	h.GetMesheryPatternSourceHandler(rec, req, nil, authUser, mockProvider)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected status 404 Not Found, got %d (body: %s)", rec.Code, rec.Body.String())
	}
}

func TestGetMesheryPatternSourceHandler_InternalServerError_Returns500(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	patID := uuid.Must(uuid.NewV4())
	authUser := &models.User{ID: uuid.Must(uuid.NewV4())}

	dbErr := models.ErrDBRead(fmt.Errorf("database disk error"))
	mockProvider := newMockPatternSourceProvider("test-token", nil, dbErr)

	req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/pattern/download/%s/k8smanifest", patID.String()), nil)
	req = mux.SetURLVars(req, map[string]string{"id": patID.String(), "sourcetype": "k8smanifest"})
	rec := httptest.NewRecorder()

	h.GetMesheryPatternSourceHandler(rec, req, nil, authUser, mockProvider)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500 Internal Server Error, got %d (body: %s)", rec.Code, rec.Body.String())
	}
}

// Original Meshery designs can contain either a text document or an OCI archive.
// The source type alone is not sufficient to determine the response media type.
func TestGetMesheryPatternSourceHandler_Success_OriginalDesign(t *testing.T) {
	archive := legacyOCIExport(t)
	linkedArchive := linkedOCIArchive(t, archive)
	sparseArchive := sparseOCIArchive(t, archive)
	var plainArchive bytes.Buffer
	tw := tar.NewWriter(&plainArchive)
	for _, file := range []struct{ name, content string }{
		{"kustomization.yaml", "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources: [manifest.json]\n"},
		{"manifest.json", `{"apiVersion":"v1","kind":"ConfigMap","metadata":{"name":"example"}}`},
	} {
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: file.name, Size: int64(len(file.content)), Mode: 0o644}))
		_, err := tw.Write([]byte(file.content))
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())

	tests := []struct {
		name        string
		sourceType  string
		content     []byte
		contentType string
		attachment  bool
	}{
		{"OCI archive", "meshery-design", archive, "application/tar", true},
		{"Design archive", string(models.Design), archive, "application/tar", true},
		{"OCI archive with links", "meshery-design", linkedArchive, "application/tar", true},
		{"Design archive with links", string(models.Design), linkedArchive, "application/tar", true},
		{"OCI archive with sparse members", "meshery-design", sparseArchive, "application/tar", true},
		{"Design archive with sparse members", string(models.Design), sparseArchive, "application/tar", true},
		{"non-image tar", "meshery-design", plainArchive.Bytes(), "application/x-yaml", false},
		{"legacy non-image tar", string(models.Design), plainArchive.Bytes(), "application/x-yaml", false},
		{"text design", "meshery-design", []byte(legacyDesignJSON), "application/x-yaml", false},
		{"legacy text design", string(models.Design), []byte(legacyDesignJSON), "application/x-yaml", false},
		{"Kubernetes Manifest archive", string(models.K8sManifest), archive, "application/x-yaml", false},
		{"Docker Compose archive", string(models.DockerCompose), archive, "application/x-yaml", false},
		{"other source archive", "other", archive, "application/x-yaml", false},
		{"Helm Chart text", string(models.HelmChart), []byte(legacyDesignJSON), "application/x-tar", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			patID := uuid.Must(uuid.NewV4())
			authUser := &models.User{ID: uuid.Must(uuid.NewV4())}
			provider := newMockPatternSourceProvider("test-token", tc.content, nil)

			req := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/pattern/download/%s/source", patID.String()), nil)
			req = mux.SetURLVars(req, map[string]string{"id": patID.String(), "sourcetype": tc.sourceType})
			rec := httptest.NewRecorder()

			h.GetMesheryPatternSourceHandler(rec, req, nil, authUser, provider)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected status 200 OK, got %d (body: %s)", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Content-Type"); got != tc.contentType {
				t.Errorf("expected Content-Type %q, got %q", tc.contentType, got)
			}
			disposition := rec.Header().Get("Content-Disposition")
			if tc.attachment {
				kind, params, err := mime.ParseMediaType(disposition)
				if err != nil || kind != "attachment" || params["filename"] != patID.String()+".tar" {
					t.Errorf("expected a .tar attachment for %s, got %q", patID, disposition)
				}
			} else if disposition != "" {
				t.Errorf("unexpected Content-Disposition %q", disposition)
			}
			if !bytes.Equal(rec.Body.Bytes(), tc.content) {
				t.Errorf("downloaded bytes differ from the original source")
			}
		})
	}
}

// TestResolveImageArchiveMember_HardLinkResolvesFromArchiveRoot pins the tar
// link-resolution contract: a hard link (tar.TypeLink) stores its target as an
// archive-root-relative path, whereas a symlink (tar.TypeSymlink) stores it
// relative to the link's own directory (POSIX tar / OCI image-layout). The
// resolver previously joined every link target with the link's directory, so a
// hard link nested in a subdirectory (the real OCI blobs/sha256/ layout)
// resolved to a doubled prefix and was lost. Oracle: the tar format spec, not
// the code under test.
func TestResolveImageArchiveMember_HardLinkResolvesFromArchiveRoot(t *testing.T) {
	// Hard link nested in a subdirectory, with a root-relative target.
	hardLink := map[string]*tar.Header{
		"blobs/sha256/link":   {Name: "blobs/sha256/link", Typeflag: tar.TypeLink, Linkname: "blobs/sha256/target"},
		"blobs/sha256/target": {Name: "blobs/sha256/target", Typeflag: tar.TypeReg},
	}
	if got := resolveImageArchiveMember(hardLink, "blobs/sha256/link"); got != "blobs/sha256/target" {
		// Before the fix this returned "" because the target resolved to
		// blobs/sha256/blobs/sha256/target, which is absent from the archive.
		t.Errorf("hard link in subdirectory: got %q, want %q", got, "blobs/sha256/target")
	}

	// Symlink behavior must be preserved: its target is directory-relative.
	symLink := map[string]*tar.Header{
		"blobs/sha256/link": {Name: "blobs/sha256/link", Typeflag: tar.TypeSymlink, Linkname: "../../members/target"},
		"members/target":    {Name: "members/target", Typeflag: tar.TypeReg},
	}
	if got := resolveImageArchiveMember(symLink, "blobs/sha256/link"); got != "members/target" {
		t.Errorf("symlink resolution regressed: got %q, want %q", got, "members/target")
	}
}
