package registry

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
)

func TestDedupeModelsForWebsite(t *testing.T) {
	setupWebsitePublish(t, "js")
	rows := []meshkitRegistryUtils.ModelCSV{
		{Registrant: "artifacthub", Model: "terraform"},
		{Registrant: "artifacthub", Model: "Cert Manager", DocsURL: "first"},
		{Registrant: "github", Model: "cert-manager", DocsURL: "second"},
		{Registrant: "artifacthub", Model: "argo-cd"},
		{Registrant: "meshery", Model: "cert-manager", DocsURL: "third"},
	}

	deduped := dedupeModelsForWebsite(rows)

	require.Len(t, deduped, 3)
	assert.Equal(t, rows[0], deduped[0].ModelCSV)
	assert.Empty(t, deduped[0].duplicates)
	assert.Equal(t, rows[1], deduped[1].ModelCSV)
	assert.Equal(t, []meshkitRegistryUtils.ModelCSV{rows[2], rows[4]}, deduped[1].duplicates)
	assert.Equal(t, rows[3], deduped[2].ModelCSV)
	assert.Empty(t, deduped[2].duplicates)

	assert.Equal(t, []string{"Cert Manager", "cert-manager"}, deduped[1].modelNames())

	assert.Empty(t, dedupeModelsForWebsite(nil))
}

func TestMergedComponents_ModelWithoutDuplicatesIsUntouched(t *testing.T) {
	// The same component listed once per version is not a duplicate model row.
	comps := []meshkitRegistryUtils.ComponentCSV{
		{Component: "Issuer", Version: "v1"},
		{Component: "Issuer", Version: "v2"},
	}
	model := websiteModel{ModelCSV: meshkitRegistryUtils.ModelCSV{Registrant: "artifacthub", Model: "cert-manager"}}

	assert.Equal(t, comps, model.mergedComponents(map[string]map[string][]meshkitRegistryUtils.ComponentCSV{
		"artifacthub": {"cert-manager": comps},
		"github":      {"cert-manager": {{Component: "Challenge"}}},
	}))
}

func TestMergedComponents_ReadsOnlyPublishedRows(t *testing.T) {
	model := websiteModel{
		ModelCSV: meshkitRegistryUtils.ModelCSV{Registrant: "artifacthub", Model: "cert-manager"},
		duplicates: []meshkitRegistryUtils.ModelCSV{
			{Registrant: "github", Model: "Cert Manager"},
			{Registrant: "artifacthub", Model: "Cert Manager"},
		},
	}

	assert.Equal(t, []meshkitRegistryUtils.ComponentCSV{
		{Component: "Issuer", Description: "first row"},
		{Component: "Challenge", Description: "second row"},
		{Component: "Order", Description: "third row"},
	}, model.mergedComponents(map[string]map[string][]meshkitRegistryUtils.ComponentCSV{
		"artifacthub": {
			"cert-manager": {{Component: "Issuer", Description: "first row"}},
			"Cert Manager": {
				{Component: "Challenge", Description: "third row"},
				{Component: "Order", Description: "third row"},
			},
		},
		"github": {
			"Cert Manager": {{Component: "Challenge", Description: "second row"}},
			"cert-manager": {{Component: "Unpublished"}},
		},
	}))
}

func TestMergedComponents_KeepsDistinctVersions(t *testing.T) {
	model := websiteModel{
		ModelCSV: meshkitRegistryUtils.ModelCSV{Registrant: "artifacthub", Model: "cert-manager"},
		duplicates: []meshkitRegistryUtils.ModelCSV{
			{Registrant: "artifacthub", Model: "cert-manager"},
			{Registrant: "github", Model: "cert-manager"},
		},
	}

	assert.Equal(t, []meshkitRegistryUtils.ComponentCSV{
		{Component: "Issuer", Version: "v1", Description: "artifacthub"},
		{Component: "Issuer", Version: "v2", Description: "artifacthub"},
		{Component: "Issuer", Version: "v3", Description: "github"},
	}, model.mergedComponents(map[string]map[string][]meshkitRegistryUtils.ComponentCSV{
		"artifacthub": {"cert-manager": {
			{Component: "Issuer", Version: "v1", Description: "artifacthub"},
			{Component: "Issuer", Version: "v2", Description: "artifacthub"},
		}},
		"github": {"cert-manager": {
			{Component: "Issuer", Version: "v2", Description: "github"},
			{Component: "Issuer", Version: "v3", Description: "github"},
		}},
	}))
}

func TestWithDistinctIcons(t *testing.T) {
	type comp = meshkitRegistryUtils.ComponentCSV
	tests := []struct {
		name  string
		comps []comp
		want  []string
	}{
		{
			name:  "blank version",
			comps: []comp{{Component: "issuer", SVGColor: "a"}, {Component: "issuer", Version: "   ", SVGColor: "b"}},
			want:  []string{"issuer", "issuer-unversioned"},
		},
		{
			name: "versioned name is taken",
			comps: []comp{
				{Component: "issuer", Version: "v1", SVGColor: "a"},
				{Component: "issuer-v2", Version: "v1", SVGColor: "b"},
				{Component: "issuer", Version: "v2", SVGColor: "c"},
			},
			want: []string{"issuer", "issuer-v2", "issuer-v2-2"},
		},
		{
			name: "versioned name is taken by a later component",
			comps: []comp{
				{Component: "issuer", Version: "v1", SVGColor: "a"},
				{Component: "issuer", Version: "v2", SVGColor: "b"},
				{Component: "issuer-v2", Version: "v1", SVGColor: "b"},
			},
			want: []string{"issuer", "issuer-v2-2", "issuer-v2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := websiteModel{duplicates: []meshkitRegistryUtils.ModelCSV{{}}}
			comps, publishedNames := model.withDistinctIcons(tt.comps)
			require.Len(t, comps, len(tt.comps))
			var got []string
			for i, c := range comps {
				iconName := componentSlug(c.Component)
				got = append(got, iconName)
				name, renamed := publishedNames[iconName]
				if !renamed {
					name = iconName
				}
				assert.Equal(t, componentSlug(tt.comps[i].Component), name)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestMergedRelationships(t *testing.T) {
	binding := meshkitRegistryUtils.RelationshipCSV{RowIndex: 1, Model: "cert-manager", KIND: "edge", Type: "binding"}
	repeated := binding
	repeated.RowIndex = 2
	network := meshkitRegistryUtils.RelationshipCSV{RowIndex: 3, Model: "cert-manager", KIND: "edge", Type: "network"}
	all := map[string][]meshkitRegistryUtils.RelationshipCSV{"cert-manager": {binding, repeated, network}}
	row := meshkitRegistryUtils.ModelCSV{Model: "cert-manager"}

	withDuplicate := websiteModel{ModelCSV: row, duplicates: []meshkitRegistryUtils.ModelCSV{row}}
	assert.Equal(t, []meshkitRegistryUtils.RelationshipCSV{binding, network}, withDuplicate.mergedRelationships(all))

	withoutDuplicate := websiteModel{ModelCSV: row}
	assert.Equal(t, all["cert-manager"], withoutDuplicate.mergedRelationships(all))
}

// A model name with a slash cannot be published, since icons are written to a
// path derived from it, so its encoding is covered here.
func TestRenderWebsiteData_EscapesNames(t *testing.T) {
	const name = `a "b" \ </script>`

	content, err := renderWebsiteData([]websiteDataEntry{{Name: name}})

	require.NoError(t, err)
	assert.Equal(t, []map[string]string{{"name": name, "permalink": ""}}, parseWebsiteData(t, content))
}
