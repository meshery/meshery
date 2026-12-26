package models

import (
	"math"
	"testing"
	"time"

	"gopkg.in/yaml.v2"
)

// httpLoadTestResult returns an HTTP result as Fortio reports it, with
// latencies in seconds.
func httpLoadTestResult(start time.Time) *MesheryResult {
	return &MesheryResult{
		Result: map[string]interface{}{
			"RunType":        "HTTP",
			"StartTime":      start.Format(time.RFC3339),
			"ActualDuration": float64(2 * time.Second),
			"ActualQPS":      21.5,
			"RetCodes":       map[string]interface{}{"200": float64(42)},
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
}

func assertLatency(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Errorf("latency %s = %v ms, want %v ms", name, got, want)
	}
}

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
	res := httpLoadTestResult(start)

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
	assertLatency(t, "min", spec.Latencies.Min, 1)
	assertLatency(t, "max", spec.Latencies.Max, 50)
	assertLatency(t, "average", spec.Latencies.Average, 12)
	assertLatency(t, "p50", spec.Latencies.P50, 10)
	assertLatency(t, "p90", spec.Latencies.P90, 30)
	assertLatency(t, "p99", spec.Latencies.P99, 48)
	// Verify ConvertToSpec does not clobber the caller's RetCodes map entry.
	if _, ok := res.Result["RetCodes"].(map[string]interface{}); !ok {
		t.Errorf("expected RetCodes in Result map to remain unmodified, got %T", res.Result["RetCodes"])
	}
}

// The download handler marshals the spec with gopkg.in/yaml.v2, so this checks
// the file users receive.
func TestMesheryResult_ConvertToSpec_YAML(t *testing.T) {
	res := httpLoadTestResult(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))

	spec, err := res.ConvertToSpec(nil)
	if err != nil {
		t.Fatalf("ConvertToSpec returned unexpected error: %v", err)
	}
	out, err := yaml.Marshal(spec)
	if err != nil {
		t.Fatalf("yaml.Marshal returned unexpected error: %v", err)
	}

	var latencies struct {
		Ms map[string]float64 `yaml:"latencies_ms"`
	}
	if err := yaml.Unmarshal(out, &latencies); err != nil {
		t.Fatalf("yaml.Unmarshal returned unexpected error: %v", err)
	}
	want := map[string]float64{"min": 1, "average": 12, "p50": 10, "p90": 30, "p99": 48, "max": 50}
	for name, ms := range want {
		assertLatency(t, name, latencies.Ms[name], ms)
	}

	var fields map[string]interface{}
	if err := yaml.Unmarshal(out, &fields); err != nil {
		t.Fatalf("yaml.Unmarshal returned unexpected error: %v", err)
	}
	for _, key := range []string{"smp_version", "details_uri", "test_id", "mesh_config_id", "env_id"} {
		if value, ok := fields[key]; ok {
			t.Errorf("expected %s to be absent, got %v", key, value)
		}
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
