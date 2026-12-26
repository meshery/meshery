package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCredentialsContextsEventsHandlers_TypedNilProvider(t *testing.T) {
	h := &Handler{log: newTestLogger(t)}
	user := &models.User{ID: uuid.Must(uuid.NewV4())}
	const notInitialized = "provider not initialized"

	providers := map[string]models.Provider{
		"DefaultLocalProvider": (*models.DefaultLocalProvider)(nil),
		"RemoteProvider":       (*models.RemoteProvider)(nil),
		"nil":                  nil,
	}
	handlers := []struct {
		name     string
		invoke   func(http.ResponseWriter, *http.Request, *models.Preference, *models.User, models.Provider)
		wantBody string
	}{
		{"SaveUserCredential", h.SaveUserCredential, ErrNilProviderCode},
		{"GetUserCredentialByID", h.GetUserCredentialByID, ErrNilProviderCode},
		{"GetUserCredentials", h.GetUserCredentials, ErrNilProviderCode},
		{"UpdateUserCredential", h.UpdateUserCredential, ErrNilProviderCode},
		{"DeleteUserCredential", h.DeleteUserCredential, ErrNilProviderCode},
		{"GetAllContexts", h.GetAllContexts, ErrGetK8sContextsCode},
		{"GetContext", h.GetContext, ErrGetK8sContextsCode},
		{"DeleteContext", h.DeleteContext, ErrGetK8sContextsCode},
		{"GetEventTypes", h.GetEventTypes, notInitialized},
		{"UpdateEventStatus", h.UpdateEventStatus, notInitialized},
		{"BulkUpdateEventStatus", h.BulkUpdateEventStatus, notInitialized},
		{"MarkAllEventsRead", h.MarkAllEventsRead, ErrMarkAllReadCode},
		{"BulkDeleteEvent", h.BulkDeleteEvent, notInitialized},
		{"DeleteEvent", h.DeleteEvent, notInitialized},
		{"ClientEventHandler", h.ClientEventHandler, notInitialized},
	}

	for providerName, provider := range providers {
		for _, tc := range handlers {
			t.Run(providerName+"/"+tc.name, func(t *testing.T) {
				id := uuid.Must(uuid.NewV4()).String()
				req := httptest.NewRequest(http.MethodPost, "/", nil)
				req = mux.SetURLVars(req, map[string]string{"id": id, "credentialID": id})
				req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "token"))
				rec := httptest.NewRecorder()

				require.NotPanics(t, func() { tc.invoke(rec, req, nil, user, provider) })

				assert.Equal(t, http.StatusInternalServerError, rec.Code)
				assert.Contains(t, rec.Body.String(), tc.wantBody)
			})
		}
	}
}
