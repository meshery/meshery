package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/meshmodel/entity"
	"github.com/meshery/meshkit/models/meshmodel/registry"
	connectionv1beta3 "github.com/meshery/schemas/models/v1beta3/connection"
	"github.com/stretchr/testify/require"
)

func TestGetConnectionDefinitionsSanitizesOrder(t *testing.T) {
	db := newConnectionDefTestDB(t)
	rm, err := registry.NewRegistryManager(db)
	require.NoError(t, err)

	for _, name := range []string{"alpha", "beta", "gamma"} {
		def := &connectionv1beta3.ConnectionDefinition{
			ID:             uuid.Must(uuid.NewV4()),
			Name:           name,
			Kind:           name + "-kind",
			ConnectionType: "platform",
			Status:         connectionv1beta3.ConnectionStatus(connectionv1beta3.Discovered),
		}
		require.NoError(t, db.Create(def).Error)
	}

	h := &Handler{
		config:          &models.HandlerConfig{},
		log:             newTestLogger(t),
		dbHandler:       db,
		registryManager: rm,
	}

	req := httptest.NewRequest(http.MethodGet, "/api/registry/connections?order=name&sort=desc", nil)
	rw := httptest.NewRecorder()
	h.GetConnectionDefinitions(rw, req)
	require.Equal(t, http.StatusOK, rw.Code, rw.Body.String())

	var descPage connectionv1beta3.ConnectionDefinitionPage
	require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &descPage))
	require.Len(t, descPage.ConnectionDefinitions, 3)
	require.Equal(t, "gamma", descPage.ConnectionDefinitions[0].Name)
	require.Equal(t, "alpha", descPage.ConnectionDefinitions[2].Name)

	reqSQL := httptest.NewRequest(http.MethodGet, "/api/registry/connections?order=CASE+WHEN+1=1+THEN+name+DESC+ELSE+kind+END", nil)
	rwSQL := httptest.NewRecorder()
	h.GetConnectionDefinitions(rwSQL, reqSQL)
	require.Equal(t, http.StatusOK, rwSQL.Code, rwSQL.Body.String())

	var fallbackPage connectionv1beta3.ConnectionDefinitionPage
	require.NoError(t, json.Unmarshal(rwSQL.Body.Bytes(), &fallbackPage))
	require.Len(t, fallbackPage.ConnectionDefinitions, 3)
	require.Equal(t, "alpha", fallbackPage.ConnectionDefinitions[0].Name)
	require.Equal(t, "gamma", fallbackPage.ConnectionDefinitions[2].Name)
}

func TestRegistryHandlersRejectOversizedBodies(t *testing.T) {
	h := &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}

	oversizedReg := "{\"entityType\":\"component\",\"entity\":\"" + strings.Repeat("a", maxRegistryRegistrationPayloadSize+1024) + "\"}"

	t.Run("RegisterMeshmodelComponents", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/registry/components", strings.NewReader(oversizedReg))
		rw := httptest.NewRecorder()
		h.RegisterMeshmodelComponents(rw, req)
		require.Equal(t, http.StatusRequestEntityTooLarge, rw.Code)
	})

	t.Run("RegisterMeshmodelRelationships", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/registry/relationships", strings.NewReader(oversizedReg))
		rw := httptest.NewRecorder()
		h.RegisterMeshmodelRelationships(rw, req)
		require.Equal(t, http.StatusRequestEntityTooLarge, rw.Code)
	})

	t.Run("UpdateEntityStatus", func(t *testing.T) {
		oversizedStatus := "{\"id\":\"1\",\"status\":\"" + strings.Repeat("a", maxEntityStatusPayloadSize+1024) + "\"}"
		req := httptest.NewRequest(http.MethodPost, "/api/registry/models/status", strings.NewReader(oversizedStatus))
		req = mux.SetURLVars(req, map[string]string{"entityType": "models"})
		rw := httptest.NewRecorder()
		provider := &models.DefaultLocalProvider{}
		user := &models.User{ID: uuid.Must(uuid.NewV4())}
		h.UpdateEntityStatus(rw, req, nil, user, provider)
		require.Equal(t, http.StatusRequestEntityTooLarge, rw.Code)
	})
}

func TestRegisterMeshmodelComponentsRejectsTraversalModelNameAndKind(t *testing.T) {
	h := &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}

	cases := []struct {
		name      string
		modelName string
		kind      string
	}{
		{name: "traversal model name", modelName: "../../outside", kind: "Pod"},
		{name: "backslash model name", modelName: "a\\b", kind: "Pod"},
		{name: "traversal component kind", modelName: "kubernetes", kind: "../evil"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			compJSON, err := json.Marshal(map[string]any{
				"component": map[string]any{"kind": tc.kind, "version": "v1"},
				"model": map[string]any{
					"name":    tc.modelName,
					"version": "1.0.0",
					"model":   map[string]any{"version": "1.0.0"},
				},
			})
			require.NoError(t, err)

			payload := registry.MeshModelRegistrantData{
				EntityType: entity.ComponentDefinition,
				Entity:     compJSON,
			}
			body, err := json.Marshal(payload)
			require.NoError(t, err)

			req := httptest.NewRequest(http.MethodPost, "/api/registry/components", bytes.NewReader(body))
			rw := httptest.NewRecorder()
			h.RegisterMeshmodelComponents(rw, req)
			require.Equal(t, http.StatusBadRequest, rw.Code, rw.Body.String())
		})
	}
}

// The accepted git form is the one the UI's URL import wizard requires for
// GitHub sources.
func TestValidateModelSourceURL(t *testing.T) {
	require.NoError(t, validateModelSourceURL("git://github.com/cert-manager/cert-manager/master/deploy/crds"))
	require.NoError(t, validateModelSourceURL("https://example.com/chart.tgz"))

	for _, rawURL := range []string{
		"git://169.254.169.254/latest/meta-data",
		"git://evil.example/owner/repo",
		"git://github.com.evil.example/owner/repo",
		"git://user@github.com/owner/repo",
		"git://github.com:9418/owner/repo",
		"file:///etc/passwd",
		"http://169.254.169.254/latest/meta-data/",
	} {
		require.Error(t, validateModelSourceURL(rawURL), rawURL)
	}
}

func TestRegisterMeshmodelsHardening(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	sysID := uuid.Must(uuid.NewV4())
	h.SystemID = &sysID
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	cases := []struct {
		name string
		body string
	}{
		{
			name: "url case rejects metadata IP SSRF",
			body: `{"uploadType":"url","importBody":{"url":"http://169.254.169.254/latest/meta-data/","model":{"model":"safemodel","registrant":"artifacthub"}}}`,
		},
		{
			name: "url case rejects file scheme",
			body: `{"uploadType":"url","importBody":{"url":"file:///etc/passwd","model":{"model":"safemodel","registrant":"artifacthub"}}}`,
		},
		{
			name: "url case rejects traversal model name",
			body: `{"uploadType":"url","importBody":{"url":"https://example.com/chart.tgz","model":{"model":"../../escape","registrant":"artifacthub"}}}`,
		},
		{
			name: "file case rejects traversal filename",
			body: `{"uploadType":"file","importBody":{"file_name":"../../evil.tar","model_file":"aGVsbG8="}}`,
		},
		{
			name: "file case rejects non-string model_file without panic",
			body: `{"uploadType":"file","importBody":{"file_name":"model.tar","model_file":1}}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/registry/register", strings.NewReader(tc.body))
			rw := httptest.NewRecorder()
			h.RegisterMeshmodels(rw, req, nil, user, provider)
			require.Equal(t, http.StatusBadRequest, rw.Code, rw.Body.String())
		})
	}
}

func TestRegistryHandlersEnforceBodyLimitAfterJSON(t *testing.T) {
	h := &Handler{
		config: &models.HandlerConfig{},
		log:    newTestLogger(t),
	}

	handlers := []struct {
		name  string
		limit int
		call  func(http.ResponseWriter, *http.Request)
	}{
		{"RegisterMeshmodelComponents", maxRegistryRegistrationPayloadSize, h.RegisterMeshmodelComponents},
		{"RegisterMeshmodelRelationships", maxRegistryRegistrationPayloadSize, h.RegisterMeshmodelRelationships},
		{"UpdateEntityStatus", maxEntityStatusPayloadSize, func(rw http.ResponseWriter, r *http.Request) {
			r = mux.SetURLVars(r, map[string]string{"entityType": "models"})
			h.UpdateEntityStatus(rw, r, nil, &models.User{ID: uuid.Must(uuid.NewV4())}, &models.DefaultLocalProvider{})
		}},
	}

	const object = `{}`
	setViperForTest(t, "REGISTRY_LOG_FILE", filepath.Join(t.TempDir(), "registry.log"))
	for _, tc := range handlers {
		for _, size := range []struct {
			name string
			n    int
		}{
			{"one byte over limit", tc.limit + 1},
			{"excess trailing whitespace", tc.limit + 1024},
		} {
			t.Run(tc.name+"/"+size.name, func(t *testing.T) {
				body := object + strings.Repeat(" ", size.n-len(object))
				req := httptest.NewRequest(http.MethodPost, "/api/registry", strings.NewReader(body))
				rw := httptest.NewRecorder()
				tc.call(rw, req)
				require.Equal(t, http.StatusRequestEntityTooLarge, rw.Code, rw.Body.String())
			})
		}

		if tc.name != "UpdateEntityStatus" {
			t.Run(tc.name+"/exact limit", func(t *testing.T) {
				body := object + strings.Repeat(" ", tc.limit-len(object))
				req := httptest.NewRequest(http.MethodPost, "/api/registry", strings.NewReader(body))
				rw := httptest.NewRecorder()
				tc.call(rw, req)
				require.Equal(t, http.StatusOK, rw.Code, rw.Body.String())
			})
		}
	}
}

func TestRegisterMeshmodelsRejectsAmbiguousModelNameWhitespace(t *testing.T) {
	h, provider := newDeleteConnectionFixture(t)
	sysID := uuid.Must(uuid.NewV4())
	h.SystemID = &sysID
	user := &models.User{ID: uuid.Must(uuid.NewV4())}

	for _, name := range []string{" safemodel", "safemodel ", "\tsafemodel"} {
		body, err := json.Marshal(map[string]any{
			"uploadType": "url",
			"importBody": map[string]any{
				"url":   "https://example.com/chart.tgz",
				"model": map[string]any{"model": name, "registrant": "artifacthub"},
			},
		})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/api/registry/register", bytes.NewReader(body))
		rw := httptest.NewRecorder()
		h.RegisterMeshmodels(rw, req, nil, user, provider)
		require.Equal(t, http.StatusBadRequest, rw.Code, rw.Body.String())
	}
}
