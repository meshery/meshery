package handlers

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/meshery/meshkit/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSanitizeRegistryOrder(t *testing.T) {
	tests := []struct {
		name          string
		order         string
		sort          string
		wantColumn    string
		wantDirection string
	}{
		{"column only defaults to ascending", "display_name", "", "display_name", "asc"},
		{"separate direction", "display_name", "desc", "display_name", "desc"},
		{"direction in order", "displayName desc", "", "display_name", "desc"},
		{"unknown column is dropped", "does_not_exist", "", "", ""},
		{"injection is dropped", "display_name; DROP TABLE component_definition_dbs", "", "", ""},
		{"trailing statement is dropped", "display_name desc, id", "", "", ""},
		{"empty order is dropped", "", "desc", "", ""},
		{"unknown direction falls back to ascending", "display_name", "sideways", "display_name", "asc"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			column, direction := sanitizeRegistryOrder(tt.order, tt.sort, componentOrderColumns)
			assert.Equal(t, tt.wantColumn, column)
			assert.Equal(t, tt.wantDirection, direction)
		})
	}
}

// TestRegistryListHandlersDoNotFailOnUnsafeOrder pins that a malformed or
// unknown order parameter falls back to the filter's default order. The
// registry filter passes OrderOn to gorm.Order, so forwarding it unchecked
// turned a client mistake into a 500 with raw SQL in the response.
func TestRegistryListHandlersDoNotFailOnUnsafeOrder(t *testing.T) {
	rm, _ := newTestRegistryDB(t)
	log, err := logger.New("registry-order-test", logger.Options{})
	require.NoError(t, err)
	h := &Handler{registryManager: rm, log: log}

	handlers := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"components", h.GetAllMeshmodelComponents},
		{"registrants", h.GetMeshmodelRegistrants},
	}

	for _, handler := range handlers {
		for _, order := range []string{
			"does_not_exist desc",
			"display_name; DROP TABLE component_definition_dbs",
		} {
			t.Run(handler.name+"/"+order, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, "/?order="+url.QueryEscape(order), nil)
				rec := httptest.NewRecorder()

				handler.handler(rec, req)

				assert.Equal(t, http.StatusOK, rec.Code)
			})
		}
	}
}
