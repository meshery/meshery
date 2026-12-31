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

type failingReadCloser struct {
	err error
}

func (f failingReadCloser) Read(_ []byte) (int, error) {
	return 0, f.err
}

func (f failingReadCloser) Close() error {
	return nil
}

func assertMeshkitErrorBody(t *testing.T, rr *httptest.ResponseRecorder, expectedCode string) {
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
	if body.Error == "" && len(body.LongDesc) == 0 {
		t.Fatalf("expected non-empty error description in body: %s", rr.Body.String())
	}
}

func TestEnvironmentHandlers_BoundedRequestBody(t *testing.T) {
	h := &Handler{}
	provider := &models.DefaultLocalProvider{}
	envID := uuid.Must(uuid.NewV4()).String()

	oversized := bytes.Repeat([]byte("a"), maxEnvironmentPayloadSize+1)
	exactLimit := bytes.Repeat([]byte("a"), maxEnvironmentPayloadSize)
	readErr := errors.New("read failed")

	t.Run("SaveEnvironment accepts payload at exact limit without 413", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/environments", bytes.NewReader(exactLimit))
		rr := httptest.NewRecorder()

		h.SaveEnvironment(rr, req, nil, nil, provider)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d (from json.Unmarshal after body read), got %d", http.StatusBadRequest, rr.Code)
		}
		assertMeshkitErrorBody(t, rr, models.ErrUnmarshalCode)
	})

	t.Run("SaveEnvironment rejects oversized payload with 413", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/environments", bytes.NewReader(oversized))
		rr := httptest.NewRecorder()

		h.SaveEnvironment(rr, req, nil, nil, provider)

		if rr.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected status %d, got %d", http.StatusRequestEntityTooLarge, rr.Code)
		}
		assertMeshkitErrorBody(t, rr, ErrRequestBodyCode)
	})

	t.Run("SaveEnvironment returns 400 on body read error", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/environments", failingReadCloser{err: readErr})
		rr := httptest.NewRecorder()

		h.SaveEnvironment(rr, req, nil, nil, provider)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
		}
		assertMeshkitErrorBody(t, rr, ErrRequestBodyCode)
	})

	t.Run("UpdateEnvironment accepts payload at exact limit without 413", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/api/environments/"+envID, bytes.NewReader(exactLimit))
		req = mux.SetURLVars(req, map[string]string{"id": envID})
		rr := httptest.NewRecorder()

		h.UpdateEnvironmentHandler(rr, req, nil, nil, provider)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d (from json.Unmarshal after body read), got %d", http.StatusBadRequest, rr.Code)
		}
		assertMeshkitErrorBody(t, rr, models.ErrUnmarshalCode)
	})

	t.Run("UpdateEnvironment rejects oversized payload with 413", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/api/environments/"+envID, bytes.NewReader(oversized))
		req = mux.SetURLVars(req, map[string]string{"id": envID})
		rr := httptest.NewRecorder()

		h.UpdateEnvironmentHandler(rr, req, nil, nil, provider)

		if rr.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected status %d, got %d", http.StatusRequestEntityTooLarge, rr.Code)
		}
		assertMeshkitErrorBody(t, rr, ErrRequestBodyCode)
	})

	t.Run("UpdateEnvironment returns 400 on body read error", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPut, "/api/environments/"+envID, failingReadCloser{err: readErr})
		req = mux.SetURLVars(req, map[string]string{"id": envID})
		rr := httptest.NewRecorder()

		h.UpdateEnvironmentHandler(rr, req, nil, nil, provider)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
		}
		assertMeshkitErrorBody(t, rr, ErrRequestBodyCode)
	})
}
