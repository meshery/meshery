package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
	"github.com/meshery/schemas/models/core"
)

func TestHandlers_NilAndTypedNilProvider(t *testing.T) {
	connID := uuid.Must(uuid.NewV4())
	log, err := logger.New("typed-nil-provider-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	h := &Handler{log: log}

	var localNil *models.DefaultLocalProvider
	var remoteNil *models.RemoteProvider

	providerClasses := []struct {
		name     string
		provider models.Provider
	}{
		{name: "untyped nil", provider: nil},
		{name: "typed-nil DefaultLocalProvider", provider: localNil},
		{name: "typed-nil RemoteProvider", provider: remoteNil},
	}

	newReq := func(method, target string, body []byte, vars map[string]string) *http.Request {
		req := httptest.NewRequest(method, target, bytes.NewReader(body))
		if len(vars) > 0 {
			req = mux.SetURLVars(req, vars)
		}
		return req
	}

	idVars := map[string]string{"id": connID.String(), "connectionId": connID.String()}

	for _, tc := range providerClasses {
		t.Run(tc.name, func(t *testing.T) {
			cases := []struct {
				name     string
				req      *http.Request
				wantBody string
				wantMsg  string
				invoke   func(w http.ResponseWriter, req *http.Request, p models.Provider)
			}{
				{
					name:     "ProcessConnectionRegistration",
					req:      newReq(http.MethodPost, "/api/integrations/connections/register", nil, nil),
					wantBody: ErrNilProviderCode,
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.ProcessConnectionRegistration(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:     "SaveConnection",
					req:      newReq(http.MethodPost, "/api/integrations/connections", nil, nil),
					wantBody: ErrNilProviderCode,
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.SaveConnection(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:     "GetConnections",
					req:      newReq(http.MethodGet, "/api/integrations/connections", nil, nil),
					wantBody: ErrNilProviderCode,
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.GetConnections(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:     "GetConnectionsByKind",
					req:      newReq(http.MethodGet, "/api/integrations/connections/kubernetes", nil, map[string]string{"connectionKind": "kubernetes"}),
					wantBody: ErrNilProviderCode,
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.GetConnectionsByKind(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:     "GetConnectionByID",
					req:      newReq(http.MethodGet, "/api/integrations/connections/"+connID.String(), nil, idVars),
					wantBody: ErrNilProviderCode,
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.GetConnectionByID(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:     "UpdateConnectionById",
					req:      newReq(http.MethodPut, "/api/integrations/connections/"+connID.String(), nil, idVars),
					wantBody: ErrNilProviderCode,
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.UpdateConnectionById(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:     "DeleteConnection",
					req:      newReq(http.MethodDelete, "/api/integrations/connections/"+connID.String(), nil, idVars),
					wantBody: ErrNilProviderCode,
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.DeleteConnection(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:     "PerformConnectionAction/setMeshsyncMode",
					req:      newReq(http.MethodPost, "/api/integrations/connections/"+connID.String()+"/actions", []byte(`{"action":"setMeshsyncMode"}`), idVars),
					wantBody: ErrNilProviderCode,
					wantMsg:  "Provider not initialized",
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.PerformConnectionAction(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:     "PerformConnectionAction/flushMeshsync",
					req:      newReq(http.MethodPost, "/api/integrations/connections/"+connID.String()+"/actions", []byte(`{"action":"flushMeshsync"}`), idVars),
					wantBody: ErrNilProviderCode,
					wantMsg:  "Provider not initialized",
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.PerformConnectionAction(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:     "DesignFileImportHandler",
					req:      newReq(http.MethodPost, "/api/pattern/import", nil, nil),
					wantBody: ErrNilProviderCode,
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.DesignFileImportHandler(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:     "addK8SConfig",
					req:      newReq(http.MethodPost, "/api/system/kubernetes", nil, nil),
					wantBody: ErrNilProviderCode,
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.addK8SConfig(&models.User{}, nil, w, req, p)
					},
				},
				{
					name:     "GetContextsFromK8SConfig",
					req:      newReq(http.MethodPost, "/api/system/kubernetes/contexts", nil, nil),
					wantBody: ErrNilProviderCode,
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.GetContextsFromK8SConfig(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:     "KubernetesPingHandler",
					req:      newReq(http.MethodGet, "/api/system/kubernetes/ping", nil, nil),
					wantBody: ErrNilProviderCode,
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.KubernetesPingHandler(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:     "K8sRegistrationHandler",
					req:      newReq(http.MethodPost, "/api/system/kubernetes/register", nil, nil),
					wantBody: ErrNilProviderCode,
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.K8sRegistrationHandler(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:     "handlePatternPOST",
					req:      newReq(http.MethodPost, "/api/pattern", []byte(`{invalid-json`), nil),
					wantBody: ErrNilProviderCode,
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.handlePatternPOST(w, req, nil, &models.User{}, p)
					},
				},
			}

			for _, cc := range cases {
				t.Run(cc.name, func(t *testing.T) {
					rr := httptest.NewRecorder()
					cc.invoke(rr, cc.req, tc.provider)
					if rr.Code != http.StatusInternalServerError {
						t.Fatalf("expected status %d, got %d (body: %s)", http.StatusInternalServerError, rr.Code, rr.Body.String())
					}
					if !strings.Contains(rr.Body.String(), cc.wantBody) {
						t.Fatalf("expected body to contain %q, got %s", cc.wantBody, rr.Body.String())
					}
					if cc.wantMsg != "" && !strings.Contains(rr.Body.String(), cc.wantMsg) {
						t.Fatalf("expected body to contain %q, got %s", cc.wantMsg, rr.Body.String())
					}
				})
			}
		})
	}
}

func TestHandlers_TypedNilProviderPrecedence(t *testing.T) {
	h := &Handler{}
	var localNil *models.DefaultLocalProvider
	var remoteNil *models.RemoteProvider

	providerClasses := []struct {
		name     string
		provider models.Provider
	}{
		{name: "typed-nil DefaultLocalProvider", provider: localNil},
		{name: "typed-nil RemoteProvider", provider: remoteNil},
	}

	for _, tc := range providerClasses {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("ProcessConnectionRegistration nil user before provider", func(t *testing.T) {
				rr := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/integrations/connections/register", nil)
				h.ProcessConnectionRegistration(rr, req, nil, nil, tc.provider)
				if rr.Code != http.StatusUnauthorized {
					t.Fatalf("expected status %d, got %d (body: %s)", http.StatusUnauthorized, rr.Code, rr.Body.String())
				}
			})

			t.Run("DesignFileImportHandler nil user before provider", func(t *testing.T) {
				rr := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/pattern/import", nil)
				h.DesignFileImportHandler(rr, req, nil, nil, tc.provider)
				if rr.Code != http.StatusUnauthorized {
					t.Fatalf("expected status %d, got %d (body: %s)", http.StatusUnauthorized, rr.Code, rr.Body.String())
				}
			})

			t.Run("addK8SConfig nil user before provider", func(t *testing.T) {
				rr := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/system/kubernetes", nil)
				h.addK8SConfig(nil, nil, rr, req, tc.provider)
				if rr.Code != http.StatusUnauthorized {
					t.Fatalf("expected status %d, got %d (body: %s)", http.StatusUnauthorized, rr.Code, rr.Body.String())
				}
			})

			t.Run("handlePatternPOST nil user before provider", func(t *testing.T) {
				rr := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/pattern", nil)
				h.handlePatternPOST(rr, req, nil, nil, tc.provider)
				if rr.Code != http.StatusUnauthorized {
					t.Fatalf("expected status %d, got %d (body: %s)", http.StatusUnauthorized, rr.Code, rr.Body.String())
				}
			})

			t.Run("handlePatternPOST nil logger with typed-nil provider", func(t *testing.T) {
				rr := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/pattern", bytes.NewReader([]byte(`{invalid-json`)))
				h.handlePatternPOST(rr, req, nil, &models.User{}, tc.provider)
				if rr.Code != http.StatusInternalServerError {
					t.Fatalf("expected status %d, got %d (body: %s)", http.StatusInternalServerError, rr.Code, rr.Body.String())
				}
				if !strings.Contains(rr.Body.String(), ErrNilProviderCode) {
					t.Fatalf("expected body to contain %q, got %s", ErrNilProviderCode, rr.Body.String())
				}
			})
		})
	}
}

var typedNilPersistEventCalls atomic.Int64
var typedNilGetConnectionByIDCalls atomic.Int64
var typedNilCorrelatesConditionsCalls atomic.Int64

type typedNilPersistEventSpy struct {
	models.Provider
}

func (p *typedNilPersistEventSpy) PersistEvent(_ events.Event, _ string) (models.PersistedEvent, error) {
	typedNilPersistEventCalls.Add(1)
	return models.PersistedEvent{}, errors.New("PersistEvent must not be called on typed-nil provider")
}

func (p *typedNilPersistEventSpy) GetConnectionByID(_ string, _ core.Uuid) (*connections.Connection, int, error) {
	typedNilGetConnectionByIDCalls.Add(1)
	return nil, 0, errors.New("GetConnectionByID must not be called on typed-nil provider")
}

func (p *typedNilPersistEventSpy) CorrelatesConditions() bool {
	typedNilCorrelatesConditionsCalls.Add(1)
	return true
}

func snapshotEvent(t *testing.T, event *events.Event) []byte {
	t.Helper()
	data, err := json.Marshal(event)
	if err != nil {
		t.Fatalf("failed to marshal event snapshot: %v", err)
	}
	return data
}

func TestEventHelpers_NilAndTypedNilProvider(t *testing.T) {
	log, err := logger.New("typed-nil-event-helpers-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	h := &Handler{log: log}
	userID := uuid.Must(uuid.NewV4())
	systemID := uuid.Must(uuid.NewV4())
	eventBuilder := events.NewEvent().FromOwner(userID).FromSystem(systemID).WithCategory("pattern").WithAction("create")
	event := eventBuilder.WithSeverity(events.Error).WithDescription("test event").Build()
	event.Metadata = map[string]interface{}{
		"key":    "value",
		"nested": map[string]interface{}{"inner": "value"},
	}
	sampleErr := errors.New("boom")

	var localNil *models.DefaultLocalProvider
	var remoteNil *models.RemoteProvider
	var spyNil *typedNilPersistEventSpy

	providerClasses := []struct {
		name     string
		provider models.Provider
	}{
		{name: "untyped nil", provider: nil},
		{name: "typed-nil DefaultLocalProvider", provider: localNil},
		{name: "typed-nil RemoteProvider", provider: remoteNil},
		{name: "typed-nil PersistEvent spy", provider: spyNil},
	}

	for _, tc := range providerClasses {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("logErrorGettingUserToken", func(t *testing.T) {
				beforeCalls := typedNilPersistEventCalls.Load()
				rr := httptest.NewRecorder()
				h.logErrorGettingUserToken(rr, tc.provider, sampleErr, userID, eventBuilder)
				if rr.Code != http.StatusInternalServerError {
					t.Fatalf("expected status %d, got %d (body: %s)", http.StatusInternalServerError, rr.Code, rr.Body.String())
				}
				if !strings.Contains(rr.Body.String(), ErrRetrieveUserTokenCode) {
					t.Fatalf("expected body to contain %q, got %s", ErrRetrieveUserTokenCode, rr.Body.String())
				}
				if got := typedNilPersistEventCalls.Load(); got != beforeCalls {
					t.Fatalf("expected PersistEvent not to be called, got %d call(s)", got-beforeCalls)
				}
			})

			t.Run("logErrorParsingRequestBody", func(t *testing.T) {
				beforeCalls := typedNilPersistEventCalls.Load()
				rr := httptest.NewRecorder()
				h.logErrorParsingRequestBody(rr, tc.provider, sampleErr, userID, eventBuilder)
				if rr.Code != http.StatusBadRequest {
					t.Fatalf("expected status %d, got %d (body: %s)", http.StatusBadRequest, rr.Code, rr.Body.String())
				}
				if !strings.Contains(rr.Body.String(), ErrRequestBodyCode) {
					t.Fatalf("expected body to contain %q, got %s", ErrRequestBodyCode, rr.Body.String())
				}
				if got := typedNilPersistEventCalls.Load(); got != beforeCalls {
					t.Fatalf("expected PersistEvent not to be called, got %d call(s)", got-beforeCalls)
				}
			})

			t.Run("persistAndPublish", func(t *testing.T) {
				beforeCalls := typedNilPersistEventCalls.Load()
				before := snapshotEvent(t, event)
				h.persistAndPublish(tc.provider, "", userID, event)
				if got := typedNilPersistEventCalls.Load(); got != beforeCalls {
					t.Fatalf("expected PersistEvent not to be called, got %d call(s)", got-beforeCalls)
				}
				if after := snapshotEvent(t, event); !bytes.Equal(before, after) {
					t.Fatalf("expected event to remain unchanged, got %s (want %s)", after, before)
				}
			})

			t.Run("persistAndPublishEvent", func(t *testing.T) {
				beforeCalls := typedNilPersistEventCalls.Load()
				before := snapshotEvent(t, event)
				persistAndPublishEvent(log, tc.provider, "", nil, userID, event)
				if got := typedNilPersistEventCalls.Load(); got != beforeCalls {
					t.Fatalf("expected PersistEvent not to be called, got %d call(s)", got-beforeCalls)
				}
				if after := snapshotEvent(t, event); !bytes.Equal(before, after) {
					t.Fatalf("expected event to remain unchanged, got %s (want %s)", after, before)
				}
			})
		})
	}
}

func TestIssue26982_NilAndTypedNilProvider(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	log, err := logger.New("issue-26982-typed-nil-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	h := &Handler{log: log}
	hNilLog := &Handler{log: nil}

	var localNil *models.DefaultLocalProvider
	var remoteNil *models.RemoteProvider

	providerClasses := []struct {
		name     string
		provider models.Provider
	}{
		{name: "untyped nil", provider: nil},
		{name: "typed-nil DefaultLocalProvider", provider: localNil},
		{name: "typed-nil RemoteProvider", provider: remoteNil},
	}

	newCtxReq := func(method, target string, vars map[string]string) *http.Request {
		req := httptest.NewRequest(method, target, nil)
		req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "tok"))
		if len(vars) > 0 {
			req = mux.SetURLVars(req, vars)
		}
		return req
	}

	idVars := map[string]string{"id": id.String(), "contextID": id.String(), "credentialID": id.String()}

	for _, tc := range providerClasses {
		t.Run(tc.name, func(t *testing.T) {
			cases := []struct {
				name   string
				req    *http.Request
				invoke func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider)
			}{
				{
					name: "GetAllContexts",
					req:  newCtxReq(http.MethodGet, "/api/system/kubernetes/contexts", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.GetAllContexts(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "GetContext",
					req:  newCtxReq(http.MethodGet, "/api/system/kubernetes/contexts/"+id.String(), idVars),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.GetContext(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "DeleteContext",
					req:  newCtxReq(http.MethodDelete, "/api/system/kubernetes/contexts/"+id.String(), idVars),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.DeleteContext(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "SaveUserCredential",
					req:  newCtxReq(http.MethodPost, "/api/integrations/credentials", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.SaveUserCredential(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "GetUserCredentialByID",
					req:  newCtxReq(http.MethodGet, "/api/integrations/credentials/"+id.String(), idVars),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.GetUserCredentialByID(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "GetUserCredentials",
					req:  newCtxReq(http.MethodGet, "/api/integrations/credentials", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.GetUserCredentials(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "UpdateUserCredential",
					req:  newCtxReq(http.MethodPut, "/api/integrations/credentials", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.UpdateUserCredential(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "DeleteUserCredential",
					req:  newCtxReq(http.MethodDelete, "/api/integrations/credentials", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.DeleteUserCredential(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "GetEventTypes",
					req:  newCtxReq(http.MethodGet, "/api/v2/events/types", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.GetEventTypes(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "UpdateEventStatus",
					req:  newCtxReq(http.MethodPut, "/api/v2/events/"+id.String()+"/status", idVars),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.UpdateEventStatus(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "BulkUpdateEventStatus",
					req:  newCtxReq(http.MethodPut, "/api/v2/events/status", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.BulkUpdateEventStatus(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "MarkAllEventsRead",
					req:  newCtxReq(http.MethodPut, "/api/v2/events/mark-all-read", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.MarkAllEventsRead(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "BulkDeleteEvent",
					req:  newCtxReq(http.MethodDelete, "/api/v2/events", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.BulkDeleteEvent(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "DeleteEvent",
					req:  newCtxReq(http.MethodDelete, "/api/v2/events/"+id.String(), idVars),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.DeleteEvent(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "ClientEventHandler",
					req:  newCtxReq(http.MethodPost, "/api/v2/events", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.ClientEventHandler(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "InstallExtensionHandler",
					req:  newCtxReq(http.MethodPost, "/api/extensions/install", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.InstallExtensionHandler(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "RemoveExtensionHandler",
					req:  newCtxReq(http.MethodDelete, "/api/extensions/remove", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.RemoveExtensionHandler(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "EvaluateRelationshipPolicy",
					req:  newCtxReq(http.MethodPost, "/api/meshmodels/relationships/evaluate", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.EvaluateRelationshipPolicy(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "GetMesheryPatternsHandler",
					req:  newCtxReq(http.MethodGet, "/api/pattern", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.GetMesheryPatternsHandler(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "GetCatalogMesheryPatternsHandler",
					req:  newCtxReq(http.MethodGet, "/api/pattern/catalog", nil),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.GetCatalogMesheryPatternsHandler(w, req, nil, &models.User{}, p)
					},
				},
				{
					name: "DeleteMesheryPatternHandler",
					req:  newCtxReq(http.MethodDelete, "/api/pattern/"+id.String(), idVars),
					invoke: func(handler *Handler, w http.ResponseWriter, req *http.Request, p models.Provider) {
						handler.DeleteMesheryPatternHandler(w, req, nil, &models.User{}, p)
					},
				},
			}

			for _, c := range cases {
				t.Run(c.name, func(t *testing.T) {
					rr := httptest.NewRecorder()
					c.invoke(h, rr, c.req, tc.provider)
					if rr.Code != http.StatusInternalServerError {
						t.Fatalf("expected status %d, got %d (body: %s)", http.StatusInternalServerError, rr.Code, rr.Body.String())
					}
					if !strings.Contains(rr.Body.String(), ErrNilProviderCode) {
						t.Fatalf("expected body to contain %q, got %s", ErrNilProviderCode, rr.Body.String())
					}
				})
			}

			t.Run("nil logger GetAllContexts", func(t *testing.T) {
				rr := httptest.NewRecorder()
				hNilLog.GetAllContexts(rr, newCtxReq(http.MethodGet, "/api/system/kubernetes/contexts", nil), nil, &models.User{}, tc.provider)
				if rr.Code != http.StatusInternalServerError {
					t.Fatalf("expected status %d, got %d", http.StatusInternalServerError, rr.Code)
				}
				if !strings.Contains(rr.Body.String(), ErrNilProviderCode) {
					t.Fatalf("expected body to contain %q, got %s", ErrNilProviderCode, rr.Body.String())
				}
			})

		})
	}
}

func TestIssue26982_MiddlewareOutcome_NilAndTypedNilProvider(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	log, err := logger.New("issue-26982-middleware-typed-nil-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	h := &Handler{log: log}

	var localNil *models.DefaultLocalProvider
	var remoteNil *models.RemoteProvider
	var spyNil *typedNilPersistEventSpy

	providerClasses := []struct {
		name     string
		provider models.Provider
	}{
		{name: "untyped nil", provider: nil},
		{name: "typed-nil DefaultLocalProvider", provider: localNil},
		{name: "typed-nil RemoteProvider", provider: remoteNil},
		{name: "typed-nil spy", provider: spyNil},
	}

	key := models.ConditionKey("k8s-connection", id.String(), "unreachable")
	resolutionEvent := events.NewEvent().
		WithSeverity(events.Success).
		Resolves(key, time.Now()).
		ActedUpon(id).
		WithMetadata(map[string]interface{}{"currentStatus": "connected"}).
		Build()
	recurrenceEvent := events.NewEvent().
		WithSeverity(events.Error).
		WithCorrelationKey(key).
		Build()

	for _, tc := range providerClasses {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("reportBackgroundDiscovery resolution", func(t *testing.T) {
				beforeGet := typedNilGetConnectionByIDCalls.Load()
				beforeCorr := typedNilCorrelatesConditionsCalls.Load()
				beforePersist := typedNilPersistEventCalls.Load()
				before := snapshotEvent(t, resolutionEvent)
				h.reportBackgroundDiscovery(tc.provider, "tok", id, resolutionEvent, nil)
				if got := typedNilGetConnectionByIDCalls.Load(); got != beforeGet {
					t.Fatalf("expected GetConnectionByID not to be called, got %d call(s)", got-beforeGet)
				}
				if got := typedNilCorrelatesConditionsCalls.Load(); got != beforeCorr {
					t.Fatalf("expected CorrelatesConditions not to be called, got %d call(s)", got-beforeCorr)
				}
				if got := typedNilPersistEventCalls.Load(); got != beforePersist {
					t.Fatalf("expected PersistEvent not to be called, got %d call(s)", got-beforePersist)
				}
				if after := snapshotEvent(t, resolutionEvent); !bytes.Equal(before, after) {
					t.Fatalf("expected event to remain unchanged, got %s (want %s)", after, before)
				}
			})

			t.Run("reportBackgroundDiscovery recurrence", func(t *testing.T) {
				beforeGet := typedNilGetConnectionByIDCalls.Load()
				beforeCorr := typedNilCorrelatesConditionsCalls.Load()
				beforePersist := typedNilPersistEventCalls.Load()
				before := snapshotEvent(t, recurrenceEvent)
				h.reportBackgroundDiscovery(tc.provider, "tok", id, recurrenceEvent, nil)
				if got := typedNilGetConnectionByIDCalls.Load(); got != beforeGet {
					t.Fatalf("expected GetConnectionByID not to be called, got %d call(s)", got-beforeGet)
				}
				if got := typedNilCorrelatesConditionsCalls.Load(); got != beforeCorr {
					t.Fatalf("expected CorrelatesConditions not to be called, got %d call(s)", got-beforeCorr)
				}
				if got := typedNilPersistEventCalls.Load(); got != beforePersist {
					t.Fatalf("expected PersistEvent not to be called, got %d call(s)", got-beforePersist)
				}
				if after := snapshotEvent(t, recurrenceEvent); !bytes.Equal(before, after) {
					t.Fatalf("expected event to remain unchanged, got %s (want %s)", after, before)
				}
			})

			t.Run("reportMachineOutcome recurrence", func(t *testing.T) {
				beforeGet := typedNilGetConnectionByIDCalls.Load()
				beforeCorr := typedNilCorrelatesConditionsCalls.Load()
				beforePersist := typedNilPersistEventCalls.Load()
				before := snapshotEvent(t, recurrenceEvent)
				h.reportMachineOutcome(tc.provider, "tok", id, recurrenceEvent, nil)
				if got := typedNilGetConnectionByIDCalls.Load(); got != beforeGet {
					t.Fatalf("expected GetConnectionByID not to be called, got %d call(s)", got-beforeGet)
				}
				if got := typedNilCorrelatesConditionsCalls.Load(); got != beforeCorr {
					t.Fatalf("expected CorrelatesConditions not to be called, got %d call(s)", got-beforeCorr)
				}
				if got := typedNilPersistEventCalls.Load(); got != beforePersist {
					t.Fatalf("expected PersistEvent not to be called, got %d call(s)", got-beforePersist)
				}
				if after := snapshotEvent(t, recurrenceEvent); !bytes.Equal(before, after) {
					t.Fatalf("expected event to remain unchanged, got %s (want %s)", after, before)
				}
			})
		})
	}
}

func TestIssue26982_PNamedNilAndTypedNilProvider(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	log, err := logger.New("issue-26982-p-named-typed-nil-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	h := &Handler{log: log}

	var localNil *models.DefaultLocalProvider
	var remoteNil *models.RemoteProvider

	providerClasses := []struct {
		name     string
		provider models.Provider
	}{
		{name: "untyped nil", provider: nil},
		{name: "typed-nil DefaultLocalProvider", provider: localNil},
		{name: "typed-nil RemoteProvider", provider: remoteNil},
	}

	newReq := func(method, target string, vars map[string]string) *http.Request {
		req := httptest.NewRequest(method, target, nil)
		if len(vars) > 0 {
			req = mux.SetURLVars(req, vars)
		}
		return req
	}

	idVars := map[string]string{"id": id.String()}

	for _, tc := range providerClasses {
		t.Run(tc.name, func(t *testing.T) {
			cases := []struct {
				name   string
				req    *http.Request
				invoke func(w http.ResponseWriter, req *http.Request, p models.Provider)
			}{
				{
					name: "FetchResultsHandler",
					req:  newReq(http.MethodGet, "/api/perf/profile/result", nil),
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.FetchResultsHandler(w, req, nil, nil, p)
					},
				},
				{
					name: "FetchAllResultsHandler",
					req:  newReq(http.MethodGet, "/api/perf/profile/results", nil),
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.FetchAllResultsHandler(w, req, nil, nil, p)
					},
				},
				{
					name: "GetResultHandler",
					req:  newReq(http.MethodGet, "/api/perf/profile/result/"+id.String(), idVars),
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.GetResultHandler(w, req, nil, nil, p)
					},
				},
				{
					name: "FetchSmiResultsHandler",
					req:  newReq(http.MethodGet, "/api/perf/smi/results", nil),
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.FetchSmiResultsHandler(w, req, nil, nil, p)
					},
				},
				{
					name: "FetchSingleSmiResultHandler",
					req:  newReq(http.MethodGet, "/api/perf/service-mesh-interface/result/"+id.String(), idVars),
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.FetchSingleSmiResultHandler(w, req, nil, nil, p)
					},
				},
			}

			for _, c := range cases {
				t.Run(c.name, func(t *testing.T) {
					rr := httptest.NewRecorder()
					c.invoke(rr, c.req, tc.provider)
					if rr.Code != http.StatusInternalServerError {
						t.Fatalf("expected status %d, got %d (body: %s)", http.StatusInternalServerError, rr.Code, rr.Body.String())
					}
					if !strings.Contains(rr.Body.String(), ErrNilProviderCode) {
						t.Fatalf("expected body to contain %q, got %s", ErrNilProviderCode, rr.Body.String())
					}
					if !strings.Contains(rr.Body.String(), "Provider not initialized") {
						t.Fatalf("expected body to contain %q, got %s", "Provider not initialized", rr.Body.String())
					}
				})
			}

			t.Run("LogoutHandler", func(t *testing.T) {
				rr := httptest.NewRecorder()
				req := newReq(http.MethodGet, "/user/logout", nil)
				h.LogoutHandler(rr, req, &models.User{ID: id}, tc.provider)
				if rr.Code != http.StatusFound {
					t.Fatalf("expected status %d, got %d", http.StatusFound, rr.Code)
				}
				if got := rr.Header().Get("Location"); got != "/provider" {
					t.Fatalf("expected redirect location %q, got %q", "/provider", got)
				}
			})
		})
	}
}

func TestIssue26982_K8sFSMMiddleware_NilAndTypedNilProvider(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	serverID := id
	log, err := logger.New("issue-26982-k8s-fsm-typed-nil-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	h := &Handler{log: log}
	user := &models.User{ID: id}
	ctx := context.WithValue(context.Background(), models.AllKubeClusterKey, []*models.K8sContext{
		{
			ID:                 id.String(),
			ConnectionID:       id.String(),
			KubernetesServerID: &serverID,
		},
	})

	var localNil *models.DefaultLocalProvider
	var remoteNil *models.RemoteProvider

	providerClasses := []struct {
		name     string
		provider models.Provider
	}{
		{name: "untyped nil", provider: nil},
		{name: "typed-nil DefaultLocalProvider", provider: localNil},
		{name: "typed-nil RemoteProvider", provider: remoteNil},
	}

	for _, tc := range providerClasses {
		t.Run(tc.name, func(t *testing.T) {
			beforePersist := typedNilPersistEventCalls.Load()
			K8sFSMMiddleware(ctx, h, tc.provider, user)
			if got := typedNilPersistEventCalls.Load(); got != beforePersist {
				t.Fatalf("expected PersistEvent not to be called on early return, got %d call(s)", got-beforePersist)
			}
		})
	}
}
