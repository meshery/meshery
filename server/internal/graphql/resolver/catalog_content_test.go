package resolver

import (
	"bytes"
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
	"github.com/sirupsen/logrus"
)

// catalogStubProvider serves fixed catalog pages in the provider's REST format.
type catalogStubProvider struct {
	models.Provider
	filters  string
	patterns string
}

func (p *catalogStubProvider) GetCatalogMesheryFilters(_, _, _, _, _ string) ([]byte, error) {
	return []byte(p.filters), nil
}

func (p *catalogStubProvider) GetCatalogMesheryPatterns(_, _, _, _, _, _ string, _, _, _, _, _, _, _ []string) ([]byte, error) {
	return []byte(p.patterns), nil
}

func catalogTestContext(p models.Provider) context.Context {
	ctx := context.WithValue(context.Background(), models.ProviderCtxKey, p)
	return context.WithValue(ctx, models.TokenCtxKey, "token")
}

func strPtr(s string) *string { return &s }

func TestFetchFilterCatalogContentMapsProviderFields(t *testing.T) {
	provider := &catalogStubProvider{filters: `{
		"page": 0, "pageSize": 2, "totalCount": 2,
		"filters": [{
			"id": "99260e02-3d74-42ff-ac4f-6ad001a3cd10",
			"name": "Authentication Filter",
			"owner": "090e7114-509a-4046-81f1-9c5fb8daf724",
			"filterFile": "AGFzbQ==",
			"filterResource": "auth.wasm",
			"location": {"branch": "", "host": "", "path": "", "type": "local"},
			"visibility": "published",
			"catalogData": {"compatibility": ["kubernetes"], "patternCaveats": "none", "patternInfo": "info", "type": "Security"},
			"createdAt": "2026-01-02T03:04:05Z",
			"updatedAt": "2026-02-03T04:05:06.123456Z"
		}, {
			"id": "023ca329-0a0f-4a4f-9f0a-3f6c7a1f2b11",
			"name": "minimal",
			"owner": null,
			"location": null,
			"visibility": "published"
		}]
	}`}

	got, err := (&queryResolver{&Resolver{}}).FetchFilterCatalogContent(catalogTestContext(provider), &model.CatalogSelector{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []*model.CatalogFilter{{
		ID:             "99260e02-3d74-42ff-ac4f-6ad001a3cd10",
		Name:           "Authentication Filter",
		Owner:          "090e7114-509a-4046-81f1-9c5fb8daf724",
		FilterFile:     "AGFzbQ==",
		FilterResource: "auth.wasm",
		Location:       &model.Location{Branch: strPtr(""), Host: strPtr(""), Path: strPtr(""), Type: strPtr("local")},
		Visibility:     "published",
		CatalogData: map[string]any{
			"compatibility": []any{"kubernetes"}, "patternCaveats": "none", "patternInfo": "info", "type": "Security",
		},
		CreatedAt: strPtr("2026-01-02T03:04:05Z"),
		UpdatedAt: strPtr("2026-02-03T04:05:06.123456Z"),
	}, {
		ID:         "023ca329-0a0f-4a4f-9f0a-3f6c7a1f2b11",
		Name:       "minimal",
		Location:   &model.Location{},
		Visibility: "published",
	}}
	assertCatalogRows(t, got, want)
}

func TestFetchPatternCatalogContentMapsProviderFields(t *testing.T) {
	provider := &catalogStubProvider{patterns: `{
		"page": 0, "pageSize": 2, "totalCount": 2,
		"patterns": [{
			"id": "fa70786c-1f0e-4c0e-9d0c-0a4a2b6f8e21",
			"name": "nginx-hello-world",
			"userId": "090e7114-509a-4046-81f1-9c5fb8daf724",
			"patternFile": "name: nginx-hello-world\n",
			"location": {"type": "github", "host": "github.com"},
			"visibility": "published",
			"catalogData": {"compatibility": [], "patternCaveats": "", "patternInfo": "", "publishedVersion": "0.0.1", "type": "Deployment"},
			"createdAt": "2026-01-02T03:04:05Z",
			"updatedAt": "2026-02-03T04:05:06Z"
		}, {
			"id": "023ca329-0a0f-4a4f-9f0a-3f6c7a1f2b11",
			"name": "minimal",
			"location": null
		}]
	}`}

	got, err := (&queryResolver{&Resolver{}}).FetchPatternCatalogContent(catalogTestContext(provider), &model.CatalogSelector{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []*model.CatalogPattern{{
		ID:          "fa70786c-1f0e-4c0e-9d0c-0a4a2b6f8e21",
		Name:        "nginx-hello-world",
		Owner:       "090e7114-509a-4046-81f1-9c5fb8daf724",
		PatternFile: "name: nginx-hello-world\n",
		Location:    &model.Location{Type: strPtr("github"), Host: strPtr("github.com")},
		Visibility:  "published",
		CatalogData: map[string]any{
			"compatibility": []any{}, "patternCaveats": "", "patternInfo": "", "publishedVersion": "0.0.1", "type": "Deployment",
		},
		CreatedAt: strPtr("2026-01-02T03:04:05Z"),
		UpdatedAt: strPtr("2026-02-03T04:05:06Z"),
	}, {
		ID:       "023ca329-0a0f-4a4f-9f0a-3f6c7a1f2b11",
		Name:     "minimal",
		Location: &model.Location{},
	}}
	assertCatalogRows(t, got, want)
}

// The GraphQL schema declares both lists non-null, so a page without rows must
// resolve to an empty list rather than nil.
func TestFetchCatalogContentWithoutRowsReturnsEmptyList(t *testing.T) {
	for _, body := range []string{`{}`, `{"filters": null, "patterns": null}`, `{"filters": [], "patterns": []}`} {
		ctx := catalogTestContext(&catalogStubProvider{filters: body, patterns: body})
		q := &queryResolver{&Resolver{}}

		filters, err := q.FetchFilterCatalogContent(ctx, &model.CatalogSelector{})
		if err != nil || filters == nil || len(filters) != 0 {
			t.Errorf("filters for %s: got %v, %v; want empty list", body, filters, err)
		}
		patterns, err := q.FetchPatternCatalogContent(ctx, &model.CatalogSelector{})
		if err != nil || patterns == nil || len(patterns) != 0 {
			t.Errorf("patterns for %s: got %v, %v; want empty list", body, patterns, err)
		}
	}
}

func TestFetchCatalogContentMapsMissingIDsToEmptyStrings(t *testing.T) {
	ctx := catalogTestContext(&catalogStubProvider{
		filters:  `{"filters": [{"name": "no-ids"}]}`,
		patterns: `{"patterns": [{"name": "no-ids"}]}`,
	})
	q := &queryResolver{&Resolver{}}

	filters, err := q.FetchFilterCatalogContent(ctx, &model.CatalogSelector{})
	if err != nil {
		t.Fatalf("filters: unexpected error: %v", err)
	}
	assertCatalogRows(t, filters, []*model.CatalogFilter{{Name: "no-ids", Location: &model.Location{}}})

	patterns, err := q.FetchPatternCatalogContent(ctx, &model.CatalogSelector{})
	if err != nil {
		t.Fatalf("patterns: unexpected error: %v", err)
	}
	assertCatalogRows(t, patterns, []*model.CatalogPattern{{Name: "no-ids", Location: &model.Location{}}})
}

// One malformed row fails the whole query, and the failure is logged and
// returned as a structured error.
func TestFetchCatalogContentReportsMalformedCatalogData(t *testing.T) {
	const row = `[{"name": "valid"}, {"name": "malformed", "catalogData": {"imageURL": "not-a-list"}}]`
	ctx := catalogTestContext(&catalogStubProvider{
		filters:  `{"filters": ` + row + `}`,
		patterns: `{"patterns": ` + row + `}`,
	})

	for name, fetch := range map[string]func(*queryResolver) (int, error){
		"filters": func(q *queryResolver) (int, error) {
			rows, err := q.FetchFilterCatalogContent(ctx, &model.CatalogSelector{})
			return len(rows), err
		},
		"patterns": func(q *queryResolver) (int, error) {
			rows, err := q.FetchPatternCatalogContent(ctx, &model.CatalogSelector{})
			return len(rows), err
		},
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			log, err := logger.New("test", logger.Options{LogLevel: int(logrus.ErrorLevel), Output: &logs})
			if err != nil {
				t.Fatalf("failed to create logger: %v", err)
			}

			rows, err := fetch(&queryResolver{&Resolver{Log: log}})
			if rows != 0 {
				t.Errorf("got %d rows, want none", rows)
			}
			if code := meshkiterrors.GetCode(err); code != models.ErrUnmarshalCode {
				t.Errorf("got error code %q (%v), want %q", code, err, models.ErrUnmarshalCode)
			}
			if !strings.Contains(logs.String(), "imageURL") {
				t.Errorf("log does not name the malformed field: %q", logs.String())
			}
		})
	}
}

// assertCatalogRows compares field by field so a failure names the field that
// was dropped.
func assertCatalogRows[T any](t *testing.T, got, want []*T) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d rows, want %d", len(got), len(want))
	}
	for i := range want {
		g, w := reflect.ValueOf(*got[i]), reflect.ValueOf(*want[i])
		for f := 0; f < w.NumField(); f++ {
			if !reflect.DeepEqual(g.Field(f).Interface(), w.Field(f).Interface()) {
				t.Errorf("row %d: %s = %#v, want %#v", i, w.Type().Field(f).Name, reflect.Indirect(g.Field(f)), reflect.Indirect(w.Field(f)))
			}
		}
	}
}
