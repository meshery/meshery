package helpers

import (
	"encoding/json"
	"testing"
	"time"
)

func TestHTTPRunnerResultsUnmarshalJSON(t *testing.T) {
	t.Run("preserves RetCodes and ActualDuration including large int64 counts", func(t *testing.T) {
		payload := []byte(`{"RequestedQPS":100,"ActualDuration":5.5,"RetCodes":{"200":500,"500":3,"201":9007199254740993}}`)
		var res HTTPRunnerResults
		if err := json.Unmarshal(payload, &res); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.RequestedQPS != "100" {
			t.Fatalf("expected RequestedQPS %q, got %q", "100", res.RequestedQPS)
		}
		if res.ActualDuration != 5500*time.Millisecond {
			t.Fatalf("expected ActualDuration %v, got %v", 5500*time.Millisecond, res.ActualDuration)
		}
		if res.RetCodes[200] != 500 || res.RetCodes[500] != 3 || res.RetCodes[201] != 9007199254740993 || len(res.RetCodes) != 3 {
			t.Fatalf("expected exact RetCodes counts, got %v", res.RetCodes)
		}
	})

	t.Run("handles missing or null RetCodes and ActualDuration without panicking", func(t *testing.T) {
		payload := []byte(`{"RequestedQPS":10,"ActualDuration":null,"RetCodes":null}`)
		var res HTTPRunnerResults
		if err := json.Unmarshal(payload, &res); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.ActualDuration != 0 {
			t.Fatalf("expected zero ActualDuration, got %v", res.ActualDuration)
		}
		if len(res.RetCodes) != 0 {
			t.Fatalf("expected empty RetCodes, got %v", res.RetCodes)
		}
	})

	t.Run("returns error on non-numeric RetCodes key", func(t *testing.T) {
		payload := []byte(`{"RequestedQPS":10,"ActualDuration":1.0,"RetCodes":{"abc":1}}`)
		var res HTTPRunnerResults
		if err := json.Unmarshal(payload, &res); err == nil {
			t.Fatalf("expected error for non-numeric RetCodes key, got nil")
		}
	})

	t.Run("rejects distinct RetCodes keys for the same integer", func(t *testing.T) {
		payload := []byte(`{"RetCodes":{"200":500,"0200":3}}`)
		var res HTTPRunnerResults
		if err := json.Unmarshal(payload, &res); err == nil {
			t.Fatal("expected an error for colliding RetCodes keys 200 and 0200")
		}
	})

	t.Run("returns error on non-numeric RetCodes value", func(t *testing.T) {
		payload := []byte(`{"RequestedQPS":10,"ActualDuration":1.0,"RetCodes":{"200":"500"}}`)
		var res HTTPRunnerResults
		if err := json.Unmarshal(payload, &res); err == nil {
			t.Fatalf("expected error for non-numeric RetCodes value, got nil")
		}
	})

	t.Run("returns error on invalid RetCodes type instead of panicking", func(t *testing.T) {
		payload := []byte(`{"RequestedQPS":10,"ActualDuration":1.0,"RetCodes":"invalid"}`)
		var res HTTPRunnerResults
		if err := json.Unmarshal(payload, &res); err == nil {
			t.Fatalf("expected error for invalid RetCodes type, got nil")
		}
	})

	t.Run("returns error on invalid ActualDuration type instead of panicking", func(t *testing.T) {
		payload := []byte(`{"RequestedQPS":10,"ActualDuration":"invalid","RetCodes":{"200":1}}`)
		var res HTTPRunnerResults
		if err := json.Unmarshal(payload, &res); err == nil {
			t.Fatalf("expected error for invalid ActualDuration type, got nil")
		}
	})
}
