// Package handlers contains HTTP handlers and unit tests for Meshery server.
package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
)

type designEngineFailingReadCloser struct {
	err error
}

func (f designEngineFailingReadCloser) Read(_ []byte) (int, error) {
	return 0, f.err
}

func (f designEngineFailingReadCloser) Close() error {
	return nil
}

func assertDesignEngineMeshkitErrorBody(t *testing.T, rr *httptest.ResponseRecorder, expectedCode string) {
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

func TestDesignEngineHandler_BoundedRequestBody(t *testing.T) {
	log, err := logger.New("design-engine-test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create logger: %v", err)
	}
	h := &Handler{log: log}
	user := &models.User{}
	provider := &models.DefaultLocalProvider{}

	oversized := bytes.Repeat([]byte("a"), maxDesignEnginePayloadSize+1)
	exactLimit := bytes.Repeat([]byte("a"), maxDesignEnginePayloadSize)
	readErr := errors.New("read failed")

	newReq := func(bodyBytes []byte, bodyReader *designEngineFailingReadCloser) *http.Request {
		var req *http.Request
		if bodyReader != nil {
			req = httptest.NewRequest(http.MethodPost, "/api/pattern/deploy", bodyReader)
		} else {
			req = httptest.NewRequest(http.MethodPost, "/api/pattern/deploy", bytes.NewReader(bodyBytes))
		}
		return req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "test-token"))
	}

	t.Run("accepts payload at exact limit without 413", func(t *testing.T) {
		req := newReq(exactLimit, nil)
		rr := httptest.NewRecorder()

		h.PatternFileHandler(rr, req, nil, user, provider)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d (from json.Unmarshal after body read), got %d", http.StatusBadRequest, rr.Code)
		}
		assertDesignEngineMeshkitErrorBody(t, rr, ErrDecodingCode)
	})

	t.Run("rejects oversized payload with 413", func(t *testing.T) {
		req := newReq(oversized, nil)
		rr := httptest.NewRecorder()

		h.PatternFileHandler(rr, req, nil, user, provider)

		if rr.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected status %d, got %d", http.StatusRequestEntityTooLarge, rr.Code)
		}
		assertDesignEngineMeshkitErrorBody(t, rr, ErrRequestBodyCode)
	})

	t.Run("returns 400 on body read error", func(t *testing.T) {
		req := newReq(nil, &designEngineFailingReadCloser{err: readErr})
		rr := httptest.NewRecorder()

		h.PatternFileHandler(rr, req, nil, user, provider)

		if rr.Code != http.StatusBadRequest {
			t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rr.Code)
		}
		assertDesignEngineMeshkitErrorBody(t, rr, ErrRequestBodyCode)
	})
}
