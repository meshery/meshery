package handlers

import (
	"database/sql"
	"mime"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/models/meshmodel/registry"
)

// A design download names the file after the design. The header must stay a
// valid Content-Disposition for any design name, or a client that parses it
// (the URL import does) loses the name and the extension.
func TestDownloadDesignFilenameSurvivesParsing(t *testing.T) {
	design := "name: demo\nschemaVersion: designs.meshery.io/v1beta1\nversion: 0.0.1\ncomponents: []\n"
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: t.TempDir() + "/filename.db"})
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
	systemID, userID := uuid.Must(uuid.NewV4()), uuid.Must(uuid.NewV4())
	h := &Handler{config: &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("Events")}, log: log, SystemID: &systemID, registryManager: rm}
	base := &models.DefaultLocalProvider{EventsPersister: &models.EventsPersister{DB: &db}, GenericPersister: &db}

	for _, designName := range []string{"Team-Demo", "Team Demo", `Team "Demo"`, "Équipe démo"} {
		patternID := uuid.Must(uuid.NewV4())
		provider := &roundtripProvider{DefaultLocalProvider: base, patterns: map[string]*models.MesheryPattern{
			patternID.String(): {
				ID: &patternID, Name: designName, PatternFile: design, SourceContent: []byte(design),
				Type: sql.NullString{String: "design", Valid: true},
			},
		}}

		for _, tc := range []struct{ query, extension string }{
			{"", ".yml"},
			{"?pkg=true", ".tar"},
			{"?oci=true", ".tar"},
		} {
			t.Run(designName+tc.query, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patternID.String()+tc.query, nil)
				req = mux.SetURLVars(req, map[string]string{"id": patternID.String()})
				req.Header.Set("token", "test-token")
				rec := httptest.NewRecorder()
				h.DownloadMesheryPatternHandler(rec, req, nil, &models.User{ID: userID}, provider)
				if rec.Code != http.StatusOK {
					t.Fatalf("HTTP %d %s", rec.Code, rec.Body.String())
				}

				header := rec.Header().Get("Content-Disposition")
				disposition, params, err := mime.ParseMediaType(header)
				if err != nil {
					t.Fatalf("Content-Disposition %q is not valid: %v", header, err)
				}
				if want := designName + tc.extension; disposition != "attachment" || params["filename"] != want {
					t.Errorf("Content-Disposition %q reads as %q %q, want attachment %q", header, disposition, params["filename"], want)
				}
			})
		}
	}
}

func TestAttachmentDispositionRoundTrips(t *testing.T) {
	for _, filename := range []string{"design.yml", "Team Demo.yml", `a "quoted" name.tar`, "a;b,c.yml", "Équipe démo.tar", "line\nbreak.yml", "filename*=demo.yml"} {
		header := attachmentDisposition(filename)
		disposition, params, err := mime.ParseMediaType(header)
		if err != nil {
			t.Errorf("%q: header %q is not valid: %v", filename, header, err)
			continue
		}
		if disposition != "attachment" || params["filename"] != filename {
			t.Errorf("%q: header %q reads back as %q %q", filename, header, disposition, params["filename"])
		}
	}
}

// The Meshery UI reads only filename=, so a name with non-ASCII characters
// keeps a plain quoted filename next to the encoded one. Any other name gets
// a single filename parameter, even when the name contains filename*=.
func TestAttachmentDispositionKeepsPlainFilename(t *testing.T) {
	for filename, want := range map[string]string{
		`Équipe "démo".yml`:  `attachment; filename="Équipe \"démo\".yml"; filename*=utf-8''%C3%89quipe%20%22d%C3%A9mo%22.yml`,
		"filename*=demo.yml": `attachment; filename="filename*=demo.yml"`,
	} {
		if got := attachmentDisposition(filename); got != want {
			t.Errorf("%q: header %q, want %q", filename, got, want)
		}
	}
}
