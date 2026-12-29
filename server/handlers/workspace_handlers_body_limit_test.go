// Package handlers contains HTTP handlers and tests for Meshery server.
package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/gorilla/mux"
	"github.com/meshery/meshery/server/models"
)

type workspaceFailingReadCloser struct {
	err error
}

func (f workspaceFailingReadCloser) Read(_ []byte) (int, error) {
	return 0, f.err
}

func (f workspaceFailingReadCloser) Close() error {
	return nil
}

func assertWorkspaceMeshkitErrorBody(t *testing.T, rr *httptest.ResponseRecorder, expectedCode string) {
	t.Helper()
	if ct := rr.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("expected JSON Content-Type, got %q", ct)
	}
	var body struct {
		Code     string   `json:"code"`
		Error    string   `json:"error"`
		LongDesc []string `json:"longDescription"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode MeshKit error body: %v (raw: %s)", err, rr.Body.String())
	}
	if body.Code != expectedCode {
		t.Fatalf("expected error code %q, got %q", expectedCode, body.Code)
	}
	if strings.TrimSpace(body.Error) == "" && len(body.LongDesc) == 0 {
		t.Fatalf("expected non-empty error description in body: %s", rr.Body.String())
	}
}

func TestWorkspaceHandlers_BoundedRequestBody(t *testing.T) {
	h := &Handler{}
	provider := &models.DefaultLocalProvider{}
	workspaceID := uuid.Must(uuid.NewV4()).String()

	oversized := bytes.Repeat([]byte("a"), maxWorkspacePayloadSize+1)
	exactLimit := bytes.Repeat([]byte("a"), maxWorkspacePayloadSize)
	readErr := errors.New("read failed")

	t.Run("SaveWorkspaceHandler accepts payload at exact limit without 413", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/workspaces", bytes.NewReader(exactLimit))
		rr := httptest.NewRecorder()

		h.SaveWorkspaceHandler(rr, req, nil, nil, provider)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d (from json.Unmarshal after body read), got %d", http.StatusBadRequest, rr.Code)
		}
		assertWorkspaceMeshkitErrorBody(t, rr, models.ErrUnmarshalCode)
	})

	t.Run("SaveWorkspaceHandler rejects oversized payload with 413", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/workspaces", bytes.NewReader(oversized))
		rr := httptest.NewRecorder()

		h.SaveWorkspaceHandler(rr, req, nil, nil, provider)

		if rr.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected status %d, got %d", http.StatusRequestEntityTooLarge, rr.Code)
		}
		assertWorkspaceMeshkitErrorBody(t, rr, ErrRequestBodyCode)
	})

	t.Run("SaveWorkspaceHandler returns 400 on body read error", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/workspaces", workspaceFailingReadCloser{err: readErr})
		rr := httptest.NewRecorder()

		h.SaveWorkspaceHandler(rr, req, nil, nil, provider)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
		}
		assertWorkspaceMeshkitErrorBody(t, rr, ErrRequestBodyCode)
	})

	t.Run("UpdateWorkspaceHandler accepts payload at exact limit without 413", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/api/workspaces/"+workspaceID, bytes.NewReader(exactLimit))
		req = mux.SetURLVars(req, map[string]string{"id": workspaceID})
		rr := httptest.NewRecorder()

		h.UpdateWorkspaceHandler(rr, req, nil, nil, provider)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d (from json.Unmarshal after body read), got %d", http.StatusBadRequest, rr.Code)
		}
		assertWorkspaceMeshkitErrorBody(t, rr, models.ErrUnmarshalCode)
	})

	t.Run("UpdateWorkspaceHandler rejects oversized payload with 413", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/api/workspaces/"+workspaceID, bytes.NewReader(oversized))
		req = mux.SetURLVars(req, map[string]string{"id": workspaceID})
		rr := httptest.NewRecorder()

		h.UpdateWorkspaceHandler(rr, req, nil, nil, provider)

		if rr.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected status %d, got %d", http.StatusRequestEntityTooLarge, rr.Code)
		}
		assertWorkspaceMeshkitErrorBody(t, rr, ErrRequestBodyCode)
	})

	t.Run("UpdateWorkspaceHandler returns 400 on body read error", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/api/workspaces/"+workspaceID, workspaceFailingReadCloser{err: readErr})
		req = mux.SetURLVars(req, map[string]string{"id": workspaceID})
		rr := httptest.NewRecorder()

		h.UpdateWorkspaceHandler(rr, req, nil, nil, provider)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
		}
		assertWorkspaceMeshkitErrorBody(t, rr, ErrRequestBodyCode)
	})
}
