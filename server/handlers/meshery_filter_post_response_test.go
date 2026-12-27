package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	serverutils "github.com/meshery/meshery/server/helpers/utils"
	"github.com/meshery/meshery/server/meshes"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/models/events"
	_events "github.com/meshery/meshkit/utils/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newFilterPOSTFixture extends the delete fixture with what the POST path
// needs: a registry for the filter component lookup, an events table for the
// event the unsaved-conversion path records, and an events buffer.
func newFilterPOSTFixture(t *testing.T) (*Handler, *models.DefaultLocalProvider, database.Handler) {
	t.Helper()

	h, provider, db := newDeleteFilterFixture(t)
	provider.ProviderType = models.LocalProviderType
	t.Cleanup(func() { _ = db.DBClose() })
	require.NoError(t, db.AutoMigrate(events.Event{}))
	provider.EventsPersister = &models.EventsPersister{DB: &db}

	rm, _ := newTestRegistryDB(t)
	h.registryManager = rm
	h.EventsBuffer = _events.NewEventStreamer()
	return h, provider, db
}

func postFilter(t *testing.T, h *Handler, provider models.Provider, body models.MesheryFilterRequestBody) *httptest.ResponseRecorder {
	t.Helper()

	payload, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/filter", bytes.NewReader(payload))
	// The remote provider reads its token from this cookie; the built-in one ignores it.
	req.AddCookie(&http.Cookie{Name: models.TokenCookieName, Value: "test-token"})
	rec := httptest.NewRecorder()

	h.FilterFileRequestHandler(rec, req, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, provider)
	return rec
}

func allowLoopbackRemoteFileImports(t *testing.T) {
	t.Helper()
	restore := models.SetRemoteFileFetchClientForTest(serverutils.NewSafeHTTPClientWithAllowPrivate(30*time.Second, true))
	t.Cleanup(restore)
}

// TestFilterPOSTResponseCarriesSavedFilter pins the body of a save: it must
// carry the filter the provider stored, including the id the server assigned,
// so a caller can address the filter it just created.
func TestFilterPOSTResponseCarriesSavedFilter(t *testing.T) {
	h, provider, db := newFilterPOSTFixture(t)

	rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{
		Save: true,
		FilterData: &models.MesheryFilterPayload{
			Name:       "rate-limit",
			FilterFile: []byte("wasm-bytes"),
		},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var saved []models.MesheryFilter
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &saved))
	require.Len(t, saved, 1, "the response must carry the saved filter, got %s", rec.Body.String())
	assert.Equal(t, "rate-limit", saved[0].Name)
	require.NotNil(t, saved[0].ID, "the response must carry the id the server assigned")

	var stored models.MesheryFilter
	require.NoError(t, db.Where("id = ?", *saved[0].ID).First(&stored).Error,
		"the returned id must be the stored row's id")
	assert.Equal(t, "rate-limit", stored.Name)

	var eventCount int64
	require.NoError(t, db.Model(&events.Event{}).Where("description = ?", "Filter rate-limit saved").Count(&eventCount).Error)
	assert.Equal(t, int64(1), eventCount, "saving a filter must persist an event in the events table")
}

// TestFilterPOSTPreservesSuppliedVisibility pins the handler side of the
// visibility fix: POST /api/filter must forward the visibility the caller
// sent. Before the fix, handleFilterPOST rebuilt the filter field by
// field and never copied Visibility, so even an explicitly sent value
// was dropped to "". The "public" case is the regression: without the
// fix it comes back "private" because the local persister defaults an
// empty visibility to Private on insert. The "private" case passes
// either way (the persister default masks the drop locally) and is kept
// as a guard that an explicit private value survives the round trip.
func TestFilterPOSTPreservesSuppliedVisibility(t *testing.T) {
	for _, visibility := range []string{models.Public, models.Private} {
		t.Run(visibility, func(t *testing.T) {
			h, provider, db := newFilterPOSTFixture(t)

			rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{
				Save: true,
				FilterData: &models.MesheryFilterPayload{
					Name:       "visibility-check",
					FilterFile: []byte("wasm-bytes"),
					Visibility: visibility,
				},
			})
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

			var saved []models.MesheryFilter
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &saved))
			require.Len(t, saved, 1, "the response must carry the saved filter, got %s", rec.Body.String())
			assert.Equal(t, visibility, saved[0].Visibility,
				"the response must carry the visibility the caller sent, not the persister default")

			var stored models.MesheryFilter
			require.NoError(t, db.Where("id = ?", *saved[0].ID).First(&stored).Error,
				"the returned id must be the stored row's id")
			assert.Equal(t, visibility, stored.Visibility,
				"the stored row must carry the visibility the caller sent")
		})
	}
}

// TestFilterPOSTResponseCarriesURLImportedFilter pins the body of an import
// from a URL: it must carry the imported filter as stored.
func TestFilterPOSTResponseCarriesURLImportedFilter(t *testing.T) {
	allowLoopbackRemoteFileImports(t)
	h, provider, db := newFilterPOSTFixture(t)
	provider.Log = h.log
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("name: from-url\n"))
	}))
	t.Cleanup(source.Close)

	rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{Save: true, URL: source.URL + "/filter.yaml"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var imported []models.MesheryFilter
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &imported))
	require.Len(t, imported, 1, "the response must carry the imported filter, got %s", rec.Body.String())
	assert.Equal(t, "from-url", imported[0].Name)
	require.NotNil(t, imported[0].ID)

	var stored models.MesheryFilter
	require.NoError(t, db.Where("id = ?", *imported[0].ID).First(&stored).Error,
		"the returned id must be the stored row's id")

	var eventCount int64
	require.NoError(t, db.Model(&events.Event{}).Where("description = ?", "Filter from-url saved").Count(&eventCount).Error)
	assert.Equal(t, int64(1), eventCount, "saving an imported filter must persist an event in the events table")
}

// TestFilterPOSTResponseCarriesURLImportedFilterWithoutSave pins the unsaved
// URL import path: it returns the filter without persisting it or an event.
func TestFilterPOSTResponseCarriesURLImportedFilterWithoutSave(t *testing.T) {
	allowLoopbackRemoteFileImports(t)
	h, provider, db := newFilterPOSTFixture(t)
	provider.Log = h.log
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("name: from-url-unsaved\n"))
	}))
	t.Cleanup(source.Close)

	rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{Save: false, URL: source.URL + "/filter.yaml"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var imported []models.MesheryFilter
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &imported))
	require.Len(t, imported, 1, "the response must carry the imported filter, got %s", rec.Body.String())
	assert.Equal(t, "from-url-unsaved", imported[0].Name)

	var filterCount int64
	require.NoError(t, db.Model(&models.MesheryFilter{}).Count(&filterCount).Error)
	assert.Zero(t, filterCount, "an unsaved URL import must not persist the filter")

	var eventCount int64
	require.NoError(t, db.Model(&events.Event{}).Count(&eventCount).Error)
	assert.Zero(t, eventCount, "an unsaved URL import must not persist an event")
}

// TestFilterPOSTImportsRawWASMFromURL pins an import that serves the compiled
// .wasm module itself, as the docs and mesheryctl filter import describe.
func TestFilterPOSTImportsRawWASMFromURL(t *testing.T) {
	allowLoopbackRemoteFileImports(t)
	h, provider, db := newFilterPOSTFixture(t)
	provider.Log = h.log
	module := []byte("\x00asm\x01\x00\x00\x00")
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/wasm")
		_, _ = w.Write(module)
	}))
	t.Cleanup(source.Close)

	rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{Save: true, URL: source.URL + "/filters/rate-limit.wasm"})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var imported []models.MesheryFilter
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &imported))
	require.Len(t, imported, 1, "the response must carry the imported filter, got %s", rec.Body.String())
	assert.Equal(t, "rate-limit", imported[0].Name)
	require.NotNil(t, imported[0].ID)

	var stored models.MesheryFilter
	require.NoError(t, db.Where("id = ?", *imported[0].ID).First(&stored).Error,
		"the returned id must be the stored row's id")
	assert.Equal(t, module, stored.FilterFile, "the stored filter file must be the downloaded module")
}

// TestFilterPOSTURLImportKeepsConfig pins the configuration sent with a URL
// import (mesheryctl filter import <url> --wasm-config, or the UI's config
// field): it must reach the filter as filterResource, as a file upload's does.
func TestFilterPOSTURLImportKeepsConfig(t *testing.T) {
	const config = "match: route-a\nratelimit: 100\n"
	for _, tc := range []struct {
		name   string
		save   bool
		config *string
	}{
		{name: "unsaved with config", config: new(config)},
		{name: "saved with config", save: true, config: new(config)},
		{name: "unsaved with explicit empty config", config: new("")},
		{name: "saved with explicit empty config", save: true, config: new("")},
		{name: "unsaved without config"},
		{name: "saved without config", save: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allowLoopbackRemoteFileImports(t)
			h, provider, db := newFilterPOSTFixture(t)
			provider.Log = h.log
			registerWASMFilterComponent(t, h.registryManager)
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("\x00asm\x01\x00\x00\x00"))
			}))
			t.Cleanup(source.Close)

			rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{
				Save:   tc.save,
				URL:    source.URL + "/filters/rate-limit.wasm",
				Config: tc.config,
			})
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

			var imported []models.MesheryFilter
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &imported))
			require.Len(t, imported, 1, "the response must carry the imported filter, got %s", rec.Body.String())
			assertResource := func(filterResource, origin string) {
				t.Helper()
				if tc.config == nil {
					assert.Empty(t, filterResource, origin)
					return
				}

				var resource struct {
					Configuration map[string]interface{} `json:"configuration"`
				}
				if assert.NoError(t, json.Unmarshal([]byte(filterResource), &resource), origin) {
					assert.Equal(t, *tc.config, resource.Configuration["config"], origin)
				}
			}
			assertResource(imported[0].FilterResource, "POST response")
			if tc.save {
				require.NotNil(t, imported[0].ID)
				var stored models.MesheryFilter
				require.NoError(t, db.Where("id = ?", *imported[0].ID).First(&stored).Error)
				assertResource(stored.FilterResource, "stored filter")
			}
		})
	}
}

// TestFilterPOSTResponseCarriesUnsavedFilter pins the body when save is false:
// the handler only converts the filter, so the response is its only output.
func TestFilterPOSTResponseCarriesUnsavedFilter(t *testing.T) {
	h, provider, db := newFilterPOSTFixture(t)

	rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{
		FilterData: &models.MesheryFilterPayload{
			Name:       "header-rewrite",
			FilterFile: []byte("wasm-bytes"),
		},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var converted []models.MesheryFilter
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &converted))
	require.Len(t, converted, 1, "the response must carry the converted filter, got %s", rec.Body.String())
	assert.Equal(t, "header-rewrite", converted[0].Name)
	assert.Equal(t, []byte("wasm-bytes"), converted[0].FilterFile)

	var count int64
	require.NoError(t, db.Model(&models.MesheryFilter{}).Count(&count).Error)
	assert.Zero(t, count, "a request without save must not persist the filter")

	var eventCount int64
	require.NoError(t, db.Model(&events.Event{}).Count(&eventCount).Error)
	assert.Zero(t, eventCount, "a request without save must not persist an event")
}

func TestFilterPOSTRemoteURLImportForwardsEmptyConfigComponent(t *testing.T) {
	for _, save := range []bool{false, true} {
		t.Run(map[bool]string{false: "unsaved", true: "saved"}[save], func(t *testing.T) {
			h, _, db := newFilterPOSTFixture(t)
			registerWASMFilterComponent(t, h.registryManager)
			const sourceURL = "https://example.com/filter.wasm"
			cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload struct {
					URL        string `json:"url"`
					Save       bool   `json:"save"`
					FilterData struct {
						FilterResource string `json:"filterResource"`
					} `json:"filterData"`
				}
				if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&payload)) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				assert.Equal(t, sourceURL, payload.URL)
				assert.Equal(t, save, payload.Save)
				var resource struct {
					Component struct {
						Kind string `json:"kind"`
					} `json:"component"`
					Configuration map[string]string `json:"configuration"`
				}
				if assert.NoError(t, json.Unmarshal([]byte(payload.FilterData.FilterResource), &resource)) {
					assert.Equal(t, "WASMFilter", resource.Component.Kind)
					assert.Equal(t, map[string]string{"config": ""}, resource.Configuration)
				}
				_, _ = w.Write([]byte(`[{"name":"rate-limit"}]`))
			}))
			t.Cleanup(cloud.Close)

			remote := &models.RemoteProvider{
				ProviderProperties: models.ProviderProperties{
					ProviderType: models.RemoteProviderType,
					Capabilities: models.Capabilities{{Feature: models.PersistMesheryFilters, Endpoint: "/api/content/filters"}},
				},
				RemoteProviderURL: cloud.URL,
				Log:               h.log,
				EventsPersister:   &models.EventsPersister{DB: &db},
			}
			rec := postFilter(t, h, remote, models.MesheryFilterRequestBody{URL: sourceURL, Save: save})
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		})
	}
}

// TestFormatFilterOutputKeepsEmptyListForNull pins the wire shape when a
// provider answers null: the body stays an empty list, never null.
func TestFormatFilterOutputKeepsEmptyListForNull(t *testing.T) {
	h, _, _ := newFilterPOSTFixture(t)
	rec := httptest.NewRecorder()

	h.formatFilterOutput(rec, []byte("null"), "", &meshes.EventsResponse{}, events.NewEvent())

	assert.JSONEq(t, "[]", rec.Body.String())
}

func TestFilterPOSTRejectsLoopbackURLImports(t *testing.T) {
	for _, save := range []bool{false, true} {
		t.Run(map[bool]string{false: "without save", true: "with save"}[save], func(t *testing.T) {
			h, provider, _ := newFilterPOSTFixture(t)
			provider.Log = h.log
			var reached atomic.Bool
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				reached.Store(true)
				_, _ = w.Write([]byte("name: from-url\n"))
			}))
			t.Cleanup(source.Close)

			rec := postFilter(t, h, provider, models.MesheryFilterRequestBody{Save: save, URL: source.URL + "/filter.yaml"})
			require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
			assert.False(t, reached.Load(), "URL import must not connect to loopback")
		})
	}
}

// TestFilterPOSTResponseCarriesRemoteProviderFilters pins the save path with
// the remote provider: the body carries the filters Cloud answered with,
// re-encoded through MesheryFilter, so fields outside that model are dropped.
func TestFilterPOSTResponseCarriesRemoteProviderFilters(t *testing.T) {
	h, _, db := newFilterPOSTFixture(t)
	savedID := uuid.Must(uuid.NewV4()).String()
	var gotMethod, gotPath, gotAuth string
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"` + savedID + `","name":"rate-limit","visibility":"private","internalNote":"cloud-only"}]`))
	}))
	t.Cleanup(cloud.Close)

	remote := &models.RemoteProvider{
		ProviderProperties: models.ProviderProperties{
			ProviderType: models.RemoteProviderType,
			Capabilities: models.Capabilities{{Feature: models.PersistMesheryFilters, Endpoint: "/api/content/filters"}},
		},
		RemoteProviderURL: cloud.URL,
		Log:               h.log,
		EventsPersister:   &models.EventsPersister{DB: &db},
	}

	rec := postFilter(t, h, remote, models.MesheryFilterRequestBody{
		Save:       true,
		FilterData: &models.MesheryFilterPayload{Name: "rate-limit", FilterFile: []byte("wasm-bytes")},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, "/api/content/filters", gotPath)
	assert.Equal(t, "bearer test-token", gotAuth)

	var saved []models.MesheryFilter
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &saved))
	require.Len(t, saved, 1, "the response must carry the filter Cloud saved, got %s", rec.Body.String())
	require.NotNil(t, saved[0].ID)
	assert.Equal(t, savedID, saved[0].ID.String())
	assert.Equal(t, "rate-limit", saved[0].Name)
	assert.NotContains(t, rec.Body.String(), "internalNote", "fields outside MesheryFilter must not be echoed")
}

// TestFilterPOSTResponseUndecodableProviderResponse pins the behavior when a
// remote provider returns HTTP 200 with an undecodable body: formatFilterOutput
// writes an internal server error to the caller, while the event retains the
// fallback description set before formatting.
func TestFilterPOSTResponseUndecodableProviderResponse(t *testing.T) {
	h, _, db := newFilterPOSTFixture(t)
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("invalid-json-response"))
	}))
	t.Cleanup(cloud.Close)

	remote := &models.RemoteProvider{
		ProviderProperties: models.ProviderProperties{
			ProviderType: models.RemoteProviderType,
			Capabilities: models.Capabilities{{Feature: models.PersistMesheryFilters, Endpoint: "/api/content/filters"}},
		},
		RemoteProviderURL: cloud.URL,
		Log:               h.log,
		EventsPersister:   &models.EventsPersister{DB: &db},
	}

	rec := postFilter(t, h, remote, models.MesheryFilterRequestBody{
		Save:       true,
		FilterData: &models.MesheryFilterPayload{Name: "rate-limit", FilterFile: []byte("wasm-bytes")},
	})
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())

	var eventCount int64
	require.NoError(t, db.Model(&events.Event{}).Where("description = ?", "Filter rate-limit saved").Count(&eventCount).Error)
	assert.Equal(t, int64(1), eventCount, "fallback description must be persisted even if decoding fails")
}
