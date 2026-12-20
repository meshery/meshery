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

	registrants, names := deduped[1].registrantsAndNames()
	assert.Equal(t, []string{"artifacthub", "github", "meshery"}, registrants)
	assert.Equal(t, []string{"Cert Manager", "cert-manager"}, names)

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

// A model name with a slash cannot be published, since icons are written to a
// path derived from it, so its encoding is covered here.
func TestRenderWebsiteData_EscapesNames(t *testing.T) {
	const name = `a "b" \ </script>`

	content, err := renderWebsiteData([]websiteDataEntry{{Name: name}})

	require.NoError(t, err)
	assert.Equal(t, []map[string]string{{"name": name, "permalink": ""}}, parseWebsiteData(t, content))
}
