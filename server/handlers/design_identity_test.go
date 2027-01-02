package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/encoding"
	"github.com/meshery/meshkit/models/events"
	design "github.com/meshery/schemas/models/v1beta3/design"
	"github.com/stretchr/testify/require"
)

type identityImportProvider struct{ *models.DefaultLocalProvider }

func (p *identityImportProvider) GetProviderToken(*http.Request) (string, error) {
	return "test-token", nil
}

func TestImportDesignAssignsNewFileIdentity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fileName string
		source   func(*testing.T) []byte
	}{
		{"JSON", "source.json", func(*testing.T) []byte { return []byte(legacyDesignJSON) }},
		{"OCI", "source.tar", legacyOCIExport},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPatternPOSTFixture(t)
			source := tc.source(t)
			name := "imported-copy"
			sourceID := uuid.Must(uuid.FromString("11111111-1111-4111-8111-111111111111"))
			ids := make(map[uuid.UUID]bool)
			for i := 0; i < 2; i++ {
				var body design.MesheryPatternImportRequestBody
				require.NoError(t, body.FromMesheryPatternImportFilePayload(design.MesheryPatternImportFilePayload{
					Name: &name, FileName: tc.fileName, File: source,
				}))
				payload, err := json.Marshal(body)
				require.NoError(t, err)
				rec := httptest.NewRecorder()
				f.h.DesignFileImportHandler(rec, httptest.NewRequest(http.MethodPost, "/api/pattern/import", bytes.NewReader(payload)),
					nil, &models.User{ID: uuid.Must(uuid.NewV4())}, &identityImportProvider{f.provider})
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

				var result []models.MesheryPattern
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
				require.Len(t, result, 1)
				row := f.load(t, *result[0].ID)
				require.NotEqual(t, sourceID, *row.ID, "an import must not reuse the source design ID")
				require.False(t, ids[*row.ID], "each import must create a distinct design")
				ids[*row.ID] = true
				require.Equal(t, source, row.SourceContent)

				var file design.PatternFile
				require.NoError(t, encoding.Unmarshal([]byte(row.PatternFile), &file))
				require.Equal(t, *row.ID, file.ID)
				require.Equal(t, name, file.Name)
				require.Equal(t, "0.0.1", string(file.Version))
				require.Len(t, file.Components, 1)
				require.Equal(t, "web", file.Components[0].DisplayName)
				require.EqualValues(t, 3, file.Components[0].Configuration["spec"].(map[string]interface{})["replicas"])

				if i == 0 {
					f.post(t, `{"id":"`+row.ID.String()+`","name":"`+name+`","designFile":`+row.PatternFile+`}`)
					var saved events.Event
					require.NoError(t, f.db.Where("category = ? AND action = ?", "pattern", models.Update).First(&saved).Error)
					require.Equal(t, row.ID.String(), saved.Metadata[models.EventMetadataDesign].(map[string]interface{})["id"])
					require.Contains(t, saved.Metadata[models.EventMetadataDesignLink], row.ID.String())
				}
			}
		})
	}
}
