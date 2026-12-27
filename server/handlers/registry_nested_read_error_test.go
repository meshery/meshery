package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gorilla/mux"
	"github.com/meshery/meshkit/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNestedRegistryLookupsReturn500OnReadFailure covers the by-name registry
// handlers that were left out of the top-level registry read-error fix. A
// datastore failure must not be rendered as an empty 200 page.
func TestNestedRegistryLookupsReturn500OnReadFailure(t *testing.T) {
	rm, db := newTestRegistryDB(t)
	log, err := logger.New("registry-nested-read-error-test", logger.Options{})
	require.NoError(t, err)
	h := &Handler{registryManager: rm, log: log}

	// Closing the datastore makes every following registry read fail.
	require.NoError(t, db.DBClose())

	tests := []struct {
		name    string
		handler http.HandlerFunc
		vars    map[string]string
	}{
		{"models by category", h.GetMeshmodelModelsByCategories, map[string]string{"category": "kubernetes"}},
		{"models by category and model", h.GetMeshmodelModelsByCategoriesByModel, map[string]string{"category": "kubernetes", "model": "kubernetes"}},
		{"models by name", h.GetMeshmodelModelsByName, map[string]string{"name": "kubernetes"}},
		{"models", h.GetMeshmodelModels, nil},
		{"categories", h.GetMeshmodelCategories, nil},
		{"categories by name", h.GetMeshmodelCategoriesByName, map[string]string{"category": "kubernetes"}},
		{"components by name, model and category", h.GetMeshmodelComponentsByNameByModelByCategory, map[string]string{"name": "Pod", "model": "kubernetes", "category": "Scheduling & Orchestration"}},
		{"components by name and category", h.GetMeshmodelComponentsByNameByCategory, map[string]string{"name": "Pod", "category": "Scheduling & Orchestration"}},
		{"components by name and model", h.GetMeshmodelComponentsByNameByModel, map[string]string{"name": "Pod", "model": "kubernetes"}},
		{"components by name", h.GetAllMeshmodelComponentsByName, map[string]string{"name": "Pod"}},
		{"components by model and category", h.GetMeshmodelComponentByModelByCategory, map[string]string{"model": "kubernetes", "category": "Scheduling & Orchestration"}},
		{"components by model", h.GetMeshmodelComponentByModel, map[string]string{"model": "kubernetes"}},
		{"components by category", h.GetMeshmodelComponentByCategory, map[string]string{"category": "Scheduling & Orchestration"}},
		{"relationships by name", h.GetMeshmodelRelationshipByName, map[string]string{"model": "kubernetes", "name": "Network"}},
		{"relationships", h.GetAllMeshmodelRelationships, nil},
		{"policies by name", h.GetAllMeshmodelPoliciesByName, map[string]string{"model": "kubernetes", "name": "Network"}},
		{"policies", h.GetAllMeshmodelPolicies, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req = mux.SetURLVars(req, tt.vars)
			rec := httptest.NewRecorder()

			tt.handler(rec, req)

			assert.Equal(t, http.StatusInternalServerError, rec.Code)
			assert.Contains(t, rec.Body.String(), ErrGetMeshModelsCode)
		})
	}
}
