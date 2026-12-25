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

type trackingFailingResponseWriter struct {
	failingResponseWriter
	writeCalls int
}

func (w *trackingFailingResponseWriter) Write(p []byte) (int, error) {
	w.writeCalls++
	return w.failingResponseWriter.Write(p)
}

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
	brokenYAML := "name: broken\ncomponents: [\n"
	invalidSchemaDesign := "name: invalid-schema\nschemaVersion: designs.meshery.io/v1beta1\nversion: 0.0.1\ncomponents: \"not-a-slice\"\n"
	k8sExportQuery := "?export=" + url.QueryEscape(string(converter.K8sManifest))

	tests := []struct {
		name              string
		query             string
		patternName       string
		patternType       string
		patternFile       string
		sourceContent     []byte
		wantStatus        int
		wantDownloadedCnt int
		wantAction        string
		wantSeverity      events.EventSeverity
		wantDesc          string
		wantErrCode       string
	}{
		{
			name:              "failed parse omits downloaded event",
			patternName:       "broken",
			patternType:       "design",
			patternFile:       brokenYAML,
			sourceContent:     []byte(brokenYAML),
			wantStatus:        http.StatusInternalServerError,
			wantDownloadedCnt: 0,
			wantAction:        "download",
			wantDesc:          `Failed to parse design "broken".`,
		},
		{
			name:              "failed conversion omits downloaded event",
			patternName:       "bad-chart",
			patternType:       "helm-chart",
			patternFile:       "",
			sourceContent:     []byte("not-a-valid-helm-chart"),
			wantStatus:        http.StatusInternalServerError,
			wantDownloadedCnt: 0,
			wantAction:        "convert",
			wantDesc:          `The "bad-chart" is not in the design format, failed to convert and persist the original source content from "helm-chart" to design file format`,
		},
		{
			name:              "failed format export omits downloaded event",
			query:             k8sExportQuery,
			patternName:       "bad-export",
			patternType:       "design",
			patternFile:       invalidSchemaDesign,
			sourceContent:     []byte(invalidSchemaDesign),
			wantStatus:        http.StatusInternalServerError,
			wantDownloadedCnt: 0,
			wantAction:        "download",
			wantSeverity:      events.Error,
			wantDesc:          fmt.Sprintf("Failed to export design %q in %s format.", "bad-export", converter.K8sManifest),
			wantErrCode:       ErrExportPatternInFormatCode,
		},
		{
			name:              "failed oci export omits downloaded event",
			query:             "?oci=true",
			patternName:       "bad-oci",
			patternType:       "design",
			patternFile:       invalidSchemaDesign,
			sourceContent:     []byte(invalidSchemaDesign),
			wantStatus:        http.StatusInternalServerError,
			wantDownloadedCnt: 0,
			wantAction:        "download",
			wantSeverity:      events.Error,
			wantDesc:          `Failed to export design "bad-oci" as OCI image.`,
			wantErrCode:       ErrEncodePatternCode,
		},
		{
			name:              "successful yaml download records one downloaded event",
			patternName:       "valid-demo",
			patternType:       "design",
			patternFile:       validDesign,
			sourceContent:     []byte(validDesign),
			wantStatus:        http.StatusOK,
			wantDownloadedCnt: 1,
			wantAction:        "download",
			wantSeverity:      events.Informational,
			wantDesc:          `Downloaded "valid-demo" design`,
		},
		{
			name:              "successful pkg download records one downloaded event",
			query:             "?pkg=true",
			patternName:       "valid-pkg",
			patternType:       "design",
			patternFile:       validDesign,
			sourceContent:     []byte(validDesign),
			wantStatus:        http.StatusOK,
			wantDownloadedCnt: 1,
			wantAction:        "download",
			wantSeverity:      events.Informational,
			wantDesc:          `Downloaded "valid-pkg" design`,
		},
		{
			name:              "successful oci download records one downloaded event",
			query:             "?oci=true",
			patternName:       "valid-oci",
			patternType:       "design",
			patternFile:       validDesign,
			sourceContent:     []byte(validDesign),
			wantStatus:        http.StatusOK,
			wantDownloadedCnt: 1,
			wantAction:        "download",
			wantSeverity:      events.Informational,
			wantDesc:          `Downloaded "valid-oci" design`,
		},
		{
			name:              "successful k8s export records one downloaded event",
			query:             k8sExportQuery,
			patternName:       "valid-k8s",
			patternType:       "design",
			patternFile:       validDesign,
			sourceContent:     []byte(validDesign),
			wantStatus:        http.StatusOK,
			wantDownloadedCnt: 1,
			wantAction:        "download",
			wantSeverity:      events.Informational,
			wantDesc:          `Downloaded "valid-k8s" design`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			patID := uuid.Must(uuid.NewV4())
			user := &models.User{
				ID:        uuid.Must(uuid.NewV4()),
				FirstName: "Test",
				LastName:  "User",
			}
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
			var downloadedCnt int
			var matchedEvent *events.Event
			for i := range persisted {
				ev := &persisted[i]
				if ev.Description == downloadedDesc {
					downloadedCnt++
				}
				if ev.Category == "pattern" && ev.Action == tt.wantAction && ev.Description == tt.wantDesc && (tt.wantSeverity == "" || ev.Severity == tt.wantSeverity) {
					matchedEvent = ev
				}
			}

			assert.Equal(t, tt.wantDownloadedCnt, downloadedCnt, "events for %s: %+v", tt.name, persisted)
			require.NotNil(t, matchedEvent, "expected category=pattern action=%s severity=%s desc=%q in %+v", tt.wantAction, tt.wantSeverity, tt.wantDesc, persisted)
			if tt.wantErrCode != "" {
				assert.Equal(t, patID.String(), matchedEvent.Metadata[models.EventMetadataDesignID])
				assert.Equal(t, tt.patternName, matchedEvent.Metadata[models.EventMetadataDesignName])
				assert.Contains(t, matchedEvent.Metadata[models.EventMetadataDesignLink], patID.String())
				errMeta, ok := matchedEvent.Metadata["error"].(map[string]interface{})
				require.True(t, ok, "expected structured metadata.error map, got %T: %+v", matchedEvent.Metadata["error"], matchedEvent.Metadata["error"])
				assert.Equal(t, tt.wantErrCode, errMeta["code"])
			}
		})
	}

	t.Run("response write failure omits downloaded event", func(t *testing.T) {
		for _, tc := range []struct {
			name            string
			query           string
			wantContentType string
		}{
			{name: "yaml", query: "", wantContentType: "application/yaml"},
			{name: "pkg", query: "?pkg=true", wantContentType: "application/x-tar"},
			{name: "oci", query: "?oci=true", wantContentType: "application/tar"},
			{name: "export", query: k8sExportQuery, wantContentType: "application/yaml"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				patID := uuid.Must(uuid.NewV4())
				user := &models.User{
					ID:        uuid.Must(uuid.NewV4()),
					FirstName: "Test",
					LastName:  "User",
				}
				designName := "write-fail-" + tc.name
				provider := &roundtripProvider{
					DefaultLocalProvider: base,
					patterns: map[string]*models.MesheryPattern{
						patID.String(): {
							ID:            &patID,
							Name:          designName,
							PatternFile:   validDesign,
							SourceContent: []byte(validDesign),
							Type:          sql.NullString{String: "design", Valid: true},
						},
					},
				}

				req := httptest.NewRequest(http.MethodGet, "/api/pattern/download/"+patID.String()+tc.query, nil)
				req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
				req = mux.SetURLVars(req, map[string]string{"id": patID.String()})
				req.Header.Set("token", "test-token")
				rw := &trackingFailingResponseWriter{}

				h.DownloadMesheryPatternHandler(rw, req, nil, user, provider)

				assert.Positive(t, rw.writeCalls, "expected response write attempt for %s", tc.name)
				assert.Equal(t, tc.wantContentType, rw.Header().Get("Content-Type"))

				var persisted []events.Event
				require.NoError(t, db.Where("acted_upon IN (?, ?)", patID, user.ID).Find(&persisted).Error)

				downloadedDesc := fmt.Sprintf("Downloaded %q design", designName)
				for _, ev := range persisted {
					assert.NotEqual(t, downloadedDesc, ev.Description, "unexpected downloaded event after write failure: %+v", ev)
				}
				if tc.name == "oci" {
					var writeErrEvent *events.Event
					var errorCnt int
					for i := range persisted {
						ev := &persisted[i]
						if ev.Severity == events.Error {
							errorCnt++
						}
						if ev.Category == "pattern" && ev.Action == "download" && ev.Severity == events.Error && ev.Description == "Failed to save contents of OCI Artifact at requested path" {
							writeErrEvent = ev
						}
					}
					require.NotNil(t, writeErrEvent, "expected OCI write-failure event in %+v", persisted)
					assert.Equal(t, patID, writeErrEvent.ActedUpon)
					assert.Equal(t, patID.String(), writeErrEvent.Metadata[models.EventMetadataDesignID])
					assert.Equal(t, designName, writeErrEvent.Metadata[models.EventMetadataDesignName])
					assert.Contains(t, writeErrEvent.Metadata[models.EventMetadataDesignLink], patID.String())
					errMeta, ok := writeErrEvent.Metadata["error"].(map[string]interface{})
					require.True(t, ok, "expected structured metadata.error map, got %T: %+v", writeErrEvent.Metadata["error"], writeErrEvent.Metadata["error"])
					assert.Equal(t, ErrIOReaderCode, errMeta["code"])
					assert.Equal(t, 1, errorCnt, "unexpected error events in %+v", persisted)
				} else {
					assert.Empty(t, persisted, "unexpected events after write failure for %s: %+v", tc.name, persisted)
				}
			})
		}
	})
}
