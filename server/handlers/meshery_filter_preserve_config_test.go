package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// getFilter reads a filter back through GET /api/filter/{id}.
func getFilter(t *testing.T, h *Handler, provider models.Provider, id string) models.MesheryFilter {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/api/filter/"+id, nil)
	req = mux.SetURLVars(req, map[string]string{"id": id})
	rec := httptest.NewRecorder()
	h.GetMesheryFilterHandler(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var filter models.MesheryFilter
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &filter))
	return filter
}

// filterConfig returns the configuration stored in a filter's resource, the
// WASMFilter component that generateFilterComponent builds.
func filterConfig(t *testing.T, filter models.MesheryFilter) string {
	t.Helper()

	require.NotEmpty(t, filter.FilterResource, "the filter has no stored resource")
	var resource struct {
		Configuration map[string]interface{} `json:"configuration"`
	}
	require.NoError(t, json.Unmarshal([]byte(filter.FilterResource), &resource))
	config, _ := resource.Configuration["config"].(string)
	return config
}

// uploadFilterWithConfig saves a new filter with a configuration and returns
// its ID.
func uploadFilterWithConfig(t *testing.T, h *Handler, provider models.Provider, config string) string {
	t.Helper()

	rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{
		Save:   true,
		Config: &config,
		FilterData: &models.MesheryFilterPayload{
			Name:       "rate-limit",
			FilterFile: []byte("wasm-bytes"),
		},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var saved []models.MesheryFilter
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &saved))
	require.Len(t, saved, 1)
	require.NotNil(t, saved[0].ID)
	return saved[0].ID.String()
}

// TestFilterPOSTRenameKeepsStoredConfig covers #25885: a rename sends only the
// ID and the new name, and must not replace the stored configuration.
func TestFilterPOSTRenameKeepsStoredConfig(t *testing.T) {
	h, provider, _ := newFilterPOSTFixture(t)
	provider.ProviderType = models.LocalProviderType
	registerWASMFilterComponent(t, h.registryManager)

	id := uploadFilterWithConfig(t, h, provider, "ratelimit: 100")
	require.Equal(t, "ratelimit: 100", filterConfig(t, getFilter(t, h, provider, id)))

	rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{
		Save:       true,
		FilterData: &models.MesheryFilterPayload{ID: uuidPtr(t, id), Name: "renamed"},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	stored := getFilter(t, h, provider, id)
	assert.Equal(t, "renamed", stored.Name)
	assert.Equal(t, "ratelimit: 100", filterConfig(t, stored), "the rename dropped the stored configuration")
}

// TestFilterPOSTExplicitConfigReplacesStoredConfig keeps the other half of the
// contract: a configuration that is actually sent replaces the stored one,
// including an explicitly empty one.
func TestFilterPOSTExplicitConfigReplacesStoredConfig(t *testing.T) {
	for _, replacement := range []string{"ratelimit: 200", ""} {
		t.Run("config "+replacement, func(t *testing.T) {
			h, provider, _ := newFilterPOSTFixture(t)
			provider.ProviderType = models.LocalProviderType
			registerWASMFilterComponent(t, h.registryManager)

			id := uploadFilterWithConfig(t, h, provider, "ratelimit: 100")

			rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{
				Save:       true,
				Config:     &replacement,
				FilterData: &models.MesheryFilterPayload{ID: uuidPtr(t, id), Name: "rate-limit"},
			})
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

			assert.Equal(t, replacement, filterConfig(t, getFilter(t, h, provider, id)))
		})
	}
}

// TestFilterPOSTNewFilterWithChosenIDGetsResource checks that a caller-chosen
// ID for a filter that does not exist yet is still a new upload: it is stored
// with a filter resource even though no configuration was sent.
func TestFilterPOSTNewFilterWithChosenIDGetsResource(t *testing.T) {
	h, provider, _ := newFilterPOSTFixture(t)
	provider.ProviderType = models.LocalProviderType
	registerWASMFilterComponent(t, h.registryManager)

	id := uuid.Must(uuid.NewV4())
	rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{
		Save: true,
		FilterData: &models.MesheryFilterPayload{
			ID:         uuidPtr(t, id.String()),
			Name:       "chosen-id",
			FilterFile: []byte("wasm-bytes"),
		},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	assert.Equal(t, "", filterConfig(t, getFilter(t, h, provider, id.String())))
}

// TestFilterPOSTRenameDoesNotNeedWASMFilter checks that a rename that keeps
// the stored configuration does not build a filter component, so it works
// even when the registry cannot supply the WASMFilter component.
func TestFilterPOSTRenameDoesNotNeedWASMFilter(t *testing.T) {
	h, provider, _ := newFilterPOSTFixture(t)
	provider.ProviderType = models.LocalProviderType
	registerWASMFilterComponent(t, h.registryManager)
	id := uploadFilterWithConfig(t, h, provider, "ratelimit: 100")

	// A registry without the WASMFilter component.
	h.registryManager, _ = newTestRegistryDB(t)

	rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{
		Save:       true,
		FilterData: &models.MesheryFilterPayload{ID: uuidPtr(t, id), Name: "renamed"},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	stored := getFilter(t, h, provider, id)
	assert.Equal(t, "renamed", stored.Name)
	assert.Equal(t, "ratelimit: 100", filterConfig(t, stored))
}

// TestFilterPOSTExplicitEmptyConfigWithoutWASMFilterFails checks that clearing
// a stored configuration reports an error when the component cannot be
// built, instead of keeping the old configuration and reporting success.
func TestFilterPOSTExplicitEmptyConfigWithoutWASMFilterFails(t *testing.T) {
	h, provider, _ := newFilterPOSTFixture(t)
	provider.ProviderType = models.LocalProviderType
	registerWASMFilterComponent(t, h.registryManager)
	id := uploadFilterWithConfig(t, h, provider, "ratelimit: 100")

	h.registryManager, _ = newTestRegistryDB(t)

	empty := ""
	rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{
		Save:       true,
		Config:     &empty,
		FilterData: &models.MesheryFilterPayload{ID: uuidPtr(t, id), Name: "rate-limit"},
	})
	assert.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	assert.Equal(t, "ratelimit: 100", filterConfig(t, getFilter(t, h, provider, id)))
}

// failingFilterLookupProvider is the local provider with a filter lookup that fails
// for a reason other than the filter not existing.
type failingFilterLookupProvider struct {
	*models.DefaultLocalProvider
}

func (p failingFilterLookupProvider) GetMesheryFilter(_ *http.Request, _ string) ([]byte, error) {
	return nil, errors.New("database is locked")
}

// TestFilterPOSTLookupFailureKeepsStoredConfig checks that a failed lookup is
// not mistaken for a new filter: the save fails and the stored configuration
// is not overwritten.
func TestFilterPOSTLookupFailureKeepsStoredConfig(t *testing.T) {
	h, provider, _ := newFilterPOSTFixture(t)
	provider.ProviderType = models.LocalProviderType
	registerWASMFilterComponent(t, h.registryManager)
	id := uploadFilterWithConfig(t, h, provider, "ratelimit: 100")

	rec := postFilter(t, h, failingFilterLookupProvider{provider}, models.MesheryFilterRequestBody{
		Save:       true,
		FilterData: &models.MesheryFilterPayload{ID: uuidPtr(t, id), Name: "renamed"},
	})
	assert.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())

	stored := getFilter(t, h, provider, id)
	assert.Equal(t, "rate-limit", stored.Name)
	assert.Equal(t, "ratelimit: 100", filterConfig(t, stored))
}

func uuidPtr(t *testing.T, id string) *uuid.UUID {
	t.Helper()

	parsed, err := uuid.FromString(id)
	require.NoError(t, err)
	return &parsed
}
