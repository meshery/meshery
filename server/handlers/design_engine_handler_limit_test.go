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

func TestPatternFileHandlerBodyLimit(t *testing.T) {
	for name, tc := range map[string]struct{ size, want int }{
		"at limit":   {int(maxDeployPayloadSize), http.StatusBadRequest},
		"over limit": {int(maxDeployPayloadSize) + 1, http.StatusRequestEntityTooLarge},
	} {
		t.Run(name, func(t *testing.T) { checkDeployBodyStatus(t, tc.size, tc.want) })
	}
}

func checkDeployBodyStatus(t *testing.T, size, want int) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{log: log}

	body := strings.NewReader(strings.Repeat("a", size))
	req := httptest.NewRequest(http.MethodPost, "/api/pattern/deploy", body)
	req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "token"))
	rw := httptest.NewRecorder()

	h.PatternFileHandler(rw, req, nil, &models.User{}, nil)

	if rw.Code != want {
		t.Fatalf("got status %d, want %d", rw.Code, want)
	}
}
