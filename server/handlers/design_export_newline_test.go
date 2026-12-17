package handlers

import (
	"archive/tar"
	"bytes"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/catalog/v1alpha1"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"go.yaml.in/yaml/v3"
)

// Design downloads must keep a line break at the start of a text (go-yaml/yaml#755).
func TestDownloadDesignKeepsLeadingNewline(t *testing.T) {
	design := "name: demo\nschemaVersion: designs.meshery.io/v1beta1\nversion: 0.0.1\ncomponents:\n- displayName: Demo\n  configuration:\n    data:\n      script: \"\\nabc\\n\"\n"
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: t.TempDir() + "/export.db"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.DBClose() })
	if err := db.AutoMigrate(events.Event{}, models.MesheryPattern{}); err != nil {
		t.Fatal(err)
	}
	rm, err := registry.NewRegistryManager(&db)
	if err != nil {
		t.Fatal(err)
	}
	systemID, patternID, userID := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
	h := &Handler{config: &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("Events")}, log: log, SystemID: &systemID, registryManager: rm}
	base := &models.DefaultLocalProvider{EventsPersister: &models.EventsPersister{DB: &db}, GenericPersister: &db}
	provider := &roundtripProvider{DefaultLocalProvider: base, patterns: map[string]*models.MesheryPattern{
		patternID.String(): {
			ID: &patternID, Name: "demo", PatternFile: design, SourceContent: []byte(design),
			Type:        sql.NullString{String: "design", Valid: true},
			CatalogData: v1alpha1.CatalogData{PatternInfo: "\nabc\n", PatternCaveats: "\nabc\n"},
		},
	}}

	for _, format := range []string{"pkg", "oci"} {
		req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patternID.String()+"?"+format+"=true", nil)
		req = mux.SetURLVars(req, map[string]string{"id": patternID.String()})
		req.Header.Set("token", "test-token")
		rec := httptest.NewRecorder()
		h.DownloadMesheryPatternHandler(rec, req, nil, &models.User{ID: userID}, provider)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s HTTP %d %s", format, rec.Code, rec.Body.String())
		}
		var archive io.Reader = bytes.NewReader(rec.Body.Bytes())
		if format == "oci" {
			data := rec.Body.Bytes()
			img, err := tarball.Image(func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(data)), nil }, nil)
			if err != nil {
				t.Fatal(err)
			}
			layers, err := img.Layers()
			if err != nil {
				t.Fatal(err)
			}
			layer, err := layers[0].Uncompressed()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = layer.Close() }()
			archive = layer
		}
		reader := tar.NewReader(archive)
		checked := 0
		for {
			header, err := reader.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if header.Typeflag != tar.TypeReg {
				continue
			}
			raw, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if err := yaml.Unmarshal(raw, &doc); err != nil {
				t.Fatalf("%s %s: %v", format, header.Name, err)
			}
			if components, ok := doc["components"].([]any); ok {
				data := components[0].(map[string]any)["configuration"].(map[string]any)["data"].(map[string]any)
				if data["script"] != "\nabc\n" {
					t.Errorf("%s %s: script = %q", format, header.Name, data["script"])
				}
			} else if doc["description"] != "\nabc\n" {
				t.Errorf("%s %s: description = %q", format, header.Name, doc["description"])
			}
			checked++
		}
		if checked != 2 {
			t.Errorf("%s: checked %d files, want the design and artifacthub-pkg.yml", format, checked)
		}
	}
}
