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
			sseStream: "id: stale-id\n" +
				"event: stale-event\n" +
				"data: {invalid-json}\n\n" +
				"data: {\"summary\":\"ok\"}\n\n",
		},
		{
			name: "recovers after non-JSON data payload",
			sseStream: "data: plain text\n\n" +
				"data: {\"summary\":\"ok\"}\n\n",
		},
		{
			name: "recovers after multiple consecutive invalid events",
			sseStream: "id: stale-id-1\n" +
				"event: stale-event-1\n" +
				"data: {invalid-json-1}\n\n" +
				"data: plain text\n\n" +
				"id: stale-id-2\n" +
				"event: stale-event-2\n" +
				"data: {invalid-json-2\n\n" +
				"data: {\"summary\":\"ok\"}\n\n",
		},
		{
			name: "recovers after non-object JSON payload and clears stale metadata",
			sseStream: "id: stale-id\n" +
				"event: stale-event\n" +
				"data: [1,2]\n\n" +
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
				if ev.ID != "" {
					t.Fatalf("expected empty event ID, got %q", ev.ID)
				}
			case <-time.After(1 * time.Second):
				t.Fatal("timed out waiting for valid event")
			}
		})
	}
}
