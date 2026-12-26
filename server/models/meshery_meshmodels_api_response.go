package models

import (
	"encoding/json"
	"time"

	models "github.com/meshery/meshkit/models/meshmodel/core/v1beta1"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta2/model"
	"github.com/meshery/schemas/models/v1beta3/component"
)

// MeshmodelsAPIResponse is the Meshery-local response envelope for
// `GET /api/registry/models` (and its deprecated `/api/meshmodels/models`
// alias). Canonical wire form is camelCase per the
// identifier-naming migration; legacy snake_case keys (`page_size`,
// `total_count`) are emitted alongside for the deprecation window so
// external consumers still reading the old spellings keep working.
// Unmarshal likewise accepts either spelling so any inbound serialization
// (round-trip via clients) tolerates both.
//
// Once every known consumer has migrated off the snake_case keys, drop
// MarshalJSON/UnmarshalJSON and keep only the camelCase struct tags.
//
// TODO: Replace these local envelopes with Go models generated from the
// schemas registry construct (schemas/constructs/v1beta1/registry/api.yml)
// once the legacy keys drop; the construct is excluded from Go generation
// until then.
type MeshmodelsAPIResponse struct {
	Page       int                     `json:"page"`
	PageSize   int                     `json:"pageSize"`
	TotalCount int64                   `json:"totalCount"`
	Models     []model.ModelDefinition `json:"models"`
}

func (p MeshmodelsAPIResponse) MarshalJSON() ([]byte, error) {
	type alias MeshmodelsAPIResponse
	return json.Marshal(struct {
		alias
		PageSizeLegacy   int   `json:"page_size"`
		TotalCountLegacy int64 `json:"total_count"`
	}{
		alias:            alias(p),
		PageSizeLegacy:   p.PageSize,
		TotalCountLegacy: p.TotalCount,
	})
}

func (p *MeshmodelsAPIResponse) UnmarshalJSON(data []byte) error {
	var raw struct {
		Page             int                     `json:"page"`
		PageSize         *int                    `json:"pageSize"`
		PageSizeLegacy   *int                    `json:"page_size"`
		TotalCount       *int64                  `json:"totalCount"`
		TotalCountLegacy *int64                  `json:"total_count"`
		Models           []model.ModelDefinition `json:"models"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.Page = raw.Page
	p.Models = raw.Models
	// Match stdlib json.Unmarshal semantics: fields absent from the input
	// reset to their zero value on the destination (important when callers
	// reuse the same MeshmodelsAPIResponse across decodes).
	p.PageSize = 0
	switch {
	case raw.PageSize != nil:
		p.PageSize = *raw.PageSize
	case raw.PageSizeLegacy != nil:
		p.PageSize = *raw.PageSizeLegacy
	}
	p.TotalCount = 0
	switch {
	case raw.TotalCount != nil:
		p.TotalCount = *raw.TotalCount
	case raw.TotalCountLegacy != nil:
		p.TotalCount = *raw.TotalCountLegacy
	}
	return nil
}

// MeshmodelsDuplicateAPIResponse is the response envelope for the
// duplicates variant of the meshmodels list endpoint. Wire-form rules
// mirror MeshmodelsAPIResponse above.
type MeshmodelsDuplicateAPIResponse struct {
	Page       int                       `json:"page"`
	PageSize   int                       `json:"pageSize"`
	TotalCount int64                     `json:"totalCount"`
	Models     []DuplicateResponseModels `json:"models"`
}

func (p MeshmodelsDuplicateAPIResponse) MarshalJSON() ([]byte, error) {
	type alias MeshmodelsDuplicateAPIResponse
	return json.Marshal(struct {
		alias
		PageSizeLegacy   int   `json:"page_size"`
		TotalCountLegacy int64 `json:"total_count"`
	}{
		alias:            alias(p),
		PageSizeLegacy:   p.PageSize,
		TotalCountLegacy: p.TotalCount,
	})
}

func (p *MeshmodelsDuplicateAPIResponse) UnmarshalJSON(data []byte) error {
	var raw struct {
		Page             int                       `json:"page"`
		PageSize         *int                      `json:"pageSize"`
		PageSizeLegacy   *int                      `json:"page_size"`
		TotalCount       *int64                    `json:"totalCount"`
		TotalCountLegacy *int64                    `json:"total_count"`
		Models           []DuplicateResponseModels `json:"models"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.Page = raw.Page
	p.Models = raw.Models
	p.PageSize = 0
	switch {
	case raw.PageSize != nil:
		p.PageSize = *raw.PageSize
	case raw.PageSizeLegacy != nil:
		p.PageSize = *raw.PageSizeLegacy
	}
	p.TotalCount = 0
	switch {
	case raw.TotalCount != nil:
		p.TotalCount = *raw.TotalCount
	case raw.TotalCountLegacy != nil:
		p.TotalCount = *raw.TotalCountLegacy
	}
	return nil
}

// MeshmodelComponentsAPIResponse is the response envelope for the
// meshmodel components list endpoint. Wire-form rules mirror
// MeshmodelsAPIResponse above.
type MeshmodelComponentsAPIResponse struct {
	Page       int                             `json:"page"`
	PageSize   int                             `json:"pageSize"`
	TotalCount int64                           `json:"totalCount"`
	Components []component.ComponentDefinition `json:"components"`
}

func (p MeshmodelComponentsAPIResponse) MarshalJSON() ([]byte, error) {
	type alias MeshmodelComponentsAPIResponse
	return json.Marshal(struct {
		alias
		PageSizeLegacy   int   `json:"page_size"`
		TotalCountLegacy int64 `json:"total_count"`
	}{
		alias:            alias(p),
		PageSizeLegacy:   p.PageSize,
		TotalCountLegacy: p.TotalCount,
	})
}

func (p *MeshmodelComponentsAPIResponse) UnmarshalJSON(data []byte) error {
	var raw struct {
		Page             int                             `json:"page"`
		PageSize         *int                            `json:"pageSize"`
		PageSizeLegacy   *int                            `json:"page_size"`
		TotalCount       *int64                          `json:"totalCount"`
		TotalCountLegacy *int64                          `json:"total_count"`
		Components       []component.ComponentDefinition `json:"components"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.Page = raw.Page
	p.Components = raw.Components
	p.PageSize = 0
	switch {
	case raw.PageSize != nil:
		p.PageSize = *raw.PageSize
	case raw.PageSizeLegacy != nil:
		p.PageSize = *raw.PageSizeLegacy
	}
	p.TotalCount = 0
	switch {
	case raw.TotalCount != nil:
		p.TotalCount = *raw.TotalCount
	case raw.TotalCountLegacy != nil:
		p.TotalCount = *raw.TotalCountLegacy
	}
	return nil
}

// MeshmodelComponentsDuplicateAPIResponse is the response envelope for
// the duplicates variant of the components list endpoint. Wire-form rules
// mirror MeshmodelsAPIResponse above.
type MeshmodelComponentsDuplicateAPIResponse struct {
	Page       int                          `json:"page"`
	PageSize   int                          `json:"pageSize"`
	TotalCount int64                        `json:"totalCount"`
	Components []DuplicateResponseComponent `json:"components"`
}

func (p MeshmodelComponentsDuplicateAPIResponse) MarshalJSON() ([]byte, error) {
	type alias MeshmodelComponentsDuplicateAPIResponse
	return json.Marshal(struct {
		alias
		PageSizeLegacy   int   `json:"page_size"`
		TotalCountLegacy int64 `json:"total_count"`
	}{
		alias:            alias(p),
		PageSizeLegacy:   p.PageSize,
		TotalCountLegacy: p.TotalCount,
	})
}

func (p *MeshmodelComponentsDuplicateAPIResponse) UnmarshalJSON(data []byte) error {
	var raw struct {
		Page             int                          `json:"page"`
		PageSize         *int                         `json:"pageSize"`
		PageSizeLegacy   *int                         `json:"page_size"`
		TotalCount       *int64                       `json:"totalCount"`
		TotalCountLegacy *int64                       `json:"total_count"`
		Components       []DuplicateResponseComponent `json:"components"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.Page = raw.Page
	p.Components = raw.Components
	p.PageSize = 0
	switch {
	case raw.PageSize != nil:
		p.PageSize = *raw.PageSize
	case raw.PageSizeLegacy != nil:
		p.PageSize = *raw.PageSizeLegacy
	}
	p.TotalCount = 0
	switch {
	case raw.TotalCount != nil:
		p.TotalCount = *raw.TotalCount
	case raw.TotalCountLegacy != nil:
		p.TotalCount = *raw.TotalCountLegacy
	}
	return nil
}

// MeshmodelRelationshipsAPIResponse is the response envelope for the
// relationships list endpoint. Wire-form rules mirror MeshmodelsAPIResponse.
type MeshmodelRelationshipsAPIResponse struct {
	Page          int             `json:"page"`
	PageSize      int             `json:"pageSize"`
	TotalCount    int64           `json:"totalCount"`
	Relationships []entity.Entity `json:"relationships"`
}

func (p MeshmodelRelationshipsAPIResponse) MarshalJSON() ([]byte, error) {
	type alias MeshmodelRelationshipsAPIResponse
	return json.Marshal(struct {
		alias
		PageSizeLegacy   int   `json:"page_size"`
		TotalCountLegacy int64 `json:"total_count"`
	}{
		alias:            alias(p),
		PageSizeLegacy:   p.PageSize,
		TotalCountLegacy: p.TotalCount,
	})
}

func (p *MeshmodelRelationshipsAPIResponse) UnmarshalJSON(data []byte) error {
	var raw struct {
		Page             int             `json:"page"`
		PageSize         *int            `json:"pageSize"`
		PageSizeLegacy   *int            `json:"page_size"`
		TotalCount       *int64          `json:"totalCount"`
		TotalCountLegacy *int64          `json:"total_count"`
		Relationships    []entity.Entity `json:"relationships"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.Page = raw.Page
	p.Relationships = raw.Relationships
	p.PageSize = 0
	switch {
	case raw.PageSize != nil:
		p.PageSize = *raw.PageSize
	case raw.PageSizeLegacy != nil:
		p.PageSize = *raw.PageSizeLegacy
	}
	p.TotalCount = 0
	switch {
	case raw.TotalCount != nil:
		p.TotalCount = *raw.TotalCount
	case raw.TotalCountLegacy != nil:
		p.TotalCount = *raw.TotalCountLegacy
	}
	return nil
}

type EntityCount struct {
	CompCount     int `json:"compCount"`
	RelCount      int `json:"relCount"`
	ModelCount    int `json:"modelCount"`
	ErrCompCount  int `json:"errCompCount"`
	ErrRelCount   int `json:"errRelCount"`
	ErrModelCount int `json:"errModelCount"`
	TotalErrCount int `json:"totalErrCount"`
}

type EntityTypeSummary struct {
	SuccessfulComponents            []map[string]interface{} `json:"successfulComponents"`
	SuccessfulRelationships         []map[string]interface{} `json:"successfulRelationships"`
	SuccessfulModels                []map[string]interface{} `json:"successfulModels"`
	UnsuccessfulEntityNameWithError []interface{}            `json:"unsuccessfulComponentNames"`
}

type RegistryAPIResponse struct {
	EntityCount       EntityCount       `json:"entityCount"`
	ErrMsg            string            `json:"errMsg"`
	EntityTypeSummary EntityTypeSummary `json:"entityTypeSummary"`
	ModelName         []string          `json:"modelName"`
}

// MeshmodelCategoriesAPIResponse is the response envelope for the
// categories list endpoint. Wire-form rules mirror MeshmodelsAPIResponse.
type MeshmodelCategoriesAPIResponse struct {
	Page       int             `json:"page"`
	PageSize   int             `json:"pageSize"`
	TotalCount int64           `json:"totalCount"`
	Categories []entity.Entity `json:"categories"`
}

func (p MeshmodelCategoriesAPIResponse) MarshalJSON() ([]byte, error) {
	type alias MeshmodelCategoriesAPIResponse
	return json.Marshal(struct {
		alias
		PageSizeLegacy   int   `json:"page_size"`
		TotalCountLegacy int64 `json:"total_count"`
	}{
		alias:            alias(p),
		PageSizeLegacy:   p.PageSize,
		TotalCountLegacy: p.TotalCount,
	})
}

func (p *MeshmodelCategoriesAPIResponse) UnmarshalJSON(data []byte) error {
	var raw struct {
		Page             int             `json:"page"`
		PageSize         *int            `json:"pageSize"`
		PageSizeLegacy   *int            `json:"page_size"`
		TotalCount       *int64          `json:"totalCount"`
		TotalCountLegacy *int64          `json:"total_count"`
		Categories       []entity.Entity `json:"categories"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.Page = raw.Page
	p.Categories = raw.Categories
	p.PageSize = 0
	switch {
	case raw.PageSize != nil:
		p.PageSize = *raw.PageSize
	case raw.PageSizeLegacy != nil:
		p.PageSize = *raw.PageSizeLegacy
	}
	p.TotalCount = 0
	switch {
	case raw.TotalCount != nil:
		p.TotalCount = *raw.TotalCount
	case raw.TotalCountLegacy != nil:
		p.TotalCount = *raw.TotalCountLegacy
	}
	return nil
}

// MeshmodelPoliciesAPIResponse is the response envelope for the
// policies list endpoint. Wire-form rules mirror MeshmodelsAPIResponse.
type MeshmodelPoliciesAPIResponse struct {
	Page       int             `json:"page"`
	PageSize   int             `json:"pageSize"`
	TotalCount int64           `json:"totalCount"`
	Policies   []entity.Entity `json:"policies"`
}

func (p MeshmodelPoliciesAPIResponse) MarshalJSON() ([]byte, error) {
	type alias MeshmodelPoliciesAPIResponse
	return json.Marshal(struct {
		alias
		PageSizeLegacy   int   `json:"page_size"`
		TotalCountLegacy int64 `json:"total_count"`
	}{
		alias:            alias(p),
		PageSizeLegacy:   p.PageSize,
		TotalCountLegacy: p.TotalCount,
	})
}

func (p *MeshmodelPoliciesAPIResponse) UnmarshalJSON(data []byte) error {
	var raw struct {
		Page             int             `json:"page"`
		PageSize         *int            `json:"pageSize"`
		PageSizeLegacy   *int            `json:"page_size"`
		TotalCount       *int64          `json:"totalCount"`
		TotalCountLegacy *int64          `json:"total_count"`
		Policies         []entity.Entity `json:"policies"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.Page = raw.Page
	p.Policies = raw.Policies
	p.PageSize = 0
	switch {
	case raw.PageSize != nil:
		p.PageSize = *raw.PageSize
	case raw.PageSizeLegacy != nil:
		p.PageSize = *raw.PageSizeLegacy
	}
	p.TotalCount = 0
	switch {
	case raw.TotalCount != nil:
		p.TotalCount = *raw.TotalCount
	case raw.TotalCountLegacy != nil:
		p.TotalCount = *raw.TotalCountLegacy
	}
	return nil
}

type DuplicateResponseComponent struct {
	component.ComponentDefinition
	Duplicates int `json:"duplicates"`
}

// DuplicateResponseModels is a registered model annotated with its duplicate
// count. Its wire form is the camelCase v1beta2 model; the snake_case keys the
// v1beta1 model used are emitted alongside for the same deprecation window as
// the envelope's page_size and total_count.
type DuplicateResponseModels struct {
	model.ModelDefinition
	Duplicates int `json:"duplicates"`
}

func (d DuplicateResponseModels) MarshalJSON() ([]byte, error) {
	type alias DuplicateResponseModels
	return json.Marshal(struct {
		alias
		RegistrantIDLegacy       core.Uuid `json:"connection_id"`
		ComponentsCountLegacy    int       `json:"components_count"`
		RelationshipsCountLegacy int       `json:"relationships_count"`
		CreatedAtLegacy          time.Time `json:"created_at"`
		UpdatedAtLegacy          time.Time `json:"updated_at"`
	}{
		alias:                    alias(d),
		RegistrantIDLegacy:       d.RegistrantId,
		ComponentsCountLegacy:    d.ComponentsCount,
		RelationshipsCountLegacy: d.RelationshipsCount,
		CreatedAtLegacy:          d.CreatedAt,
		UpdatedAtLegacy:          d.UpdatedAt,
	})
}

// UnmarshalJSON is needed because the embedded ModelDefinition has its own,
// which would otherwise be promoted and leave Duplicates undecoded.
func (d *DuplicateResponseModels) UnmarshalJSON(data []byte) error {
	var raw struct {
		Duplicates int `json:"duplicates"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	var modelDef model.ModelDefinition
	if err := json.Unmarshal(data, &modelDef); err != nil {
		return err
	}
	d.ModelDefinition = modelDef
	d.Duplicates = raw.Duplicates
	return nil
}

// MeshmodelRegistrantsAPIResponse is the response envelope for the
// registrants list endpoint. Wire-form rules mirror MeshmodelsAPIResponse.
type MeshmodelRegistrantsAPIResponse struct {
	Page        int                                      `json:"page"`
	PageSize    int                                      `json:"pageSize"`
	TotalCount  int64                                    `json:"totalCount"`
	Registrants []models.MeshModelHostsWithEntitySummary `json:"registrants"`
}

func (p MeshmodelRegistrantsAPIResponse) MarshalJSON() ([]byte, error) {
	type alias MeshmodelRegistrantsAPIResponse
	return json.Marshal(struct {
		alias
		PageSizeLegacy   int   `json:"page_size"`
		TotalCountLegacy int64 `json:"total_count"`
	}{
		alias:            alias(p),
		PageSizeLegacy:   p.PageSize,
		TotalCountLegacy: p.TotalCount,
	})
}

func (p *MeshmodelRegistrantsAPIResponse) UnmarshalJSON(data []byte) error {
	var raw struct {
		Page             int                                      `json:"page"`
		PageSize         *int                                     `json:"pageSize"`
		PageSizeLegacy   *int                                     `json:"page_size"`
		TotalCount       *int64                                   `json:"totalCount"`
		TotalCountLegacy *int64                                   `json:"total_count"`
		Registrants      []models.MeshModelHostsWithEntitySummary `json:"registrants"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	p.Page = raw.Page
	p.Registrants = raw.Registrants
	p.PageSize = 0
	switch {
	case raw.PageSize != nil:
		p.PageSize = *raw.PageSize
	case raw.PageSizeLegacy != nil:
		p.PageSize = *raw.PageSizeLegacy
	}
	p.TotalCount = 0
	switch {
	case raw.TotalCount != nil:
		p.TotalCount = *raw.TotalCount
	case raw.TotalCountLegacy != nil:
		p.TotalCount = *raw.TotalCountLegacy
	}
	return nil
}

type componentKey struct {
	kind      string
	version   string
	modelName string
	hasModel  bool
}

func FindDuplicateComponents(components []component.ComponentDefinition) []DuplicateResponseComponent {
	n := len(components)
	if n == 0 {
		return []DuplicateResponseComponent{}
	}

	set := make(map[componentKey]int, n)
	keys := make([]componentKey, n)

	for i := range components {
		var modelName string
		hasModel := components[i].Model != nil
		if hasModel {
			modelName = components[i].Model.Name
		}
		key := componentKey{
			kind:      components[i].Component.Kind,
			version:   components[i].Component.Version,
			modelName: modelName,
			hasModel:  hasModel,
		}
		keys[i] = key
		set[key]++
	}

	comps := make([]DuplicateResponseComponent, n)

	for i := range components {
		comps[i] = DuplicateResponseComponent{
			ComponentDefinition: components[i],
			Duplicates:          set[keys[i]] - 1,
		}
	}

	return comps
}

type modelKey struct {
	name    string
	version string
}

func FindDuplicateModels(models []model.ModelDefinition) []DuplicateResponseModels {
	n := len(models)
	if n == 0 {
		return []DuplicateResponseModels{}
	}

	set := make(map[modelKey]int, n)
	keys := make([]modelKey, n)

	for i := range models {
		key := modelKey{
			name:    models[i].Name,
			version: models[i].Version,
		}
		keys[i] = key
		set[key]++
	}

	mods := make([]DuplicateResponseModels, n)

	for i := range models {
		mods[i] = DuplicateResponseModels{
			ModelDefinition: models[i],
			Duplicates:      set[keys[i]] - 1,
		}
	}

	return mods
}
