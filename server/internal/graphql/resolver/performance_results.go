package resolver

import (
	"encoding/json"

	"github.com/meshery/meshery/server/internal/graphql/model"
	"github.com/meshery/meshery/server/models"
)

// decodePerformanceResults decodes the provider's REST results page into its
// server type and maps it to the GraphQL model. The two use different field
// names, so decoding straight into the GraphQL model drops most fields.
func decodePerformanceResults(body []byte) (*model.PerfPageResult, error) {
	var page models.MesheryResultPage
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, err
	}
	result := &model.PerfPageResult{
		Page:       int(page.Page),
		PageSize:   int(page.PageSize),
		TotalCount: page.TotalCount,
		Results:    make([]*model.MesheryResult, 0, len(page.Results)),
	}
	for _, r := range page.Results {
		if r == nil {
			continue
		}
		mapped, err := performanceResultToGraphQL(r)
		if err != nil {
			return nil, err
		}
		result.Results = append(result.Results, mapped)
	}
	return result, nil
}

func performanceResultToGraphQL(r *models.MesheryResult) (*model.MesheryResult, error) {
	serverMetrics, err := jsonString(r.ServerMetrics)
	if err != nil {
		return nil, err
	}
	serverBoardConfig, err := jsonString(r.ServerBoardConfig)
	if err != nil {
		return nil, err
	}
	mapped := &model.MesheryResult{
		MesheryID:         optionalString(catalogUUID(r.ID)),
		Name:              optionalString(r.Name),
		Mesh:              optionalString(r.Mesh),
		TestID:            optionalString(r.TestID),
		RunnerResults:     r.Result,
		ServerMetrics:     serverMetrics,
		ServerBoardConfig: serverBoardConfig,
		Owner:             optionalString(r.Owner),
		CreatedAt:         optionalString(r.CreatedAt),
		UpdatedAt:         optionalString(r.UpdatedAt),
	}
	if r.PerformanceProfile != nil {
		mapped.PerformanceProfile = optionalString(catalogUUID(*r.PerformanceProfile))
	}
	if r.TestStartTime != nil {
		mapped.TestStartTime = catalogTimestamp(*r.TestStartTime)
	}
	return mapped, nil
}

// jsonString carries a structured value in a GraphQL String field as JSON,
// the form it has on the REST wire.
func jsonString(v any) (*string, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	s := string(b)
	return &s, nil
}

func optionalString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
