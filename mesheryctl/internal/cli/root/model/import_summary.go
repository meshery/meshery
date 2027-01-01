package model

import "github.com/meshery/meshery/server/models"

type importSummary struct {
	Name           string              `json:"name"`
	Version        string              `json:"version"`
	Models         []importedModel     `json:"models,omitempty"`
	ComponentCount int                 `json:"componentCount"`
	Components     []importedComponent `json:"components"`
	TotalErrCount  int                 `json:"totalErrCount"`
	Failures       []any               `json:"failures"`
	Help           []string            `json:"help"`
}

type importedModel struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type importedComponent struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Version string `json:"version"`
}

func newImportSummary(response *models.RegistryAPIResponse) importSummary {
	entities := response.EntityTypeSummary
	summary := importSummary{
		ComponentCount: len(entities.SuccessfulComponents),
		Components:     make([]importedComponent, 0, len(entities.SuccessfulComponents)),
		TotalErrCount:  response.EntityCount.TotalErrCount,
		Failures:       append([]any{}, entities.UnsuccessfulEntityNameWithError...),
	}
	helpModels := make(map[string]bool)
	for _, entry := range entities.SuccessfulModels {
		name, _ := entry["Model"].(string)
		version, _ := entry["Version"].(string)
		if len(entities.SuccessfulModels) == 1 {
			summary.Name, summary.Version = name, version
		} else {
			summary.Models = append(summary.Models, importedModel{Name: name, Version: version})
		}
		if name != "" && !helpModels[name] {
			summary.Help = append(summary.Help, "mesheryctl model view "+name)
			helpModels[name] = true
		}
	}
	if len(summary.Help) == 0 {
		summary.Help = append(summary.Help, "mesheryctl model view [model-name]")
	}
	summary.Help = append(summary.Help, "mesheryctl component list")
	// A component can succeed even when its model fails to register.
	for _, entry := range entities.SuccessfulComponents {
		name, _ := entry["DisplayName"].(string)
		kind, _ := entry["Metadata"].(string)
		// Older servers only send Version, which refers to the model.
		version, _ := entry["apiVersion"].(string)
		summary.Components = append(summary.Components, importedComponent{Name: name, Kind: kind, Version: version})
	}
	return summary
}
