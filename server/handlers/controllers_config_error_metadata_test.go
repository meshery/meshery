package handlers

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/meshery/meshkit/models/events"
)

func TestNormalizeEventErrorMetadata(t *testing.T) {
	t.Run("plain error serializes as message string", func(t *testing.T) {
		meta := normalizeEventErrorMetadata(map[string]interface{}{
			"error":        errors.New("connection refused by upstream"),
			"connectionId": "conn-123",
		})
		ev := events.NewEvent().WithMetadata(meta).Build()
		b, err := json.Marshal(ev.Metadata)
		if err != nil {
			t.Fatalf("unexpected marshal error: %v", err)
		}
		got := string(b)
		if strings.Contains(got, `"error":{}`) {
			t.Fatalf("plain error was dropped as empty object: %s", got)
		}
		if !strings.Contains(got, `"error":"connection refused by upstream"`) {
			t.Fatalf("expected error message string in JSON, got: %s", got)
		}
	})

	t.Run("meshkit error preserves structured JSON", func(t *testing.T) {
		meta := normalizeEventErrorMetadata(map[string]interface{}{
			"error": ErrTelemetryGrafana(errors.New("upstream timeout"), "ping"),
		})
		ev := events.NewEvent().WithMetadata(meta).Build()
		b, err := json.Marshal(ev.Metadata)
		if err != nil {
			t.Fatalf("unexpected marshal error: %v", err)
		}
		got := string(b)
		if !strings.Contains(got, `"Code":"`) {
			t.Fatalf("expected structured MeshKit error fields in JSON, got: %s", got)
		}
	})

	t.Run("nil and non-error metadata are unchanged", func(t *testing.T) {
		if got := normalizeEventErrorMetadata(nil); got != nil {
			t.Fatalf("expected nil for nil metadata, got %v", got)
		}
		meta := map[string]interface{}{"error": "already a string"}
		got := normalizeEventErrorMetadata(meta)
		if got["error"] != "already a string" {
			t.Fatalf("expected string value unchanged, got %v", got["error"])
		}
		noErr := map[string]interface{}{"connectionId": "conn-123"}
		if gotNoErr := normalizeEventErrorMetadata(noErr); gotNoErr["connectionId"] != "conn-123" {
			t.Fatalf("expected metadata without error unchanged, got %v", gotNoErr)
		}
	})
}
