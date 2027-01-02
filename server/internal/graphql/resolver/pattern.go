package resolver

import (
	"context"
	"encoding/json"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/schemas/models/v1beta3/design"
)

func (r *Resolver) fetchPatterns(ctx context.Context, provider models.Provider, selector model.PageFilter) (*model.PatternPageResult, error) {
	tokenString, ok := ctx.Value(models.TokenCtxKey).(string)
	if !ok || tokenString == "" {
		return nil, ErrInvalidRequest
	}
	// user := ctx.Value(models.UserCtxKey).(*models.User)
	// prefObj := ctx.Value(models.PerfObjCtxKey).(*models.Preference)
	var updateAfter string
	if selector.UpdatedAfter != nil {
		updateAfter = *selector.UpdatedAfter
	}
	var order string
	if selector.Order != nil {
		order = *selector.Order
	}
	var search string
	if selector.Search != nil {
		search = *selector.Search
	}
	metrics := "false"
	if selector.Metrics != nil {
		metrics = *selector.Metrics
	}

	populate := []string{}
	for _, populatePtr := range selector.Populate {
		if populatePtr != nil {
			populate = append(populate, *populatePtr)
		}
	}

	resp, err := provider.GetMesheryPatterns(tokenString, selector.Page, selector.PageSize, search, order, updateAfter, selector.Visibility, metrics, populate)

	if err != nil {
		r.Log.Error(ErrFetchingPatterns(err))
		return nil, err
	}

	// mc := handlers.NewContentModifier(tokenString, provider, prefObj, user.UserId)
	// err = mc.AddMetadataForPatterns(ctx, &resp)

	patterns, err := decodePatternPage(resp)
	if err != nil {
		obj := "result data"
		return nil, models.ErrUnmarshal(err, obj)
	}

	return patterns, nil
}

// decodePatternPage decodes the provider's REST designs page into its schemas
// type and maps it to the GraphQL model. The two use different field names,
// so decoding straight into the GraphQL model drops most fields.
func decodePatternPage(body []byte) (*model.PatternPageResult, error) {
	var page design.MesheryPatternPage
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, err
	}
	// The schemas design type has no "type", which the server's own designs
	// still carry, so read it alongside.
	var types struct {
		Patterns []struct {
			Type *model.NullString `json:"type"`
		} `json:"patterns"`
	}
	if err := json.Unmarshal(body, &types); err != nil {
		return nil, err
	}

	result := &model.PatternPageResult{
		Page:       derefInt(page.Page),
		PageSize:   derefInt(page.PageSize),
		TotalCount: derefInt(page.TotalCount),
		Patterns:   []*model.PatternResult{},
	}
	if page.Patterns == nil {
		return result, nil
	}
	for i, p := range *page.Patterns {
		catalogData, err := catalogDataToMap(p.CatalogData)
		if err != nil {
			return nil, err
		}
		// The server writes an all-empty catalogData for a design that was
		// never published; report that as no catalog data.
		if allValuesEmpty(catalogData) {
			catalogData = nil
		}
		pattern := &model.PatternResult{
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
		if i < len(types.Patterns) {
			pattern.Type = types.Patterns[i].Type
		}
		result.Patterns = append(result.Patterns, pattern)
	}
	return result, nil
}

func allValuesEmpty(m map[string]any) bool {
	for _, v := range m {
		switch v := v.(type) {
		case nil:
		case string:
			if v != "" {
				return false
			}
		case []any:
			if len(v) != 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func derefInt(i *int) int {
	if i == nil {
		return 0
	}
	return *i
}
