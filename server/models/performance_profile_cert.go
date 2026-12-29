package models

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
)

// RedactPerformanceProfileCertMetadata removes metadata.ca_certificate.file
// while preserving certificate names and unrelated metadata fields.
func RedactPerformanceProfileCertMetadata(metadata map[string]interface{}) (map[string]interface{}, bool) {
	caCert, ok := metadata["ca_certificate"].(map[string]interface{})
	if !ok {
		return metadata, false
	}
	if _, hasFile := caCert["file"]; !hasFile {
		return metadata, false
	}
	sanitizedCert := maps.Clone(caCert)
	delete(sanitizedCert, "file")
	sanitizedMeta := maps.Clone(metadata)
	sanitizedMeta["ca_certificate"] = sanitizedCert
	return sanitizedMeta, true
}

func redactProfileMapCertData(profile map[string]interface{}) bool {
	metadata, ok := profile["metadata"].(map[string]interface{})
	if !ok {
		return false
	}
	sanitized, changed := RedactPerformanceProfileCertMetadata(metadata)
	if !changed {
		return false
	}
	profile["metadata"] = sanitized
	return true
}

func redactJSONValueCertData(v interface{}) bool {
	switch val := v.(type) {
	case map[string]interface{}:
		changed := redactProfileMapCertData(val)
		if profiles, ok := val["profiles"].([]interface{}); ok {
			for _, item := range profiles {
				if profileMap, ok := item.(map[string]interface{}); ok && redactProfileMapCertData(profileMap) {
					changed = true
				}
			}
		}
		return changed
	case []interface{}:
		changed := false
		for _, item := range val {
			if profileMap, ok := item.(map[string]interface{}); ok && redactProfileMapCertData(profileMap) {
				changed = true
			}
		}
		return changed
	default:
		return false
	}
}

// SanitizePerformanceProfileCertData removes metadata.ca_certificate.file from
// single profile objects, paginated {profiles: [...]} objects, and top-level
// profile JSON arrays unless includeCertData is true. Certificate names and
// unrelated fields (including 64-bit integers via UseNumber) are preserved, and
// malformed JSON fails closed by returning an error rather than forwarding raw bytes.
func SanitizePerformanceProfileCertData(raw []byte, includeCertData bool) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc interface{}
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var trailing interface{}
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, fmt.Errorf("performance profile response contains multiple JSON values")
		}
		return nil, err
	}
	if includeCertData {
		return raw, nil
	}
	if !redactJSONValueCertData(doc) {
		return raw, nil
	}
	return json.Marshal(doc)
}
