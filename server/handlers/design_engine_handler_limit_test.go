package handlers

import (
	"context"
	"encoding/json"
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

	t.Run("at limit", func(t *testing.T) {
		checkDeployBodyStatus(t, atLimit, false)
	})
	t.Run("over limit", func(t *testing.T) {
		overLimit := append(validPayload, []byte(strings.Repeat(" ", fixedFourMiB-len(validPayload)+1))...)
		checkDeployBodyStatus(t, overLimit, true)
	})
}

func checkDeployBodyStatus(t *testing.T, body []byte, wantTooLarge bool) {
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

	req := httptest.NewRequest(http.MethodPost, "/api/pattern/deploy?dryRun=invalid", strings.NewReader(string(body)))
	req = req.WithContext(context.WithValue(req.Context(), models.TokenCtxKey, "token"))
	rw := httptest.NewRecorder()

	h.PatternFileHandler(rw, req, nil, &models.User{}, nil)

	if wantTooLarge {
		if rw.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("got status %d, want 413", rw.Code)
		}
		return
	}
	if rw.Code != http.StatusBadRequest || !strings.Contains(rw.Body.String(), ErrInvalidBoolQueryParamCode) {
		t.Fatalf("got status %d body %s, want 400 with the dryRun error", rw.Code, rw.Body.String())
	}
}
