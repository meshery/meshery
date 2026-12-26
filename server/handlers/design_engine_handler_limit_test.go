package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
)

func TestPatternFileHandlerBodyLimit(t *testing.T) {
	const fixedFourMiB = 4 << 20

	validPayload, err := json.Marshal(models.MesheryPatternFileDeployPayload{
		PatternFile: `{"name":"boundary","components":[]}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(validPayload) > fixedFourMiB {
		t.Fatalf("valid payload exceeds fixed boundary: %d bytes", len(validPayload))
	}
	atLimit := append([]byte(strings.Repeat(" ", fixedFourMiB-len(validPayload))), validPayload...)
	if len(atLimit) != fixedFourMiB {
		t.Fatalf("got boundary payload length %d, want %d", len(atLimit), fixedFourMiB)
	}

	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		method := method
		t.Run(method+" at limit", func(t *testing.T) {
			checkPatternBodyStatus(t, method, atLimit, false)
		})
		t.Run(method+" over limit", func(t *testing.T) {
			overLimit := append(validPayload, []byte(strings.Repeat(" ", fixedFourMiB-len(validPayload)+1))...)
			checkPatternBodyStatus(t, method, overLimit, true)
		})
	}
}

func checkPatternBodyStatus(t *testing.T, method string, body []byte, wantTooLarge bool) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatal(err)
	}
	systemID := uuid.Must(uuid.NewV4())
	h := &Handler{
		log:      log,
		SystemID: &systemID,
		config:   &models.HandlerConfig{EventBroadcaster: models.NewBroadcaster("test")},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "token"))
		h.PatternFileHandler(rw, req, nil, &models.User{}, nil)
	}))
	defer srv.Close()

	req, err := http.NewRequest(method, srv.URL+"/api/pattern/deploy?dryRun=invalid", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	if wantTooLarge {
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("got status %d, want 413", resp.StatusCode)
		}
		return
	}
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(respBody), ErrInvalidBoolQueryParamCode) {
		t.Fatalf("got status %d body %s, want 400 with the dryRun error", resp.StatusCode, respBody)
	}
}
