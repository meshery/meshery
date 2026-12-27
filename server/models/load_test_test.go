package models

import (
	"testing"
	"time"
)

func TestMesheryResult_ConvertToSpec_InvalidAndNilInputs(t *testing.T) {
	tests := []struct {
		name   string
		result *MesheryResult
	}{
		{
			name:   "nil MesheryResult",
			result: nil,
		},
		{
			name:   "nil Result map",
			result: &MesheryResult{Result: nil},
		},
		{
			name:   "missing RunType",
			result: &MesheryResult{Result: map[string]interface{}{}},
		},
		{
			name: "non-string RunType",
			result: &MesheryResult{Result: map[string]interface{}{
				"RunType": 123,
			}},
		},
		{
			name: "unsupported RunType",
			result: &MesheryResult{Result: map[string]interface{}{
				"RunType": "gRPC",
			}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spec, err := tc.result.ConvertToSpec(nil)
			if err == nil {
				t.Fatalf("expected error for %s, got spec=%+v", tc.name, spec)
			}
			if spec != nil {
				t.Errorf("expected nil spec on error, got %+v", spec)
			}
		})
	}
}

func TestMesheryResult_ConvertToSpec_HTTP(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	retCodes := map[string]interface{}{"200": float64(42)}

	res := &MesheryResult{
		Result: map[string]interface{}{
			"RunType":        "HTTP",
			"StartTime":      start.Format(time.RFC3339),
			"ActualDuration": float64(2 * time.Second),
			"ActualQPS":      21.5,
			"RetCodes":       retCodes,
			"DurationHistogram": map[string]interface{}{
				"Min": 0.001,
				"Max": 0.050,
				"Avg": 0.012,
				"Percentiles": []interface{}{
					map[string]interface{}{"Percentile": 50.0, "Value": 0.010},
					map[string]interface{}{"Percentile": 90.0, "Value": 0.030},
					map[string]interface{}{"Percentile": 99.0, "Value": 0.048},
				},
			},
		},
	}

	spec, err := res.ConvertToSpec(nil)
	if err != nil {
		t.Fatalf("ConvertToSpec returned unexpected error: %v", err)
	}
	if spec == nil {
		t.Fatal("expected non-nil PerformanceSpec")
	}
	if !spec.StartTime.Equal(start) {
		t.Errorf("StartTime = %v, want %v", spec.StartTime, start)
	}
	if !spec.EndTime.Equal(start.Add(2 * time.Second)) {
		t.Errorf("EndTime = %v, want %v", spec.EndTime, start.Add(2*time.Second))
	}
	if spec.ActualQPS != 21.5 {
		t.Errorf("ActualQPS = %v, want 21.5", spec.ActualQPS)
	}
	if spec.Latencies == nil {
		t.Fatal("expected non-nil Latencies")
	}
	if spec.Latencies.Min != 0.001 || spec.Latencies.Max != 0.050 || spec.Latencies.Average != 0.012 {
		t.Errorf("unexpected summary latencies: %+v", spec.Latencies)
	}
	if spec.Latencies.P50 != 0.010 || spec.Latencies.P90 != 0.030 || spec.Latencies.P99 != 0.048 {
		t.Errorf("unexpected percentile latencies: %+v", spec.Latencies)
	}
	// Verify ConvertToSpec does not clobber the caller's RetCodes map entry.
	if _, ok := res.Result["RetCodes"].(map[string]interface{}); !ok {
		t.Errorf("expected RetCodes in Result map to remain unmodified, got %T", res.Result["RetCodes"])
	}
}

func TestMesheryResult_ConvertToSpec_NilDurationHistogram(t *testing.T) {
	res := &MesheryResult{
		Result: map[string]interface{}{
			"RunType":   "HTTP",
			"ActualQPS": 0.0,
		},
	}

	spec, err := res.ConvertToSpec(nil)
	if err != nil {
		t.Fatalf("ConvertToSpec returned unexpected error: %v", err)
	}
	if spec == nil || spec.Latencies == nil {
		t.Fatalf("expected non-nil spec and Latencies, got %+v", spec)
	}
}
