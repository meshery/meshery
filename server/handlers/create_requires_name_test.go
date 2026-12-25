package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/models"
)

// Creating an environment or a workspace without a name must be refused before
// it reaches the provider, which would otherwise store a blank entry.
func TestCreateRequiresName(t *testing.T) {
	providerErr := errors.New("the provider must not be called")
	const org = `"organizationId":"11111111-1111-1111-1111-111111111111"`

	for _, body := range []string{`{` + org + `}`, `{"name":"   ",` + org + `}`} {
		for _, resource := range []string{"environments", "workspaces"} {
			h := newTestHandler(t, map[string]models.Provider{}, "")
			req := httptest.NewRequest(http.MethodPost, "/api/"+resource, strings.NewReader(body))
			rec := httptest.NewRecorder()

			if resource == "environments" {
				h.SaveEnvironment(rec, req, nil, nil, &environmentFailingProvider{err: providerErr})
			} else {
				h.SaveWorkspaceHandler(rec, req, nil, nil, newWorkspaceFailingProvider(providerErr))
			}

			if rec.Code != http.StatusBadRequest {
				t.Errorf("POST /api/%s %s: status = %d, want %d", resource, body, rec.Code, http.StatusBadRequest)
			}
		}
	}
}
