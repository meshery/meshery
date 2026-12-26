package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/models/events"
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
					wantBody: "provider not initialized",
					invoke: func(w http.ResponseWriter, req *http.Request, p models.Provider) {
						h.PerformConnectionAction(w, req, nil, &models.User{}, p)
					},
				},
				{
					name:     "PerformConnectionAction/flushMeshsync",
					req:      newReq(http.MethodPost, "/api/integrations/connections/"+connID.String()+"/actions", []byte(`{"action":"flushMeshsync"}`), idVars),
					wantBody: "provider not initialized",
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

type typedNilPersistEventSpy struct {
	models.Provider
}

func (p *typedNilPersistEventSpy) PersistEvent(_ events.Event, _ string) (models.PersistedEvent, error) {
	typedNilPersistEventCalls.Add(1)
	return models.PersistedEvent{}, errors.New("PersistEvent must not be called on typed-nil provider")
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
