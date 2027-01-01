// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package handlers

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	googleuuid "github.com/google/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	gopolicies "github.com/meshery/meshery/server/policies"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshsync/pkg/model"
	"github.com/stretchr/testify/require"
)

// newMockHandler initializes a mock Handler instance configured for testing.
func newMockHandler(t *testing.T) *Handler {
	t.Helper()
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("create logger: %v", err)
	}
	return &Handler{
		config: &models.HandlerConfig{
			Providers:          map[string]models.Provider{},
			ProviderCookieName: "meshery-provider",
		},
		log: log,
	}
}

// newMeshSyncTestFixture sets up an in-memory SQLite database, migrates MeshSync models,
// and returns an initialized Handler along with a mock provider and database handle.
func newMeshSyncTestFixture(t *testing.T) (*Handler, *models.DefaultLocalProvider, database.Handler) {
	t.Helper()

	db, err := database.New(database.Options{Engine: database.SQLITE, Filename: ":memory:"})
	if err != nil {
		if strings.Contains(err.Error(), "go-sqlite3 requires cgo") {
			t.Skip("skipping SQLite test: go-sqlite3 requires cgo (disabled on this platform)")
		}
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() {
		if db.DB != nil {
			if sqlDB, err := db.DB.DB(); err == nil && sqlDB != nil {
				_ = sqlDB.Close()
			}
		}
	})

	if err := db.AutoMigrate(
		&model.KubernetesResource{},
		&model.KubernetesResourceObjectMeta{},
		&model.KubernetesKeyValue{},
		&model.KubernetesResourceSpec{},
		&model.KubernetesResourceStatus{},
	); err != nil {
		t.Fatalf("migrate meshsync tables: %v", err)
	}

	h := newMockHandler(t)

	provider := &models.DefaultLocalProvider{
		GenericPersister: &db,
	}

	return h, provider, db
}

// TestGetMeshSyncResourceByID_InvalidUUID verifies that passing an invalid UUID returns HTTP 400 Bad Request.
func TestGetMeshSyncResourceByID_InvalidUUID(t *testing.T) {
	h := newMockHandler(t)
	provider := &models.DefaultLocalProvider{}

	req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources/not-a-uuid", nil)
	req = mux.SetURLVars(req, map[string]string{"id": "not-a-uuid"})
	rec := httptest.NewRecorder()

	h.GetMeshSyncResourceByID(rec, req, nil, nil, provider)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400 for invalid UUID, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	assertJSONErrorEnvelope(t, rec.Result())
}

// TestGetMeshSyncResourceByID_NotFound verifies that querying a non-existent resource returns HTTP 404 Not Found.
func TestGetMeshSyncResourceByID_NotFound(t *testing.T) {
	h, provider, _ := newMeshSyncTestFixture(t)

	randomID := uuid.Must(uuid.NewV4()).String()
	req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources/"+randomID, nil)
	req = mux.SetURLVars(req, map[string]string{"id": randomID})
	rec := httptest.NewRecorder()

	h.GetMeshSyncResourceByID(rec, req, nil, nil, provider)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected status 404 for non-existent resource, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	assertJSONErrorEnvelope(t, rec.Result())
}

// TestGetMeshSyncResourceByID_Success verifies that querying an existing resource returns HTTP 200 OK with JSON data.
func TestGetMeshSyncResourceByID_Success(t *testing.T) {
	h, provider, db := newMeshSyncTestFixture(t)

	resID := uuid.Must(uuid.NewV4()).String()
	meta := model.KubernetesResourceObjectMeta{
		ID:   resID,
		Name: "test-resource",
		UID:  resID,
	}
	if err := db.Create(&meta).Error; err != nil {
		t.Fatalf("failed to seed resource meta: %v", err)
	}

	resource := model.KubernetesResource{
		ID:        resID,
		ClusterID: "test-cluster",
		ComponentMetadata: map[string]interface{}{
			"name": "test-resource",
		},
	}
	// Insert via Table to preserve exact UUID primary key without BeforeCreate hook overriding it
	if err := db.Table("kubernetes_resources").Create(&resource).Error; err != nil {
		t.Fatalf("failed to seed resource: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources/"+resID, nil)
	req = mux.SetURLVars(req, map[string]string{"id": resID})
	rec := httptest.NewRecorder()

	h.GetMeshSyncResourceByID(rec, req, nil, nil, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d (body=%q)", rec.Code, rec.Body.String())
	}

	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("expected Content-Type application/json, got %q", ct)
	}
}

func TestMeshSyncConfigMapBinaryDataResponses(t *testing.T) {
	for _, tc := range []struct {
		name           string
		apiVersion     string
		kind           string
		data           string
		binaryData     string
		wantData       string
		wantBinaryData bool
	}{
		{name: "binary-only", kind: "ConfigMap", binaryData: `{"blob":"AQI=","zero":"AA=="}`, wantData: `{}`, wantBinaryData: true},
		{name: "mixed-content", kind: "ConfigMap", data: `{"mode":"demo"}`, binaryData: `{"blob":"AQI="}`, wantData: `{"mode":"demo"}`, wantBinaryData: true},
		{name: "zero-byte-and-nonempty", kind: "ConfigMap", binaryData: `{"empty":"","blob":"AQI="}`, wantData: `{}`, wantBinaryData: true},
		{name: "zero-byte-only", kind: "ConfigMap", binaryData: `{"empty":""}`, wantData: `{}`, wantBinaryData: true},
		{name: "binary-data-absent", kind: "ConfigMap", data: `{"mode":"demo"}`, wantData: `{"mode":"demo"}`},
		{name: "binary-data-empty-object", kind: "ConfigMap", binaryData: `{}`, wantData: `{}`},
		{name: "binary-data-malformed", kind: "ConfigMap", binaryData: `{"blob":`, wantData: `{}`},
		{name: "binary-data-non-string-value", kind: "ConfigMap", binaryData: `{"blob":null}`, wantData: `{}`},
		{name: "non-configmap", kind: "Secret", binaryData: `{"blob":"AQI="}`, wantData: `{}`},
		{name: "non-v1-configmap", apiVersion: "v2", kind: "ConfigMap", binaryData: `{"blob":"AQI="}`, wantData: `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, provider, db := newMeshSyncTestFixture(t)
			h.GoEngine = gopolicies.NewGoEngine(h.log)
			apiVersion := tc.apiVersion
			if apiVersion == "" {
				apiVersion = "v1"
			}

			resource := model.KubernetesResource{
				APIVersion: apiVersion,
				Kind:       tc.kind,
				ClusterID:  "test-cluster",
				Data:       tc.data,
				BinaryData: tc.binaryData,
				KubernetesResourceMeta: &model.KubernetesResourceObjectMeta{
					Name:      "settings",
					Namespace: "default",
					UID:       uuid.Must(uuid.NewV4()).String(),
				},
				ComponentMetadata: map[string]interface{}{
					"component": map[string]interface{}{"kind": tc.kind, "version": apiVersion},
				},
			}
			require.NoError(t, db.Create(&resource).Error)

			assertConfiguration := func(t *testing.T, configuration map[string]json.RawMessage) {
				t.Helper()
				require.JSONEq(t, tc.wantData, string(configuration["data"]))
				if !tc.wantBinaryData {
					require.NotContains(t, configuration, "binaryData")
				} else {
					require.Contains(t, configuration, "binaryData")
					require.JSONEq(t, tc.binaryData, string(configuration["binaryData"]))
				}
			}

			type componentResponse struct {
				Configuration map[string]json.RawMessage
			}

			t.Run("asDesign", func(t *testing.T) {
				query := url.Values{"asDesign": {"true"}, "clusterIds": {`["test-cluster"]`}, "kind": {tc.kind}}
				req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources?"+query.Encode(), nil)
				rec := httptest.NewRecorder()
				h.GetMeshSyncResources(rec, req, nil, nil, provider)

				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				var response struct {
					Design struct {
						Components []componentResponse
					}
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
				require.Len(t, response.Design.Components, 1)
				assertConfiguration(t, response.Design.Components[0].Configuration)
			})

			t.Run("detail", func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources/"+resource.ID, nil)
				req = mux.SetURLVars(req, map[string]string{"id": resource.ID})
				rec := httptest.NewRecorder()
				h.GetMeshSyncResourceByID(rec, req, nil, nil, provider)

				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				var response componentResponse
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
				assertConfiguration(t, response.Configuration)
			})
		})
	}
}

func TestMeshSyncSecretTypeAndImmutableResponses(t *testing.T) {
	const (
		tlsData          = `{"tls.crt":"ZHVtbXk=","tls.key":"ZHVtbXk="}`
		dockerConfigData = `{".dockerconfigjson":"e30="}`
		dummyData        = `{"key":"ZHVtbXk="}`
		configMapData    = `{"mode":"demo"}`
	)

	// An empty wantType or wantImmutable means the field must be absent.
	for _, tc := range []struct {
		name          string
		apiVersion    string
		kind          string
		data          string
		storedType    string
		immutable     string
		wantType      string
		wantImmutable string
	}{
		{name: "tls-secret", kind: "Secret", data: tlsData, storedType: "kubernetes.io/tls", wantType: "kubernetes.io/tls"},
		{name: "dockerconfigjson-secret", kind: "Secret", data: dockerConfigData, storedType: "kubernetes.io/dockerconfigjson", wantType: "kubernetes.io/dockerconfigjson"},
		{name: "opaque-secret", kind: "Secret", data: dummyData, storedType: "Opaque", wantType: "Opaque"},
		{name: "secret-without-type", kind: "Secret", data: dummyData},
		{name: "secret-immutable-true", kind: "Secret", data: dummyData, storedType: "Opaque", immutable: "true", wantType: "Opaque", wantImmutable: "true"},
		{name: "secret-immutable-false", kind: "Secret", data: dummyData, storedType: "Opaque", immutable: "false", wantType: "Opaque", wantImmutable: "false"},
		{name: "secret-immutable-null", kind: "Secret", data: dummyData, storedType: "Opaque", immutable: "null", wantType: "Opaque"},
		{name: "secret-immutable-invalid", kind: "Secret", data: dummyData, storedType: "Opaque", immutable: "1", wantType: "Opaque"},
		{name: "configmap-immutable-true", kind: "ConfigMap", data: configMapData, immutable: "true", wantImmutable: "true"},
		{name: "configmap-immutable-false", kind: "ConfigMap", data: configMapData, immutable: "false", wantImmutable: "false"},
		{name: "configmap-immutable-null", kind: "ConfigMap", data: configMapData, immutable: "null"},
		{name: "configmap-immutable-invalid", kind: "ConfigMap", data: configMapData, immutable: "invalid"},
		{name: "configmap-with-type", kind: "ConfigMap", data: configMapData, storedType: "kubernetes.io/tls"},
		{name: "non-v1-secret", apiVersion: "v2", kind: "Secret", data: dummyData, storedType: "kubernetes.io/tls", immutable: "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, provider, db := newMeshSyncTestFixture(t)
			h.GoEngine = gopolicies.NewGoEngine(h.log)
			apiVersion := tc.apiVersion
			if apiVersion == "" {
				apiVersion = "v1"
			}

			resource := model.KubernetesResource{
				APIVersion: apiVersion,
				Kind:       tc.kind,
				ClusterID:  "test-cluster",
				Data:       tc.data,
				Type:       tc.storedType,
				Immutable:  tc.immutable,
				KubernetesResourceMeta: &model.KubernetesResourceObjectMeta{
					Name:      "demo",
					Namespace: "default",
					UID:       uuid.Must(uuid.NewV4()).String(),
				},
				ComponentMetadata: map[string]interface{}{
					"component": map[string]interface{}{"kind": tc.kind, "version": apiVersion},
				},
			}
			require.NoError(t, db.Create(&resource).Error)

			assertConfiguration := func(t *testing.T, configuration map[string]json.RawMessage) {
				t.Helper()
				require.JSONEq(t, tc.data, string(configuration["data"]))
				if tc.wantType == "" {
					require.NotContains(t, configuration, "type")
				} else {
					require.Contains(t, configuration, "type")
					require.JSONEq(t, `"`+tc.wantType+`"`, string(configuration["type"]))
				}
				if tc.wantImmutable == "" {
					require.NotContains(t, configuration, "immutable")
				} else {
					require.Contains(t, configuration, "immutable")
					// The raw JSON is unquoted only for a boolean, not for a string.
					require.Equal(t, tc.wantImmutable, string(configuration["immutable"]))
				}
			}

			type componentResponse struct {
				Configuration map[string]json.RawMessage
			}

			t.Run("asDesign", func(t *testing.T) {
				query := url.Values{"asDesign": {"true"}, "clusterIds": {`["test-cluster"]`}, "kind": {tc.kind}}
				req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources?"+query.Encode(), nil)
				rec := httptest.NewRecorder()
				h.GetMeshSyncResources(rec, req, nil, nil, provider)

				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				var response struct {
					Design struct {
						Components []componentResponse
					}
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
				require.Len(t, response.Design.Components, 1)
				assertConfiguration(t, response.Design.Components[0].Configuration)
			})

			t.Run("detail", func(t *testing.T) {
				req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources/"+resource.ID, nil)
				req = mux.SetURLVars(req, map[string]string{"id": resource.ID})
				rec := httptest.NewRecorder()
				h.GetMeshSyncResourceByID(rec, req, nil, nil, provider)

				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				var response componentResponse
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
				assertConfiguration(t, response.Configuration)
			})
		})
	}
}

// The expected values follow the Kubernetes token controller: it deletes a token Secret
// whose UID annotation does not match the ServiceAccount, and only issues a token when
// the Secret has none and is not immutable.
func TestMeshSyncServiceAccountTokenSecretResponses(t *testing.T) {
	const (
		tokenType = "kubernetes.io/service-account-token"
		nameKey   = "kubernetes.io/service-account.name"
		uidKey    = "kubernetes.io/service-account.uid"
		data      = `{"token":"ZHVtbXk=","ca.crt":"ZHVtbXk=","namespace":"ZGVmYXVsdA==","extra":"ZHVtbXk="}`
	)

	h, provider, db := newMeshSyncTestFixture(t)
	h.GoEngine = gopolicies.NewGoEngine(h.log)

	id := uuid.Must(uuid.NewV4()).String()
	resource := model.KubernetesResource{
		ID:         id,
		APIVersion: "v1",
		Kind:       "Secret",
		ClusterID:  "test-cluster",
		Data:       data,
		Type:       tokenType,
		Immutable:  "true",
		KubernetesResourceMeta: &model.KubernetesResourceObjectMeta{
			Name:      "demo-token",
			Namespace: "default",
			UID:       uuid.Must(uuid.NewV4()).String(),
			Annotations: []*model.KubernetesKeyValue{
				{Kind: model.KindAnnotation, Key: nameKey, Value: "demo"},
				{Kind: model.KindAnnotation, Key: uidKey, Value: "source-cluster-uid"},
				{Kind: model.KindAnnotation, Key: "example.com/keep", Value: "yes"},
			},
		},
		ComponentMetadata: map[string]interface{}{
			"component": map[string]interface{}{"kind": "Secret", "version": "v1"},
		},
	}
	require.NoError(t, db.Create(&resource).Error)

	type componentResponse struct {
		Configuration struct {
			Type      *string
			Immutable *bool
			Data      json.RawMessage
			Metadata  struct{ Annotations map[string]string }
		}
	}

	getDesignSecret := func(t *testing.T, annotations string) componentResponse {
		t.Helper()
		query := url.Values{"asDesign": {"true"}, "clusterIds": {`["test-cluster"]`}, "annotations": {annotations}}
		req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources?"+query.Encode(), nil)
		rec := httptest.NewRecorder()
		h.GetMeshSyncResources(rec, req, nil, nil, provider)

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var response struct {
			Design struct{ Components []componentResponse }
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
		require.Len(t, response.Design.Components, 1)
		return response.Design.Components[0]
	}

	t.Run("design leaves out what the source cluster generated", func(t *testing.T) {
		configuration := getDesignSecret(t, "true").Configuration
		require.NotNil(t, configuration.Type)
		require.Equal(t, tokenType, *configuration.Type)
		require.Nil(t, configuration.Immutable)
		require.JSONEq(t, `{"extra":"ZHVtbXk="}`, string(configuration.Data))
		require.Equal(t, map[string]string{nameKey: "demo", "example.com/keep": "yes"}, configuration.Metadata.Annotations)
	})

	t.Run("design without annotations leaves out the type", func(t *testing.T) {
		configuration := getDesignSecret(t, "false").Configuration
		require.Nil(t, configuration.Type)
		require.Nil(t, configuration.Immutable)
		require.JSONEq(t, data, string(configuration.Data))
	})

	t.Run("detail shows the live Secret", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources/"+resource.ID, nil)
		req = mux.SetURLVars(req, map[string]string{"id": resource.ID})
		rec := httptest.NewRecorder()
		h.GetMeshSyncResourceByID(rec, req, nil, nil, provider)

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var response componentResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
		require.NotNil(t, response.Configuration.Type)
		require.Equal(t, tokenType, *response.Configuration.Type)
		require.JSONEq(t, data, string(response.Configuration.Data))
		require.Equal(t, "source-cluster-uid", response.Configuration.Metadata.Annotations[uidKey])
	})
}

// TestDeleteMeshSyncResource_InvalidUUID verifies that passing an invalid resource ID returns HTTP 400 Bad Request.
func TestDeleteMeshSyncResource_InvalidUUID(t *testing.T) {
	h := newMockHandler(t)
	provider := &models.DefaultLocalProvider{}

	req := httptest.NewRequest(http.MethodDelete, "/api/system/meshsync/resources/invalid-uuid", nil)
	req = mux.SetURLVars(req, map[string]string{"id": "invalid-uuid"})
	rec := httptest.NewRecorder()

	h.DeleteMeshSyncResource(rec, req, nil, nil, provider)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400 for invalid UUID, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	assertJSONErrorEnvelope(t, rec.Result())
}

// TestDeleteMeshSyncResource_NotFound verifies that attempting to delete a non-existent resource returns HTTP 404 Not Found.
func TestDeleteMeshSyncResource_NotFound(t *testing.T) {
	h, provider, _ := newMeshSyncTestFixture(t)

	randomID := uuid.Must(uuid.NewV4()).String()
	req := httptest.NewRequest(http.MethodDelete, "/api/system/meshsync/resources/"+randomID, nil)
	req = mux.SetURLVars(req, map[string]string{"id": randomID})
	rec := httptest.NewRecorder()

	h.DeleteMeshSyncResource(rec, req, nil, nil, provider)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected status 404 for non-existent resource, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	assertJSONErrorEnvelope(t, rec.Result())
}

// TestDeleteMeshSyncResource_Success verifies that deleting an existing resource removes it and returns HTTP 200 OK.
func TestDeleteMeshSyncResource_Success(t *testing.T) {
	h, provider, db := newMeshSyncTestFixture(t)

	resID := uuid.Must(uuid.NewV4()).String()
	resource := model.KubernetesResource{
		ID:        resID,
		ClusterID: "test-cluster",
	}
	if err := db.Table("kubernetes_resources").Create(&resource).Error; err != nil {
		t.Fatalf("failed to seed resource: %v", err)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/system/meshsync/resources/"+resID, nil)
	req = mux.SetURLVars(req, map[string]string{"id": resID})
	rec := httptest.NewRecorder()

	h.DeleteMeshSyncResource(rec, req, nil, nil, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d (body=%q)", rec.Code, rec.Body.String())
	}

	var response struct {
		Deleted bool `json:"deleted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("failed to unmarshal delete response: %v (body=%q)", err, rec.Body.String())
	}
	if !response.Deleted {
		t.Errorf("expected deleted to be true, got false")
	}

	// Verify the entity is truly deleted from the database
	var check model.KubernetesResource
	err := db.Where("id = ?", resID).First(&check).Error
	if err == nil {
		t.Errorf("expected resource to be deleted from database, but it still exists")
	}
}

// TestGetMeshSyncResourceByID_Base64ID_Success verifies that querying a resource by a valid base64 composite ID succeeds.
func TestGetMeshSyncResourceByID_Base64ID_Success(t *testing.T) {
	h, provider, db := newMeshSyncTestFixture(t)

	base64ID := base64.StdEncoding.EncodeToString([]byte("test-cluster.Pod.v1.default.test-base64-resource"))
	meta := model.KubernetesResourceObjectMeta{
		ID:   base64ID,
		Name: "test-base64-resource",
		UID:  base64ID,
	}
	if err := db.Create(&meta).Error; err != nil {
		t.Fatalf("failed to seed resource meta: %v", err)
	}

	resource := model.KubernetesResource{
		ID:        base64ID,
		ClusterID: "test-cluster",
		ComponentMetadata: map[string]interface{}{
			"name": "test-base64-resource",
		},
	}
	if err := db.Table("kubernetes_resources").Create(&resource).Error; err != nil {
		t.Fatalf("failed to seed resource: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources/"+base64ID, nil)
	req = mux.SetURLVars(req, map[string]string{"id": base64ID})
	rec := httptest.NewRecorder()

	h.GetMeshSyncResourceByID(rec, req, nil, nil, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d (body=%q)", rec.Code, rec.Body.String())
	}

	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("expected Content-Type application/json, got %q", ct)
	}
}

// TestDeleteMeshSyncResource_Base64ID_Success verifies that deleting a resource by a valid base64 composite ID succeeds.
func TestDeleteMeshSyncResource_Base64ID_Success(t *testing.T) {
	h, provider, db := newMeshSyncTestFixture(t)

	base64ID := base64.StdEncoding.EncodeToString([]byte("test-cluster.Pod.v1.default.test-delete-base64"))
	resource := model.KubernetesResource{
		ID:        base64ID,
		ClusterID: "test-cluster",
	}
	if err := db.Table("kubernetes_resources").Create(&resource).Error; err != nil {
		t.Fatalf("failed to seed resource: %v", err)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/system/meshsync/resources/"+base64ID, nil)
	req = mux.SetURLVars(req, map[string]string{"id": base64ID})
	rec := httptest.NewRecorder()

	h.DeleteMeshSyncResource(rec, req, nil, nil, provider)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d (body=%q)", rec.Code, rec.Body.String())
	}

	var response struct {
		Deleted bool `json:"deleted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("failed to unmarshal delete response: %v (body=%q)", err, rec.Body.String())
	}
	if !response.Deleted {
		t.Errorf("expected deleted to be true, got false")
	}
}

// TestGetMeshSyncResources_OrderBy verifies that the order query parameter properly
// applies ORDER BY sorting to the returned resources.
func TestGetMeshSyncResources_OrderBy(t *testing.T) {
	h, provider, db := newMeshSyncTestFixture(t)

	idA := uuid.Must(uuid.NewV4()).String()
	metaA := model.KubernetesResourceObjectMeta{
		ID:   idA,
		Name: "alpha-resource",
		UID:  idA,
	}
	if err := db.Create(&metaA).Error; err != nil {
		t.Fatalf("failed to seed metaA: %v", err)
	}
	resA := model.KubernetesResource{
		ID:        idA,
		ClusterID: "test-cluster",
		ComponentMetadata: map[string]interface{}{
			"name": "alpha-resource",
		},
	}
	if err := db.Table("kubernetes_resources").Create(&resA).Error; err != nil {
		t.Fatalf("failed to seed resA: %v", err)
	}

	idB := uuid.Must(uuid.NewV4()).String()
	metaB := model.KubernetesResourceObjectMeta{
		ID:   idB,
		Name: "beta-resource",
		UID:  idB,
	}
	if err := db.Create(&metaB).Error; err != nil {
		t.Fatalf("failed to seed metaB: %v", err)
	}
	resB := model.KubernetesResource{
		ID:        idB,
		ClusterID: "test-cluster",
		ComponentMetadata: map[string]interface{}{
			"name": "beta-resource",
		},
	}
	if err := db.Table("kubernetes_resources").Create(&resB).Error; err != nil {
		t.Fatalf("failed to seed resB: %v", err)
	}

	// Test 1: Order by name descending (beta should come before alpha)
	reqDesc := httptest.NewRequest(http.MethodGet, `/api/system/meshsync/resources?clusterIds=["test-cluster"]&order=name%20desc`, nil)
	recDesc := httptest.NewRecorder()
	h.GetMeshSyncResources(recDesc, reqDesc, nil, nil, provider)

	if recDesc.Code != http.StatusOK {
		t.Fatalf("expected status 200 for desc query, got %d (body=%q)", recDesc.Code, recDesc.Body.String())
	}

	var respDesc models.MeshSyncResourcesAPIResponse
	if err := json.Unmarshal(recDesc.Body.Bytes(), &respDesc); err != nil {
		t.Fatalf("failed to unmarshal desc response: %v (body=%q)", err, recDesc.Body.String())
	}
	if len(respDesc.Resources) != 2 {
		t.Fatalf("expected 2 resources, got %d", len(respDesc.Resources))
	}
	if respDesc.Resources[0].ID != idB || respDesc.Resources[1].ID != idA {
		t.Errorf("expected [beta, alpha] for name desc, got [%s, %s]", respDesc.Resources[0].ID, respDesc.Resources[1].ID)
	}

	// Test 2: Order by name ascending (alpha should come before beta)
	reqAsc := httptest.NewRequest(http.MethodGet, `/api/system/meshsync/resources?clusterIds=["test-cluster"]&order=name%20asc`, nil)
	recAsc := httptest.NewRecorder()
	h.GetMeshSyncResources(recAsc, reqAsc, nil, nil, provider)

	if recAsc.Code != http.StatusOK {
		t.Fatalf("expected status 200 for asc query, got %d (body=%q)", recAsc.Code, recAsc.Body.String())
	}

	var respAsc models.MeshSyncResourcesAPIResponse
	if err := json.Unmarshal(recAsc.Body.Bytes(), &respAsc); err != nil {
		t.Fatalf("failed to unmarshal asc response: %v (body=%q)", err, recAsc.Body.String())
	}
	if len(respAsc.Resources) != 2 {
		t.Fatalf("expected 2 resources, got %d", len(respAsc.Resources))
	}
	if respAsc.Resources[0].ID != idA || respAsc.Resources[1].ID != idB {
		t.Errorf("expected [alpha, beta] for name asc, got [%s, %s]", respAsc.Resources[0].ID, respAsc.Resources[1].ID)
	}

	// Test 3: No order param (exercises empty-guard behavior)
	reqNoOrder := httptest.NewRequest(http.MethodGet, `/api/system/meshsync/resources?clusterIds=["test-cluster"]`, nil)
	recNoOrder := httptest.NewRecorder()
	h.GetMeshSyncResources(recNoOrder, reqNoOrder, nil, nil, provider)

	if recNoOrder.Code != http.StatusOK {
		t.Fatalf("expected status 200 for no-order query, got %d (body=%q)", recNoOrder.Code, recNoOrder.Body.String())
	}

	var respNoOrder models.MeshSyncResourcesAPIResponse
	if err := json.Unmarshal(recNoOrder.Body.Bytes(), &respNoOrder); err != nil {
		t.Fatalf("failed to unmarshal no-order response: %v (body=%q)", err, recNoOrder.Body.String())
	}
	if len(respNoOrder.Resources) != 2 {
		t.Fatalf("expected 2 resources, got %d", len(respNoOrder.Resources))
	}

	// Test 4: Bare order param (exercises empty-guard behavior with bare order=)
	reqBareOrder := httptest.NewRequest(http.MethodGet, `/api/system/meshsync/resources?clusterIds=["test-cluster"]&order=`, nil)
	recBareOrder := httptest.NewRecorder()
	h.GetMeshSyncResources(recBareOrder, reqBareOrder, nil, nil, provider)

	if recBareOrder.Code != http.StatusOK {
		t.Fatalf("expected status 200 for bare-order query, got %d (body=%q)", recBareOrder.Code, recBareOrder.Body.String())
	}

	var respBareOrder models.MeshSyncResourcesAPIResponse
	if err := json.Unmarshal(recBareOrder.Body.Bytes(), &respBareOrder); err != nil {
		t.Fatalf("failed to unmarshal bare-order response: %v (body=%q)", err, recBareOrder.Body.String())
	}
	if len(respBareOrder.Resources) != 2 {
		t.Fatalf("expected 2 resources, got %d", len(respBareOrder.Resources))
	}
}

// The MeshSync table offers Cluster ID and Pattern resources as sortable
// columns, so both must reach the ORDER BY. cluster_id also exists on the joined
// metadata table and must not be ambiguous there.
func TestGetMeshSyncResources_OrderByResourceColumns(t *testing.T) {
	h, provider, db := newMeshSyncTestFixture(t)

	// Seeded out of order, so no case passes on insertion order. The pattern
	// resources run opposite to the clusters, so sorting by one is not sorting
	// by the other, and the metadata's cluster_id is constant. cluster-4 has no
	// pattern resource: such rows sort first ascending and last descending.
	for _, seed := range []struct{ cluster, patternResource, resourceType string }{
		{"cluster-2", "00000000-0000-4000-8000-000000000002", "kubernetes.io/dockerconfigjson"},
		{"cluster-4", "", "kubernetes.io/tls"},
		{"cluster-1", "00000000-0000-4000-8000-000000000003", "helm.sh/release.v1"},
		{"cluster-3", "00000000-0000-4000-8000-000000000001", "Opaque"},
	} {
		id := uuid.Must(uuid.NewV4()).String()
		meta := model.KubernetesResourceObjectMeta{ID: id, Name: seed.cluster, UID: id, ClusterID: "same"}
		if err := db.Create(&meta).Error; err != nil {
			t.Fatalf("seed metadata: %v", err)
		}
		var patternResource *googleuuid.UUID
		if seed.patternResource != "" {
			parsed := googleuuid.MustParse(seed.patternResource)
			patternResource = &parsed
		}
		res := model.KubernetesResource{
			ID:                id,
			ClusterID:         seed.cluster,
			PatternResource:   patternResource,
			Type:              seed.resourceType,
			ComponentMetadata: map[string]interface{}{"name": seed.cluster},
		}
		if err := db.Table("kubernetes_resources").Create(&res).Error; err != nil {
			t.Fatalf("seed resource: %v", err)
		}
	}

	for _, tc := range []struct{ order, want string }{
		{"cluster_id asc", "cluster-1,cluster-2,cluster-3,cluster-4"},
		{"cluster_id desc", "cluster-4,cluster-3,cluster-2,cluster-1"},
		{"pattern_resource asc", "cluster-4,cluster-3,cluster-2,cluster-1"},
		{"pattern_resource desc", "cluster-1,cluster-2,cluster-3,cluster-4"},
		{"type asc", "cluster-3,cluster-1,cluster-2,cluster-4"},
		{"type desc", "cluster-4,cluster-2,cluster-1,cluster-3"},
	} {
		t.Run(tc.order, func(t *testing.T) {
			q := url.Values{
				"clusterIds": {`["cluster-1","cluster-2","cluster-3","cluster-4"]`},
				"order":      {tc.order},
			}
			req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources?"+q.Encode(), nil)
			rec := httptest.NewRecorder()
			h.GetMeshSyncResources(rec, req, nil, nil, provider)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body=%q)", rec.Code, rec.Body.String())
			}

			var resp models.MeshSyncResourcesAPIResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal response: %v", err)
			}
			clusters := make([]string, 0, len(resp.Resources))
			for _, r := range resp.Resources {
				clusters = append(clusters, r.ClusterID)
			}
			if got := strings.Join(clusters, ","); got != tc.want {
				t.Errorf("clusters = %s, want %s", got, tc.want)
			}
		})
	}
}

// TestMeshSyncResources_OrderInputSanitization verifies that allowed sorting columns
// are safely translated to snake_case while invalid columns and injection attempts are rejected.
func TestMeshSyncResources_OrderInputSanitization(t *testing.T) {
	validColumns := []string{"creation_timestamp", "name", "kind", "model", "api_version", "namespace", "cluster_id", "pattern_resource", "type"}

	tests := []struct {
		input    string
		expected string
	}{
		{"name desc", "name desc"},
		{"name asc", "name asc"},
		{"creationTimestamp desc", "creation_timestamp desc"},
		{"apiVersion asc", "api_version asc"},
		{"kind desc", "kind desc"},
		{"model asc", "model asc"},
		{"namespace desc", "namespace desc"},
		{"invalidColumn asc", ""},
		{"name; DROP TABLE kubernetes_resources; -- desc", ""},
		{"", ""},
		{"singleword", ""},
		{"three words here", ""},
	}

	for _, tc := range tests {
		got := models.SanitizeOrderInput(tc.input, validColumns)
		if got != tc.expected {
			t.Errorf("SanitizeOrderInput(%q) = %q, want %q", tc.input, got, tc.expected)
		}
	}
}

// TestDeleteMeshSyncResource_RemovesChildRows verifies that deleting a resource
// through the API also removes the rows that share its id: object meta, spec,
// status, labels and annotations. Before the fix only the parent row was
// deleted, and the orphaned labels reattached to the resource when MeshSync
// discovered it again under the same deterministic id.
func TestDeleteMeshSyncResource_RemovesChildRows(t *testing.T) {
	for _, tc := range []struct {
		name         string
		parentExists bool
		wantStatus   int
	}{
		{name: "existing resource", parentExists: true, wantStatus: http.StatusOK},
		{name: "orphaned child rows", wantStatus: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, provider, db := newMeshSyncTestFixture(t)

			resID := base64.StdEncoding.EncodeToString([]byte("test-cluster.Pod.v1.default.web"))
			rows := []interface{}{
				&model.KubernetesResourceObjectMeta{ID: resID, Name: "web", UID: resID},
				&model.KubernetesResourceSpec{ID: resID, Attribute: `{"containers":[]}`},
				&model.KubernetesResourceStatus{ID: resID, Attribute: `{"phase":"Running"}`},
				&model.KubernetesKeyValue{ID: resID, UniqueID: resID + "-label", Kind: model.KindLabel, Key: "app", Value: "web"},
				&model.KubernetesKeyValue{ID: resID, UniqueID: resID + "-annotation", Kind: model.KindAnnotation, Key: "owner", Value: "team-a"},
			}
			for _, row := range rows {
				if err := db.Create(row).Error; err != nil {
					t.Fatalf("failed to seed %T: %v", row, err)
				}
			}
			if tc.parentExists {
				if err := db.Table("kubernetes_resources").Create(&model.KubernetesResource{ID: resID, ClusterID: "test-cluster"}).Error; err != nil {
					t.Fatalf("failed to seed resource: %v", err)
				}
			}

			req := httptest.NewRequest(http.MethodDelete, "/api/system/meshsync/resources/"+resID, nil)
			req = mux.SetURLVars(req, map[string]string{"id": resID})
			rec := httptest.NewRecorder()

			h.DeleteMeshSyncResource(rec, req, nil, nil, provider)

			if rec.Code != tc.wantStatus {
				t.Fatalf("DELETE status = %d, want %d (body=%q)", rec.Code, tc.wantStatus, rec.Body.String())
			}

			for table, orphanedRows := range map[any]int64{
				&model.KubernetesResource{}:           0,
				&model.KubernetesResourceObjectMeta{}: 1,
				&model.KubernetesResourceSpec{}:       1,
				&model.KubernetesResourceStatus{}:     1,
				&model.KubernetesKeyValue{}:           2,
			} {
				var count int64
				if err := db.Model(table).Where("id = ?", resID).Count(&count).Error; err != nil {
					t.Fatalf("counting %T rows: %v", table, err)
				}
				want := orphanedRows
				if tc.parentExists {
					want = 0
				}
				if count != want {
					t.Errorf("%T rows after DELETE = %d, want %d", table, count, want)
				}
			}
		})
	}
}

func TestMeshSyncClusterIDsFromQuery(t *testing.T) {
	tests := []struct {
		name    string
		query   string
		want    []string
		wantErr bool
	}{
		{
			name:  "given repeated clusterId when parsed then every value is returned",
			query: "clusterId=c1&clusterId=c2",
			want:  []string{"c1", "c2"},
		},
		{
			name:  "given legacy JSON clusterIds when parsed then every value is returned",
			query: "clusterIds=" + url.QueryEscape(`["c1","c2"]`),
			want:  []string{"c1", "c2"},
		},
		{
			name:  "given both forms when parsed then values are merged",
			query: "clusterId=c1&clusterIds=" + url.QueryEscape(`["c3"]`),
			want:  []string{"c1", "c3"},
		},
		{
			name:  "given an empty clusterId value when parsed then it is skipped",
			query: "clusterId=&clusterId=c2",
			want:  []string{"c2"},
		},
		{
			name:  "given no cluster parameter when parsed then the result is empty, not nil",
			query: "",
			want:  []string{},
		},
		{
			name:    "given malformed legacy clusterIds when parsed then an error is returned",
			query:   "clusterIds=not-json",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			values, err := url.ParseQuery(tt.query)
			if err != nil {
				t.Fatalf("parsing test query %q: %v", tt.query, err)
			}

			got, err := meshSyncClusterIDsFromQuery(values)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got == nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("expected %#v, got %#v", tt.want, got)
			}
		})
	}
}

// seedMeshSyncResources stores the given resources in the fixture's database.
func seedMeshSyncResources(t *testing.T, db database.Handler, resources ...*model.KubernetesResource) {
	t.Helper()
	for _, resource := range resources {
		if err := db.Create(resource).Error; err != nil {
			t.Fatalf("failed to seed resource %s: %v", resource.ID, err)
		}
	}
}

func newMeshSyncTestResource(id, clusterID string, keyValues ...*model.KubernetesKeyValue) *model.KubernetesResource {
	meta := &model.KubernetesResourceObjectMeta{
		ID:        id,
		Name:      id,
		Namespace: "default",
		UID:       id,
		ClusterID: clusterID,
	}
	for _, kv := range keyValues {
		kv.ID = id
		kv.UniqueID = id + "/" + kv.Kind + "/" + kv.Key
		if kv.Kind == model.KindAnnotation {
			meta.Annotations = append(meta.Annotations, kv)
		} else {
			meta.Labels = append(meta.Labels, kv)
		}
	}
	return &model.KubernetesResource{
		ID:                     id,
		APIVersion:             "v1",
		Kind:                   "Pod",
		Model:                  "kubernetes",
		ClusterID:              clusterID,
		KubernetesResourceMeta: meta,
	}
}

func TestGetMeshSyncResourcesScopesByCluster(t *testing.T) {
	handler, provider, db := newMeshSyncTestFixture(t)
	seedMeshSyncResources(t, db,
		newMeshSyncTestResource("r1", "c1"),
		newMeshSyncTestResource("r2", "c2"),
		newMeshSyncTestResource("r3", "c3"),
	)

	tests := []struct {
		name           string
		query          string
		expectedStatus int
		expectedIDs    []string
	}{
		{
			name:           "given repeated clusterId when listing then only those clusters are returned",
			query:          "clusterId=c1&clusterId=c2",
			expectedStatus: http.StatusOK,
			expectedIDs:    []string{"r1", "r2"},
		},
		{
			name:           "given legacy JSON clusterIds when listing then those clusters are still returned",
			query:          "clusterIds=" + url.QueryEscape(`["c3"]`),
			expectedStatus: http.StatusOK,
			expectedIDs:    []string{"r3"},
		},
		{
			name:           "given both forms when listing then the union is returned",
			query:          "clusterId=c1&clusterIds=" + url.QueryEscape(`["c3"]`),
			expectedStatus: http.StatusOK,
			expectedIDs:    []string{"r1", "r3"},
		},
		{
			name:           "given no cluster parameter when listing then no resources are returned",
			query:          "",
			expectedStatus: http.StatusOK,
			expectedIDs:    []string{},
		},
		{
			name:           "given malformed legacy clusterIds when listing then status 400",
			query:          "clusterIds=not-json",
			expectedStatus: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources?"+tt.query, nil)
			rw := httptest.NewRecorder()

			handler.GetMeshSyncResources(rw, req, nil, nil, provider)

			if rw.Code != tt.expectedStatus {
				t.Fatalf("expected status %d, got %d: %s", tt.expectedStatus, rw.Code, rw.Body.String())
			}
			if tt.expectedStatus != http.StatusOK {
				return
			}

			// meshsync's create hook rewrites the resource id into a derived key,
			// so identify the seeded resources by metadata.name instead.
			var response struct {
				TotalCount int64 `json:"totalCount"`
				Resources  []struct {
					Metadata struct {
						Name string `json:"name"`
					} `json:"metadata"`
				} `json:"resources"`
			}
			if err := json.NewDecoder(rw.Body).Decode(&response); err != nil {
				t.Fatalf("failed to decode response: %v", err)
			}

			gotIDs := make([]string, 0, len(response.Resources))
			for _, resource := range response.Resources {
				gotIDs = append(gotIDs, resource.Metadata.Name)
			}
			sort.Strings(gotIDs)

			if !reflect.DeepEqual(gotIDs, tt.expectedIDs) {
				t.Fatalf("expected resources %v, got %v", tt.expectedIDs, gotIDs)
			}
			if response.TotalCount != int64(len(tt.expectedIDs)) {
				t.Fatalf("expected totalCount %d, got %d", len(tt.expectedIDs), response.TotalCount)
			}
		})
	}
}

// The summary's labels are the distinct key/value pairs in scope, and that is
// all the query selects. Pin the wire shape to exactly {key, value}: the
// meshsync KubernetesKeyValue it used to be encoded as sent always-empty
// id/unique_id/kind fields and dropped `value` for empty-valued labels such as
// node-role.kubernetes.io/control-plane, which every control-plane node carries.
func TestGetMeshSyncResourcesSummaryLabelsAreKeyValuePairs(t *testing.T) {
	handler, provider, db := newMeshSyncTestFixture(t)
	seedMeshSyncResources(t, db,
		newMeshSyncTestResource("r1", "c1",
			&model.KubernetesKeyValue{Kind: model.KindLabel, Key: "app", Value: "nginx"},
			&model.KubernetesKeyValue{Kind: model.KindLabel, Key: "node-role.kubernetes.io/control-plane", Value: ""},
			&model.KubernetesKeyValue{Kind: model.KindAnnotation, Key: "note", Value: "not-a-label"},
		),
		newMeshSyncTestResource("r2", "c2",
			&model.KubernetesKeyValue{Kind: model.KindLabel, Key: "other-cluster", Value: "yes"},
		),
	)

	req := httptest.NewRequest(http.MethodGet, "/api/system/meshsync/resources/summary?clusterId=c1", nil)
	rw := httptest.NewRecorder()

	handler.GetMeshSyncResourcesSummary(rw, req, nil, nil, provider)

	if rw.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", rw.Code, rw.Body.String())
	}

	var response struct {
		Labels []map[string]any `json:"labels"`
	}
	if err := json.NewDecoder(rw.Body).Decode(&response); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	got := map[string]any{}
	for _, label := range response.Labels {
		keys := make([]string, 0, len(label))
		for k := range label {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if !reflect.DeepEqual(keys, []string{"key", "value"}) {
			t.Fatalf("expected each label to carry exactly key and value, got %v", label)
		}
		got[label["key"].(string)] = label["value"]
	}

	want := map[string]any{
		"app":                                   "nginx",
		"node-role.kubernetes.io/control-plane": "",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected labels %v, got %v", want, got)
	}
}
