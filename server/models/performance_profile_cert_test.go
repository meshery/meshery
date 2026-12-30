package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSanitizePerformanceProfileCertDataCaseInsensitiveKeys(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{
			name: "metadata and certificate keys",
			raw:  `{"Metadata":{"Ca_Certificate":{"Name":"ca.crt","File":"SECRET-CERT-DATA"}}}`,
		},
		{
			name: "profiles envelope",
			raw:  `{"PROFILES":[{"Metadata":{"Ca_Certificate":{"Name":"ca.crt","File":"SECRET-CERT-DATA"}}}]}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sanitized, err := SanitizePerformanceProfileCertData([]byte(tt.raw))
			if err != nil {
				t.Fatalf("SanitizePerformanceProfileCertData: %v", err)
			}
			if strings.Contains(string(sanitized), "SECRET-CERT-DATA") {
				t.Fatalf("sanitized JSON leaked certificate data: %s", sanitized)
			}
			if !strings.Contains(string(sanitized), "ca.crt") {
				t.Fatalf("sanitized JSON lost certificate name: %s", sanitized)
			}
			var decoded interface{}
			if err := json.Unmarshal(sanitized, &decoded); err != nil {
				t.Fatalf("sanitized JSON is invalid: %v", err)
			}
		})
	}
}

func TestSanitizePerformanceProfileCertDataRejectsUnsupportedAndEmptyEnvelope(t *testing.T) {
	tests := []string{
		`{"error":{"metadata":{"ca_certificate":{"file":"SECRET"}}}}`,
		`{"profiles":"not-an-array"}`,
		`{"profiles":[{"metadata":"not-an-object"}]}`,
		`{"id":"profile-1","metadata":"malformed"}`,
	}
	for _, raw := range tests {
		if _, err := SanitizePerformanceProfileCertData([]byte(raw)); err == nil {
			t.Fatalf("expected unsupported response shape to be rejected: %s", raw)
		}
	}

	if _, err := SanitizePerformanceProfileCertData([]byte(`{}`)); err != nil {
		t.Fatalf("empty profile page should remain supported: %v", err)
	}
}

func TestSanitizePerformanceProfileCertDataRedactsEscapedSensitiveKey(t *testing.T) {
	raw := []byte(`{"\u004detadata":{"ca_certificate":{"file":"SECRET"}}}`)
	sanitized, err := SanitizePerformanceProfileCertData(raw)
	if err != nil {
		t.Fatalf("SanitizePerformanceProfileCertData: %v", err)
	}
	if strings.Contains(string(sanitized), "SECRET") {
		t.Fatalf("sanitized JSON leaked certificate data: %s", sanitized)
	}
}

func TestSanitizePerformanceProfileCertDataRejectsDuplicateKeys(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{
			name: "duplicate certificate object hides earlier file",
			raw:  `{"metadata":{"ca_certificate":{"file":"SECRET-CERT-DATA"},"ca_certificate":{"name":"ca.crt"}}}`,
		},
		{
			name: "duplicate file key",
			raw:  `{"metadata":{"ca_certificate":{"file":"SECRET-CERT-DATA","file":"safe"}}}`,
		},
		{
			name: "case-insensitive duplicate key",
			raw:  `{"metadata":{"ca_certificate":{"file":"SECRET-CERT-DATA","FILE":"safe"}}}`,
		},
		{
			name: "case-insensitive duplicate metadata key",
			raw:  `{"metadata":{"ca_certificate":{"file":"SECRET-CERT-DATA"}},"Metadata":{}}`,
		},
		{
			name: "nested duplicate key",
			raw:  `{"metadata":{"ca_certificate":{"file":"SECRET","nested":{"x":1,"x":2}}}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := SanitizePerformanceProfileCertData([]byte(tt.raw)); err == nil {
				t.Fatal("expected duplicate JSON keys to be rejected")
			}
		})
	}
}
