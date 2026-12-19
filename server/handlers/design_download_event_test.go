package handlers

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/converter"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDownloadMesheryPatternHandler_EventEmission(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	require.NoError(t, err)

	db, err := database.New(database.Options{
		Engine:   database.SQLITE,
		Filename: filepath.Join(t.TempDir(), "download-events.db"),
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.DBClose() })
	require.NoError(t, db.AutoMigrate(events.Event{}, models.MesheryPattern{}))

	rm, err := registry.NewRegistryManager(&db)
	require.NoError(t, err)

	systemID := uuid.Must(uuid.NewV4())
	user := &models.User{
		ID:        uuid.Must(uuid.NewV4()),
		FirstName: "Test",
		LastName:  "User",
	}
	h := &Handler{
		config: &models.HandlerConfig{
			EventBroadcaster: models.NewBroadcaster("Events"),
		},
		log:             log,
		SystemID:        &systemID,
		registryManager: rm,
	}
	base := &models.DefaultLocalProvider{
		EventsPersister:  &models.EventsPersister{DB: &db},
		GenericPersister: &db,
	}

	validDesign := "name: valid-demo\nschemaVersion: designs.meshery.io/v1beta1\nversion: 0.0.1\ncomponents: []\n"
	brokenDesign := "name: broken\ncomponents: [\n"

	tests := []struct {
		name           string
		query          string
		patternName    string
		patternType    string
		patternFile    string
		sourceContent  []byte
		wantStatus     int
		wantDownloaded bool
		wantAction     string
		wantDesc       string
	}{
		{
			name:           "failed parse omits downloaded event",
			patternName:    "broken",
			patternType:    "design",
			patternFile:    brokenDesign,
			sourceContent:  []byte(brokenDesign),
			wantStatus:     http.StatusInternalServerError,
			wantDownloaded: false,
			wantAction:     "download",
			wantDesc:       `Failed to parse design "broken".`,
		},
		{
			name:           "failed conversion omits downloaded event",
			patternName:    "bad-chart",
			patternType:    "helm-chart",
			patternFile:    "",
			sourceContent:  []byte("not-a-valid-helm-chart"),
			wantStatus:     http.StatusInternalServerError,
			wantDownloaded: false,
			wantAction:     "convert",
		},
		{
			name:           "failed oci export omits downloaded event",
			query:          "?oci=true",
			patternName:    "broken-oci",
			patternType:    "design",
			patternFile:    brokenDesign,
			sourceContent:  []byte(brokenDesign),
			wantStatus:     http.StatusInternalServerError,
			wantDownloaded: false,
			wantAction:     "download",
			wantDesc:       `Failed to parse design "broken-oci".`,
		},
		{
			name:           "successful yaml download records downloaded event",
			patternName:    "valid-demo",
			patternType:    "design",
			patternFile:    validDesign,
			sourceContent:  []byte(validDesign),
			wantStatus:     http.StatusOK,
			wantDownloaded: true,
			wantAction:     "download",
			wantDesc:       `Downloaded "valid-demo" design`,
		},
		{
			name:           "successful pkg download records downloaded event",
			query:          "?pkg=true",
			patternName:    "valid-pkg",
			patternType:    "design",
			patternFile:    validDesign,
			sourceContent:  []byte(validDesign),
			wantStatus:     http.StatusOK,
			wantDownloaded: true,
			wantAction:     "download",
			wantDesc:       `Downloaded "valid-pkg" design`,
		},
		{
			name:           "successful oci download records downloaded event",
			query:          "?oci=true",
			patternName:    "valid-oci",
			patternType:    "design",
			patternFile:    validDesign,
			sourceContent:  []byte(validDesign),
			wantStatus:     http.StatusOK,
			wantDownloaded: true,
			wantAction:     "download",
			wantDesc:       `Downloaded "valid-oci" design`,
		},
		{
			name:           "successful k8s export records downloaded event",
			query:          "?export=" + url.QueryEscape(string(converter.K8sManifest)),
			patternName:    "valid-k8s",
			patternType:    "design",
			patternFile:    validDesign,
			sourceContent:  []byte(validDesign),
			wantStatus:     http.StatusOK,
			wantDownloaded: true,
			wantAction:     "download",
			wantDesc:       `Downloaded "valid-k8s" design`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			patID := uuid.Must(uuid.NewV4())
			provider := &roundtripProvider{
				DefaultLocalProvider: base,
				patterns: map[string]*models.MesheryPattern{
					patID.String(): {
						ID:            &patID,
						Name:          tt.patternName,
						PatternFile:   tt.patternFile,
						SourceContent: tt.sourceContent,
						Type:          sql.NullString{String: tt.patternType, Valid: true},
					},
				},
			}

			req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patID.String()+tt.query, nil)
			req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
			req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
			req.Header.Set("token", "test-token")
			rec := httptest.NewRecorder()

			h.DownloadMesheryPatternHandler(rec, req, nil, user, provider)
			require.Equal(t, tt.wantStatus, rec.Code, rec.Body.String())

			var persisted []events.Event
			require.NoError(t, db.Where("acted_upon = ?", patID).Find(&persisted).Error)
			require.NotEmpty(t, persisted)

			downloadedDesc := fmt.Sprintf("Downloaded %q design", tt.patternName)
			var foundDownloaded, foundExpected bool
			for _, ev := range persisted {
				if ev.Description == downloadedDesc {
					foundDownloaded = true
				}
				if ev.Category == "pattern" && ev.Action == tt.wantAction && (tt.wantDesc == "" || ev.Description == tt.wantDesc) {
					foundExpected = true
				}
			}

			assert.Equal(t, tt.wantDownloaded, foundDownloaded, "events for %s: %+v", tt.name, persisted)
			assert.True(t, foundExpected, "expected category=pattern action=%s desc=%q in %+v", tt.wantAction, tt.wantDesc, persisted)
		})
	}
}
