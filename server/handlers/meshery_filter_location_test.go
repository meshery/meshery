package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/gofrs/uuid"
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

// TestFilterPOSTUnknownIDDefaultsToLocalLocation covers the other input the
// existence check introduces: a save that carries an id the provider does not
// hold. The lookup reports not-found, not a failure, so the local default
// still applies and the client's own id is kept.
func TestFilterPOSTUnknownIDDefaultsToLocalLocation(t *testing.T) {
	h, provider, db := newFilterPOSTFixture(t)

	unknownID := uuid.Must(uuid.NewV4())
	rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{
		Save: true,
		FilterData: &models.MesheryFilterPayload{
			ID:         &unknownID,
			Name:       "client-chosen-id",
			FilterFile: []byte("wasm-bytes"),
		},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var stored models.MesheryFilter
	require.NoError(t, db.Where("id = ?", unknownID).First(&stored).Error)
	assert.Equal(t, "local", stored.Location["type"],
		"an id the provider does not hold is a new filter and takes the local default")
}

// failingLocationLookupProvider makes the existence check fail the way a
// transient provider error does, rather than reporting not-found. The name is
// distinct from the config suite's failingFilterLookupProvider, which covers
// the same shape for the config half and lives in
// meshery_filter_preserve_config_test.go.
type failingLocationLookupProvider struct {
	models.Provider
	err error
}

func (p failingLocationLookupProvider) GetMesheryFilter(_ *http.Request, _ string) ([]byte, error) {
	return nil, p.err
}

// TestFilterPOSTLookupFailureKeepsStoredLocation pins the fail-closed rule: a
// lookup that fails for any reason other than not-found must not be read as
// "new filter", because the local default it would install is written over the
// stored location. The save fails instead of silently moving the filter.
func TestFilterPOSTLookupFailureKeepsStoredLocation(t *testing.T) {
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
	require.Len(t, createdFilters, 1)
	id := createdFilters[0].ID
	require.NotNil(t, id)

	broken := failingLocationLookupProvider{Provider: provider, err: errors.New("provider temporarily unavailable")}
	updated := postFilter(t, h, broken, models.MesheryFilterRequestBody{
		Save: true,
		FilterData: &models.MesheryFilterPayload{
			ID:         id,
			Name:       "rate-limit",
			FilterFile: []byte("wasm-bytes"),
		},
	})
	assert.Equal(t, http.StatusInternalServerError, updated.Code,
		"a lookup that fails for a reason other than not-found must fail the save, not default the location")

	var stored models.MesheryFilter
	require.NoError(t, db.Where("id = ?", *id).First(&stored).Error)
	assert.Equal(t, "github", stored.Location["type"],
		"the stored location must survive a failed lookup untouched")
}

// TestFilterPOSTWithoutSaveDoesNotReadTheProvider pins the other side of the
// fail-closed rule: a request that does not save writes nothing, so it must
// return the record it was given even when the provider cannot be read. The
// lookup that decides whether a filter already exists is only needed by a save.
func TestFilterPOSTWithoutSaveDoesNotReadTheProvider(t *testing.T) {
	h, provider, _ := newFilterPOSTFixture(t)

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
	require.Len(t, createdFilters, 1)
	id := createdFilters[0].ID
	require.NotNil(t, id)

	broken := failingLocationLookupProvider{Provider: provider, err: errors.New("provider temporarily unavailable")}
	rec := postFilter(t, h, broken, models.MesheryFilterRequestBody{
		Save: false,
		FilterData: &models.MesheryFilterPayload{
			ID:         id,
			Name:       "rate-limit",
			FilterFile: []byte("wasm-bytes"),
		},
	})
	assert.Equal(t, http.StatusOK, rec.Code,
		"a request that does not save must return the record, not fail on a provider read")

	var echoed []models.MesheryFilter
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &echoed))
	require.Len(t, echoed, 1, rec.Body.String())
	assert.Equal(t, "rate-limit", echoed[0].Name)
}
