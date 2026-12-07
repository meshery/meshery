package utils

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestConvertRespToSSE_ResetsStateAfterInvalidEvent(t *testing.T) {
	tests := []struct {
		name      string
		sseStream string
	}{
		{
			name: "recovers after malformed JSON and clears stale metadata",
			sseStream: "event: stale-event\n" +
				"data: {invalid-json}\n\n" +
				"data: {\"summary\":\"ok\"}\n\n",
		},
		{
			name: "recovers after non-JSON data payload",
			sseStream: "data: plain text\n\n" +
				"data: {\"summary\":\"ok\"}\n\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := &http.Response{
				Body: io.NopCloser(strings.NewReader(tt.sseStream)),
			}

			events, err := ConvertRespToSSE(resp)
			if err != nil {
				t.Fatalf("unexpected error from ConvertRespToSSE: %v", err)
			}

			select {
			case ev, ok := <-events:
				if !ok {
					t.Fatal("events channel closed before receiving valid event")
				}
				if ev.Data.Summary != "ok" {
					t.Fatalf("expected summary=ok, got %+v", ev.Data)
				}
				if ev.Name != "" {
					t.Fatalf("expected empty event name, got %q", ev.Name)
				}
			case <-time.After(1 * time.Second):
				t.Fatal("timed out waiting for valid event")
			}
		})
	}
}