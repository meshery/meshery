package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
)

func TestPatternFileHandlerRejectsOversizedBody(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{log: log}

	body := strings.NewReader(strings.Repeat("a", int(maxDeployPayloadSize)+1))
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/deploy", body)
	req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "token"))
	rw := httptest.NewRecorder()

	h.PatternFileHandler(rw, req, nil, &models.User{}, nil)

	if rw.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("got status %d, want %d", rw.Code, http.StatusRequestEntityTooLarge)
	}
}
