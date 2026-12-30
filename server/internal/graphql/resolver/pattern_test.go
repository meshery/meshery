package resolver

import (
	"database/sql"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/internal/graphql/model"
	isql "github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/catalog/v1alpha1"
	"github.com/sirupsen/logrus"
)

// patternsStubProvider serves a fixed designs page in the provider's REST format.
type patternsStubProvider struct {
	models.Provider
	patterns []byte
}

func (p *patternsStubProvider) GetMesheryPatterns(_, _, _, _, _, _ string, _ []string, _ string, _ []string) ([]byte, error) {
	return p.patterns, nil
}

func patternsTestResolver(t *testing.T) *Resolver {
	t.Helper()
	log, err := logger.New("test", logger.Options{Format: logger.TerminalLogFormat, LogLevel: int(logrus.ErrorLevel)})
	if err != nil {
		t.Fatalf("logger: %v", err)
	}
	return &Resolver{Log: log}
}

func TestFetchPatternsMapsProviderFields(t *testing.T) {
	id := uuid.FromStringOrNil("99260e02-3d74-42ff-ac4f-6ad001a3cd10")
	owner := uuid.FromStringOrNil("090e7114-509a-4046-81f1-9c5fb8daf724")
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	updated := time.Date(2026, 2, 3, 4, 5, 6, 123456000, time.UTC)

	// Marshal the server's own page type, so the test follows its wire format.
	body, err := json.Marshal(models.MesheryPatternPage{
		Page:       1,
		PageSize:   2,
		TotalCount: 3,
		Patterns: []*models.MesheryPattern{{
			ID:          &id,
			Name:        "my-design",
			PatternFile: "name: my-design\n",
			UserID:      &owner,
			Location:    isql.Map{"branch": "main", "host": "github.com", "path": "designs/a.yaml", "type": "github"},
			Visibility:  "private",
			Type:        sql.NullString{String: "Helm Chart", Valid: true},
			CreatedAt:   &created,
			UpdatedAt:   &updated,
		}},
	})
	if err != nil {
		t.Fatalf("marshal provider page: %v", err)
	}

	got, err := patternsTestResolver(t).fetchPatterns(catalogTestContext(nil), &patternsStubProvider{patterns: body}, model.PageFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := &model.PatternPageResult{
		Page:       1,
		PageSize:   2,
		TotalCount: 3,
		Patterns: []*model.PatternResult{{
			ID:          id.String(),
			Name:        "my-design",
			Owner:       owner.String(),
			Location:    &model.Location{Branch: strPtr("main"), Host: strPtr("github.com"), Path: strPtr("designs/a.yaml"), Type: strPtr("github")},
			PatternFile: "name: my-design\n",
			Visibility:  "private",
			Type:        &model.NullString{String: "Helm Chart", Valid: true},
			CreatedAt:   strPtr("2026-01-02T03:04:05Z"),
			UpdatedAt:   strPtr("2026-02-03T04:05:06.123456Z"),
		}},
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(want, "", "  ")
		t.Errorf("patterns page mismatch\ngot:  %s\nwant: %s", gotJSON, wantJSON)
	}
}

// An empty page still has a list of patterns, not null.
func TestFetchPatternsKeepsEmptyPageNonNull(t *testing.T) {
	body, err := json.Marshal(models.MesheryPatternPage{Patterns: []*models.MesheryPattern{}})
	if err != nil {
		t.Fatalf("marshal provider page: %v", err)
	}

	got, err := patternsTestResolver(t).fetchPatterns(catalogTestContext(nil), &patternsStubProvider{patterns: body}, model.PageFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.Patterns == nil || len(got.Patterns) != 0 {
		t.Errorf("got patterns %#v, want an empty non-nil list", got.Patterns)
	}
}

// A published design keeps its catalog data.
func TestFetchPatternsKeepsPublishedCatalogData(t *testing.T) {
	body, err := json.Marshal(models.MesheryPatternPage{Patterns: []*models.MesheryPattern{{
		Name:        "published",
		CatalogData: v1alpha1.CatalogData{PublishedVersion: "v1.0.0", PatternInfo: "info"},
	}}})
	if err != nil {
		t.Fatalf("marshal provider page: %v", err)
	}

	got, err := patternsTestResolver(t).fetchPatterns(catalogTestContext(nil), &patternsStubProvider{patterns: body}, model.PageFilter{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Patterns) != 1 {
		t.Fatalf("got %d patterns, want 1", len(got.Patterns))
	}
	data := got.Patterns[0].CatalogData
	if data["publishedVersion"] != "v1.0.0" || data["patternInfo"] != "info" {
		t.Errorf("catalog data not kept: %#v", data)
	}
}
