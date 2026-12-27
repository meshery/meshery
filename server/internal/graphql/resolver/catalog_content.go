package resolver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"time"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1alpha2/catalog"
	"github.com/meshery/schemas/models/v1beta3/design"
	"github.com/meshery/schemas/models/v1beta3/filter"
)

// The provider's REST catalog pages are decoded into their schemas types and then
// mapped to the GraphQL models. The two use different field names, so decoding
// straight into the GraphQL models silently drops fields.

func decodeCatalogPatterns(body []byte) ([]*model.CatalogPattern, error) {
	var page design.MesheryPatternPage
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, err
	}
	patterns := []*model.CatalogPattern{}
	if page.Patterns == nil {
		return patterns, nil
	}
	for _, p := range *page.Patterns {
		catalogData, err := catalogDataToMap(p.CatalogData)
		if err != nil {
			return nil, err
		}
		pattern := &model.CatalogPattern{
			ID:          catalogUUID(p.ID),
			Name:        p.Name,
			Owner:       catalogUUID(p.UserId),
			Location:    catalogLocation(p.Location),
			CatalogData: catalogData,
			CreatedAt:   catalogTimestamp(p.CreatedAt),
			UpdatedAt:   catalogTimestamp(p.UpdatedAt),
		}
		if p.PatternFile != nil {
			pattern.PatternFile = *p.PatternFile
		}
		if p.Visibility != nil {
			pattern.Visibility = string(*p.Visibility)
		}
		patterns = append(patterns, pattern)
	}
	return patterns, nil
}

func decodeCatalogFilters(body []byte) ([]*model.CatalogFilter, error) {
	var page filter.MesheryFilterPage
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, err
	}
	filters := []*model.CatalogFilter{}
	if page.Filters == nil {
		return filters, nil
	}
	for _, f := range *page.Filters {
		catalogData, err := catalogDataToMap(f.CatalogData)
		if err != nil {
			return nil, err
		}
		catalogFilter := &model.CatalogFilter{
			ID:          catalogUUID(f.ID),
			Name:        f.Name,
			Owner:       catalogUUID(f.Owner),
			Location:    catalogLocation(f.Location),
			Visibility:  string(f.Visibility),
			CatalogData: catalogData,
			CreatedAt:   catalogTimestamp(f.CreatedAt),
			UpdatedAt:   catalogTimestamp(f.UpdatedAt),
		}
		if f.FilterFile != nil {
			// Filters are binary, so the string field carries base64, as on the REST wire.
			catalogFilter.FilterFile = base64.StdEncoding.EncodeToString(*f.FilterFile)
		}
		if f.FilterResource != nil {
			catalogFilter.FilterResource = *f.FilterResource
		}
		filters = append(filters, catalogFilter)
	}
	return filters, nil
}

// catalogUUID maps an ID the provider omitted to an empty string rather than the
// all-zero UUID.
func catalogUUID(id core.Uuid) string {
	if id.IsNil() {
		return ""
	}
	return id.String()
}

func catalogTimestamp(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.Format(time.RFC3339Nano)
	return &s
}

// catalogLocation never returns nil because the GraphQL schema declares location
// non-null, while providers may omit it.
func catalogLocation(location core.MapObject) *model.Location {
	field := func(key string) *string {
		if value, ok := location[key]; ok {
			return &value
		}
		return nil
	}
	return &model.Location{
		Branch: field("branch"),
		Host:   field("host"),
		Path:   field("path"),
		Type:   field("type"),
	}
}

func catalogDataToMap(data *catalog.CatalogData) (map[string]any, error) {
	if data == nil {
		return nil, nil
	}
	return core.StructToMap(data)
}

func (r *queryResolver) fetchCatalogPattern(ctx context.Context, provider models.Provider, selector *model.CatalogSelector) ([]*model.CatalogPattern, error) {
	if selector == nil {
		return nil, ErrInvalidRequest
	}
	token, ok := ctx.Value(models.TokenCtxKey).(string)
	if !ok || token == "" {
		return nil, ErrInvalidRequest
	}
	metrics := "false"

	// Convert []*string to []string for class
	class := []string{}
	for _, classPtr := range selector.Class {
		if classPtr != nil {
			class = append(class, *classPtr)
		}
	}

	// Convert []*string to []string for technology
	technology := []string{}
	for _, techPtr := range selector.Technology {
		if techPtr != nil {
			technology = append(technology, *techPtr)
		}
	}

	// Convert []*string to []string for patternType
	patternType := []string{}
	for _, typePtr := range selector.PatternType {
		if typePtr != nil {
			patternType = append(patternType, *typePtr)
		}
	}

	orgID := []string{}
	for _, orgIDPtr := range selector.OrgID {
		if orgIDPtr != nil {
			orgID = append(orgID, *orgIDPtr)
		}
	}

	workspaceID := []string{}
	for _, workspaceIDPtr := range selector.WorkspaceID {
		if workspaceIDPtr != nil {
			workspaceID = append(workspaceID, *workspaceIDPtr)
		}
	}

	userid := []string{}
	for _, useridPtr := range selector.Userid {
		if useridPtr != nil {
			userid = append(userid, *useridPtr)
		}
	}

	populate := []string{}
	for _, populatePtr := range selector.Populate {
		if populatePtr != nil {
			populate = append(populate, *populatePtr)
		}
	}

	resp, err := provider.GetCatalogMesheryPatterns(token, selector.Page, selector.Pagesize, selector.Search, selector.Order, metrics, populate, class, technology, patternType, orgID, workspaceID, userid)

	if err != nil {
		r.Log.Error(err)
		return nil, err
	}
	patterns, err := decodeCatalogPatterns(resp)
	if err != nil {
		err = models.ErrUnmarshal(err, "catalog data")
		r.Log.Error(err)
		return nil, err
	}
	return patterns, nil
}

func (r *queryResolver) fetchCatalogFilter(ctx context.Context, provider models.Provider, selector *model.CatalogSelector) ([]*model.CatalogFilter, error) {
	if selector == nil {
		return nil, ErrInvalidRequest
	}
	token, ok := ctx.Value(models.TokenCtxKey).(string)
	if !ok || token == "" {
		return nil, ErrInvalidRequest
	}
	resp, err := provider.GetCatalogMesheryFilters(token, selector.Page, selector.Pagesize, selector.Search, selector.Order)

	if err != nil {
		r.Log.Error(err)
		return nil, err
	}

	filters, err := decodeCatalogFilters(resp)
	if err != nil {
		err = models.ErrUnmarshal(err, "catalog data")
		r.Log.Error(err)
		return nil, err
	}
	return filters, nil
}
