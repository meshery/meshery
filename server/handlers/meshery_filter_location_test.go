package handlers

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/meshery/meshery/server/internal/sql"
	"github.com/meshery/meshery/server/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFilterPOSTUpdatePreservesGitHubLocation pins the reported bug: saving a
// new configuration for an existing filter moved a GitHub-sourced filter to
// the local default and returned success, so the filter silently lost where it
// came from. The UI's config update sends filterData without a location, and
// the handler filled in the local default for every save.
//
// The bar the maintainer set: an update of an existing filter that omits
// location keeps the stored one, and the local default still applies to a
// genuinely new upload.
func TestFilterPOSTUpdatePreservesGitHubLocation(t *testing.T) {
	h, provider, db := newFilterPOSTFixture(t)

	created := postFilter(t, h, provider, models.MesheryFilterRequestBody{
		Save: true,
		FilterData: &models.MesheryFilterPayload{
			Name:       "rate-limit",
			FilterFile: []byte("wasm-bytes"),
			Location: sql.Map{
				"type":   "github",
				"host":   "github.com",
				"path":   "meshery/filters/rate-limit",
				"branch": "main",
			},
		},
	})
	require.Equal(t, http.StatusOK, created.Code, created.Body.String())

	var createdFilters []models.MesheryFilter
	require.NoError(t, json.Unmarshal(created.Body.Bytes(), &createdFilters))
	require.Len(t, createdFilters, 1, created.Body.String())
	id := createdFilters[0].ID
	require.NotNil(t, id, "the server must assign an id to a new filter")
	require.Equal(t, "github", createdFilters[0].Location["type"])

	// The update the UI sends for a configuration change: the id and the
	// filter data, no location.
	updated := postFilter(t, h, provider, models.MesheryFilterRequestBody{
		Save: true,
		FilterData: &models.MesheryFilterPayload{
			ID:         id,
			Name:       "rate-limit",
			FilterFile: []byte("wasm-bytes"),
		},
	})
	require.Equal(t, http.StatusOK, updated.Code, updated.Body.String())

	var updatedFilters []models.MesheryFilter
	require.NoError(t, json.Unmarshal(updated.Body.Bytes(), &updatedFilters))
	require.Len(t, updatedFilters, 1, updated.Body.String())
	assert.Equal(t, "github", updatedFilters[0].Location["type"],
		"an update that omits location must keep the stored source, not fall back to local")
	assert.Equal(t, "github.com", updatedFilters[0].Location["host"])
	assert.Equal(t, "meshery/filters/rate-limit", updatedFilters[0].Location["path"])
	assert.Equal(t, "main", updatedFilters[0].Location["branch"])

	// The response echoes the stored row; the row itself must also be intact.
	var stored models.MesheryFilter
	require.NoError(t, db.Where("id = ?", *id).First(&stored).Error)
	assert.Equal(t, "github", stored.Location["type"],
		"the saved row must keep the GitHub location the filter was created with")
	assert.Equal(t, "github.com", stored.Location["host"])
	assert.Equal(t, "meshery/filters/rate-limit", stored.Location["path"])
	assert.Equal(t, "main", stored.Location["branch"])
}

// TestFilterPOSTNewUploadDefaultsToLocalLocation keeps the other half of the
// rule: a filter that does not exist yet still gets the local default when the
// request omits a location.
func TestFilterPOSTNewUploadDefaultsToLocalLocation(t *testing.T) {
	h, provider, _ := newFilterPOSTFixture(t)

	rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{
		Save: true,
		FilterData: &models.MesheryFilterPayload{
			Name:       "fresh-upload",
			FilterFile: []byte("wasm-bytes"),
		},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var saved []models.MesheryFilter
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &saved))
	require.Len(t, saved, 1, rec.Body.String())
	assert.Equal(t, "local", saved[0].Location["type"],
		"a new upload without a location still defaults to local")
}
