package registry

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	meshkitUtils "github.com/meshery/meshkit/utils"
	"github.com/meshery/meshkit/utils/manifests"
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
			utils.Log.Warnf("skipping duplicate row %q of model %q: no published field differs", row.Model, kept.Model)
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
		{"PageSubtTitle", a.PageSubtTitle == b.PageSubtTitle},
		{"Feature1", a.Feature1 == b.Feature1},
		{"Feature2", a.Feature2 == b.Feature2},
		{"Feature3", a.Feature3 == b.Feature3},
		{"HowItWorks", a.HowItWorks == b.HowItWorks},
		{"HowItWorksDetails", a.HowItWorksDetails == b.HowItWorksDetails},
		{"PublishToSites", a.PublishToSites == b.PublishToSites},
		{"AboutProject", a.AboutProject == b.AboutProject},
		{"StandardBlurb", a.StandardBlurb == b.StandardBlurb},
	} {
		if !field.equal {
			fields = append(fields, field.name)
		}
	}
	return fields
}

// rows returns the kept row followed by its duplicates, in sheet order.
func (m websiteModel) rows() []meshkitRegistryUtils.ModelCSV {
	return append([]meshkitRegistryUtils.ModelCSV{m.ModelCSV}, m.duplicates...)
}

// modelNames returns the distinct raw model names used across the kept row and
// its duplicates, that of the kept row first.
func (m websiteModel) modelNames() []string {
	var names []string
	seen := map[string]bool{}
	for _, row := range m.rows() {
		if !seen[row.Model] {
			seen[row.Model] = true
			names = append(names, row.Model)
		}
	}
	return names
}

// mergedComponents returns the components of the kept row and its duplicates,
// keeping the first occurrence of each component name and version. A component
// without icons gets those of its own row, which may differ from the kept row's.
// The components of a model without duplicates are returned as they are.
func (m websiteModel) mergedComponents(all map[string]map[string][]meshkitRegistryUtils.ComponentCSV) []meshkitRegistryUtils.ComponentCSV {
	if len(m.duplicates) == 0 {
		return all[m.Registrant][m.Model]
	}

	type componentKey struct{ name, version string }
	var merged []meshkitRegistryUtils.ComponentCSV
	seen := map[componentKey]bool{}
	for _, row := range m.rows() {
		for _, comp := range all[row.Registrant][row.Model] {
			key := componentKey{name: comp.Component, version: comp.Version}
			if !seen[key] {
				seen[key] = true
				comp.SVGColor = cmp.Or(comp.SVGColor, row.SVGColor)
				comp.SVGWhite = cmp.Or(comp.SVGWhite, row.SVGWhite)
				merged = append(merged, comp)
			}
		}
	}
	return merged
}

// withDistinctIcons gives a component an icon name of its own when its icons would
// overwrite different icons of another component: its name followed by the version,
// and by a number if a component already has that name. MeshKit derives both the
// icon paths and the published name from the component name, so the returned
// components carry the icon name, and the map leads from it to the name to publish.
func (m websiteModel) withDistinctIcons(comps []meshkitRegistryUtils.ComponentCSV) ([]meshkitRegistryUtils.ComponentCSV, map[string]string) {
	if len(m.duplicates) == 0 {
		return comps, nil
	}

	taken := map[string]bool{}
	for _, comp := range comps {
		taken[componentSlug(comp.Component)] = true
	}

	type icons struct{ color, white string }
	written := map[string]icons{}
	publishedNames := map[string]string{}
	comps = slices.Clone(comps)
	for i := range comps {
		comp := &comps[i]
		name := componentSlug(comp.Component)
		// A component without icons is published with those of its model.
		own := icons{color: cmp.Or(comp.SVGColor, m.SVGColor), white: cmp.Or(comp.SVGWhite, m.SVGWhite)}
		if existing, ok := written[name]; !ok || existing == own {
			written[name] = own
			continue
		}

		// Versions such as cert-manager.io/v1 must not add a path segment.
		version := strings.ReplaceAll(cmp.Or(strings.TrimSpace(comp.Version), "unversioned"), "/", "-")
		versioned := comp.Component + " " + version
		comp.Component = versioned
		for n := 2; taken[componentSlug(comp.Component)]; n++ {
			comp.Component = fmt.Sprintf("%s %d", versioned, n)
		}
		iconName := componentSlug(comp.Component)
		taken[iconName] = true
		publishedNames[iconName] = name
	}
	return comps, publishedNames
}

// componentSlug returns the name under which MeshKit publishes a component.
func componentSlug(name string) string {
	return meshkitUtils.FormatName(manifests.FormatToReadableString(name))
}

// mergedRelationships returns the relationships of every raw model name in the
// group without exact duplicates. The relationships of a model without duplicates
// are returned as they are.
func (m websiteModel) mergedRelationships(all map[string][]meshkitRegistryUtils.RelationshipCSV) []meshkitRegistryUtils.RelationshipCSV {
	if len(m.duplicates) == 0 {
		return all[m.Model]
	}

	var merged []meshkitRegistryUtils.RelationshipCSV
	seen := map[meshkitRegistryUtils.RelationshipCSV]bool{}
	for _, name := range m.modelNames() {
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

// websiteDataEntry is a single integration in the data.js file read by meshery.io.
type websiteDataEntry struct {
	Name      string `json:"name"`
	Color     string `json:"color,omitempty"`
	White     string `json:"white,omitempty"`
	Permalink string `json:"permalink"`
}

// newWebsiteDataEntry describes a model for data.js. Icon paths are set only for
// the icons the model provides.
func newWebsiteDataEntry(model meshkitRegistryUtils.ModelCSV, imgPath string) websiteDataEntry {
	name := meshkitUtils.FormatName(model.Model)
	// The first segment of imgPath is the website repository itself, e.g.
	// meshery.io/assets/images/integration.
	iconDir := filepath.Join(filepath.Join(strings.Split(imgPath, "/")[1:]...), name)

	entry := websiteDataEntry{Name: model.Model, Permalink: model.DocsURL}
	if model.SVGColor != "" {
		entry.Color = iconDir + "/icons/color/" + name + "-color.svg"
	}
	if model.SVGWhite != "" {
		entry.White = iconDir + "/icons/white/" + name + "-white.svg"
	}
	return entry
}

// renderWebsiteData returns the content of data.js. entries must not be nil, as
// that would be encoded as null instead of an empty list.
func renderWebsiteData(entries []websiteDataEntry) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(entries); err != nil {
		return "", err
	}
	return "const data = " + strings.TrimSpace(buf.String()) + "; export default data", nil
}
