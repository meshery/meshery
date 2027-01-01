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
		`[{"id":"profile-1","metadata":{"ca_certificate":{"file":"SECRET"}}}]`,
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
			name: "case-insensitive duplicate metadata key in profile page item",
			raw:  `{"profiles":[{"metadata":{"ca_certificate":{"file":"SECRET-CERT-DATA"}},"Metadata":{}}]}`,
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

func TestSanitizePerformanceProfileCertDataPreservesUnrelatedDuplicateKeys(t *testing.T) {
	tests := []struct {
		name string
		raw  string
	}{
		{
			name: "case-variant duplicate keys in custom metadata",
			raw:  `{"id":"p","metadata":{"ca_certificate":{"name":"ca.crt","file":"SECRET"},"custom":{"file":1,"FILE":2}}}`,
		},
		{
			name: "exact duplicate keys in custom metadata",
			raw:  `{"id":"p","metadata":{"ca_certificate":{"name":"ca.crt","file":"SECRET"},"custom":{"x":1,"x":2}}}`,
		},
		{
			name: "duplicate keys nested below ca_certificate",
			raw:  `{"metadata":{"ca_certificate":{"name":"ca.crt","file":"SECRET","nested":{"x":1,"x":2}}}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sanitized, err := SanitizePerformanceProfileCertData([]byte(tt.raw))
			if err != nil {
				t.Fatalf("SanitizePerformanceProfileCertData: %v", err)
			}
			if strings.Contains(string(sanitized), "SECRET") {
				t.Fatalf("sanitized JSON leaked certificate data: %s", sanitized)
			}
			if !strings.Contains(string(sanitized), "ca.crt") {
				t.Fatalf("sanitized JSON lost certificate name: %s", sanitized)
			}
			if !strings.Contains(string(sanitized), `"custom"`) && tt.name != "duplicate keys nested below ca_certificate" {
				t.Fatalf("sanitized JSON lost unrelated metadata: %s", sanitized)
			}
			var decoded interface{}
			if err := json.Unmarshal(sanitized, &decoded); err != nil {
				t.Fatalf("sanitized JSON is invalid: %v", err)
			}
		})
	}
}

func TestSanitizeAcceptsNullAndOmittedValues(t *testing.T) {
	for _, in := range []string{`{"id":"a","metadata":null}`, `{"id":"a"}`, `{"profiles":[{"id":"a","metadata":null}]}`, `{"profiles":null}`, `{"profiles":[]}`} {
		if _, err := SanitizePerformanceProfileCertData([]byte(in)); err != nil {
			t.Errorf("%s: %v", in, err)
		}
	}
}
func TestSanitizeRejectsNonObjectMetadata(t *testing.T) {
	for _, in := range []string{`{"id":"a","metadata":"x"}`, `{"id":"a","metadata":[]}`, `{"id":"a","metadata":1}`, `{"profiles":{}}`} {
		if _, err := SanitizePerformanceProfileCertData([]byte(in)); err == nil {
			t.Errorf("%s: accepted", in)
		}
	}
}
func TestSanitizeRedactsOnlyProfileCertificateFile(t *testing.T) {
	in := `{"id":"a","metadata":{"ca_certificate":{"name":"ca.crt","file":"SECRET"},"custom":{"ca_certificate":"legacy-label"}},"data":{"metadata":{"ca_certificate":{"file":"OTHER-SECRET"}}}}`
	out, err := SanitizePerformanceProfileCertData([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	metadata := got["metadata"].(map[string]interface{})
	certificate := metadata["ca_certificate"].(map[string]interface{})
	if certificate["name"] != "ca.crt" {
		t.Fatalf("certificate name was not preserved: %#v", certificate)
	}
	if _, exists := certificate["file"]; exists {
		t.Fatalf("certificate file was not redacted: %s", out)
	}
	custom := metadata["custom"].(map[string]interface{})
	if custom["ca_certificate"] != "legacy-label" {
		t.Fatalf("unrelated metadata was changed: %s", out)
	}
	data := got["data"].(map[string]interface{})
	dataMetadata := data["metadata"].(map[string]interface{})
	if !strings.Contains(string(out), "OTHER-SECRET") || dataMetadata["ca_certificate"].(map[string]interface{})["file"] != "OTHER-SECRET" {
		t.Fatalf("unrelated nested data was modified: %s", out)
	}
}
func TestRedactPerformanceProfileCertMetadataRemovesAllFileCaseVariants(t *testing.T) {
	cert := map[string]interface{}{
		"name": "ca.crt",
		"file": "SECRET",
		"File": "SECRET-UPPER",
		"FILE": "SECRET-ALLCAPS",
	}
	meta := map[string]interface{}{"ca_certificate": cert, "label": "kept"}
	clean, changed := RedactPerformanceProfileCertMetadata(meta)
	if !changed {
		t.Fatal("expected certificate metadata to be redacted")
	}
	cleanedCert, ok := clean["ca_certificate"].(map[string]interface{})
	if !ok {
		t.Fatalf("cleaned certificate is not an object: %#v", clean)
	}
	if cleanedCert["name"] != "ca.crt" {
		t.Fatalf("certificate name was not preserved: %#v", cleanedCert)
	}
	for key, value := range cleanedCert {
		if strings.EqualFold(key, "file") {
			t.Fatalf("certificate file key %q leaked value %v", key, value)
		}
	}
	if clean["label"] != "kept" {
		t.Fatalf("unrelated metadata was changed: %#v", clean)
	}
	if cert["file"] != "SECRET" || cert["File"] != "SECRET-UPPER" || cert["FILE"] != "SECRET-ALLCAPS" {
		t.Fatal("input certificate metadata was mutated")
	}
}

func TestRedactDoesNotMutateInput(t *testing.T) {
	cert := map[string]interface{}{"name": "c", "file": "SECRET"}
	meta := map[string]interface{}{"ca_certificate": cert, "CA_CERTIFICATE": "legacy-label", "custom": map[string]interface{}{"ca_certificate": "nested-label"}}
	clean, changed := RedactPerformanceProfileCertMetadata(meta)
	if !changed || clean["ca_certificate"].(map[string]interface{})["name"] != "c" {
		t.Fatalf("certificate name was not preserved: %#v", clean)
	}
	if clean["CA_CERTIFICATE"] != "legacy-label" || clean["custom"].(map[string]interface{})["ca_certificate"] != "nested-label" {
		t.Fatalf("unrelated metadata was changed: %#v", clean)
	}
	if cert["file"] != "SECRET" {
		t.Fatal("input mutated")
	}
}
