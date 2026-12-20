package registry

import (
	"strings"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	meshkitUtils "github.com/meshery/meshkit/utils"
)

// websiteModel is a model to publish, along with the rows that were dropped
// because they resolve to the same page, icons and data.js entry.
type websiteModel struct {
	meshkitRegistryUtils.ModelCSV
	duplicates []meshkitRegistryUtils.ModelCSV
}

// dedupeModelsForWebsite groups rows by their formatted name, which is what the
// published paths are derived from. The first row of each group is kept, in
// sheet order.
func dedupeModelsForWebsite(rows []meshkitRegistryUtils.ModelCSV) []websiteModel {
	deduped := make([]websiteModel, 0, len(rows))
	indexByName := make(map[string]int, len(rows))

	for _, row := range rows {
		name := meshkitUtils.FormatName(row.Model)
		idx, seen := indexByName[name]
		if !seen {
			indexByName[name] = len(deduped)
			deduped = append(deduped, websiteModel{ModelCSV: row})
			continue
		}

		kept := &deduped[idx]
		kept.duplicates = append(kept.duplicates, row)
		if fields := differingModelFields(kept.ModelCSV, row); len(fields) > 0 {
			utils.Log.Warnf("duplicate row %q of model %q differs in %s; publishing the first row", row.Model, kept.Model, strings.Join(fields, ", "))
		} else {
			utils.Log.Infof("skipping duplicate row %q of model %q", row.Model, kept.Model)
		}
	}

	return deduped
}

// differingModelFields lists the published fields on which two rows disagree.
func differingModelFields(a, b meshkitRegistryUtils.ModelCSV) []string {
	var fields []string
	for _, field := range []struct {
		name  string
		equal bool
	}{
		{"Registrant", a.Registrant == b.Registrant},
		{"ModelDisplayName", a.ModelDisplayName == b.ModelDisplayName},
		{"Category", a.Category == b.Category},
		{"SubCategory", a.SubCategory == b.SubCategory},
		{"DocsURL", a.DocsURL == b.DocsURL},
		{"SVGColor", a.SVGColor == b.SVGColor},
		{"SVGWhite", a.SVGWhite == b.SVGWhite},
		{"Description", a.Description == b.Description},
	} {
		if !field.equal {
			fields = append(fields, field.name)
		}
	}
	return fields
}

// registrantsAndNames returns the distinct registrants and raw model names used
// across the kept row and its duplicates, those of the kept row first.
func (m websiteModel) registrantsAndNames() (registrants, names []string) {
	seenRegistrants, seenNames := map[string]bool{}, map[string]bool{}
	for _, row := range append([]meshkitRegistryUtils.ModelCSV{m.ModelCSV}, m.duplicates...) {
		if !seenRegistrants[row.Registrant] {
			seenRegistrants[row.Registrant] = true
			registrants = append(registrants, row.Registrant)
		}
		if !seenNames[row.Model] {
			seenNames[row.Model] = true
			names = append(names, row.Model)
		}
	}
	return registrants, names
}

// mergedComponents returns the components of the kept row and its duplicates,
// keeping the first occurrence of each component name. The components of a model
// without duplicates are returned as they are.
func (m websiteModel) mergedComponents(all map[string]map[string][]meshkitRegistryUtils.ComponentCSV) []meshkitRegistryUtils.ComponentCSV {
	if len(m.duplicates) == 0 {
		return all[m.Registrant][m.Model]
	}

	var merged []meshkitRegistryUtils.ComponentCSV
	seen := map[string]bool{}
	registrants, names := m.registrantsAndNames()
	for _, registrant := range registrants {
		for _, name := range names {
			for _, comp := range all[registrant][name] {
				if !seen[comp.Component] {
					seen[comp.Component] = true
					merged = append(merged, comp)
				}
			}
		}
	}
	return merged
}

// mergedRelationships returns the relationships of every raw model name in the
// group without exact duplicates. Relationships are keyed by model name alone, so
// there is nothing to merge when the group shares a single name.
func (m websiteModel) mergedRelationships(all map[string][]meshkitRegistryUtils.RelationshipCSV) []meshkitRegistryUtils.RelationshipCSV {
	_, names := m.registrantsAndNames()
	if len(names) == 1 {
		return all[m.Model]
	}

	var merged []meshkitRegistryUtils.RelationshipCSV
	seen := map[meshkitRegistryUtils.RelationshipCSV]bool{}
	for _, name := range names {
		for _, rel := range all[name] {
			// The sheet position and the spelling of the model name do not
			// make a relationship distinct.
			key := rel
			key.RowIndex = 0
			key.Model = ""
			if !seen[key] {
				seen[key] = true
				merged = append(merged, rel)
			}
		}
	}
	return merged
}
