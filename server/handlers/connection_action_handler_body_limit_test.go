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
	"github.com/meshery/meshkit/logger"
)

type connActionFailingReadCloser struct {
	err error
}

func (f connActionFailingReadCloser) Read(_ []byte) (int, error) {
	return 0, f.err
}

func (f connActionFailingReadCloser) Close() error {
	return nil
}

func assertConnActionMeshkitErrorBody(t *testing.T, rr *httptest.ResponseRecorder, expectedCode string) {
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

func TestHandleConnectionAction_BoundedRequestBody(t *testing.T) {
	log, err := logger.New("connection-action-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	h := &Handler{log: log}
	provider := &models.DefaultLocalProvider{}
	connID := uuid.Must(uuid.NewV4()).String()

	oversized := bytes.Repeat([]byte("a"), maxConnectionActionPayloadSize+1)
	exactInvalidJSON := bytes.Repeat([]byte("a"), maxConnectionActionPayloadSize)

	// Valid JSON padded with spaces to exactly maxConnectionActionPayloadSize bytes.
	prefix := `{"action":"unknown_test_action"`
	suffix := `}`
	padLen := maxConnectionActionPayloadSize - len(prefix) - len(suffix)
	exactValidJSON := append(append([]byte(prefix), bytes.Repeat([]byte(" "), padLen)...), []byte(suffix)...)

	readErr := errors.New("read failed")

	newReq := func(bodyBytes []byte, bodyReader *connActionFailingReadCloser) *http.Request {
		var req *http.Request
		if bodyReader != nil {
			req = httptest.NewRequest(http.MethodPost, "/api/integrations/connections/"+connID+"/action", bodyReader)
		} else {
			req = httptest.NewRequest(http.MethodPost, "/api/integrations/connections/"+connID+"/action", bytes.NewReader(bodyBytes))
		}
		return mux.SetURLVars(req, map[string]string{"connectionId": connID})
	}

	t.Run("accepts valid JSON at exact limit and reaches action dispatch", func(t *testing.T) {
		req := newReq(exactValidJSON, nil)
		rr := httptest.NewRecorder()

		h.PerformConnectionAction(rr, req, nil, nil, provider)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d (unsupported action after full JSON decode), got %d", http.StatusBadRequest, rr.Code)
		}
		if !strings.Contains(rr.Body.String(), "unsupported connection action") {
			t.Fatalf("expected unsupported connection action message, got: %s", rr.Body.String())
		}
	})

	t.Run("accepts invalid JSON at exact limit and fails in json.Unmarshal", func(t *testing.T) {
		req := newReq(exactInvalidJSON, nil)
		rr := httptest.NewRecorder()

		h.PerformConnectionAction(rr, req, nil, nil, provider)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
		}
		assertConnActionMeshkitErrorBody(t, rr, models.ErrUnmarshalCode)
	})

	t.Run("rejects oversized payload with 413", func(t *testing.T) {
		req := newReq(oversized, nil)
		rr := httptest.NewRecorder()

		h.PerformConnectionAction(rr, req, nil, nil, provider)

		if rr.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected status %d, got %d", http.StatusRequestEntityTooLarge, rr.Code)
		}
		assertConnActionMeshkitErrorBody(t, rr, ErrRequestBodyCode)
	})

	t.Run("returns 400 on body read error", func(t *testing.T) {
		req := newReq(nil, &connActionFailingReadCloser{err: readErr})
		rr := httptest.NewRecorder()

		h.PerformConnectionAction(rr, req, nil, nil, provider)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
		}
		assertConnActionMeshkitErrorBody(t, rr, ErrRequestBodyCode)
	})
}
