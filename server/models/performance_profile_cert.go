package models

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
)

// RedactPerformanceProfileCertMetadata removes metadata.ca_certificate.file
// while preserving certificate names and unrelated metadata fields.
func RedactPerformanceProfileCertMetadata(metadata map[string]interface{}) (map[string]interface{}, bool) {
	sanitizedMeta := metadata
	clonedMetadata := false
	changed := false
	for certKey, value := range metadata {
		if !strings.EqualFold(certKey, "ca_certificate") {
			continue
		}
		caCert, ok := value.(map[string]interface{})
		if !ok {
			continue
		}
		var sanitizedCert map[string]interface{}
		for fileKey := range caCert {
			if strings.EqualFold(fileKey, "file") {
				if sanitizedCert == nil {
					sanitizedCert = maps.Clone(caCert)
				}
				delete(sanitizedCert, fileKey)
			}
		}
		if sanitizedCert != nil {
			if !clonedMetadata {
				sanitizedMeta = maps.Clone(metadata)
				clonedMetadata = true
			}
			sanitizedMeta[certKey] = sanitizedCert
			changed = true
		}
	}
	return sanitizedMeta, changed
}

func redactProfileMapCertData(profile map[string]interface{}) bool {
	changed := false
	for metadataKey, value := range profile {
		if !strings.EqualFold(metadataKey, "metadata") {
			continue
		}
		metadata, ok := value.(map[string]interface{})
		if !ok {
			continue
		}
		sanitized, redacted := RedactPerformanceProfileCertMetadata(metadata)
		if redacted {
			profile[metadataKey] = sanitized
			changed = true
		}
	}
	return changed
}

func redactJSONValueCertData(v interface{}) bool {
	switch val := v.(type) {
	case map[string]interface{}:
		changed := redactProfileMapCertData(val)
		for key, value := range val {
			if !strings.EqualFold(key, "profiles") {
				continue
			}
			profiles, ok := value.([]interface{})
			if !ok {
				continue
			}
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

func sensitiveJSONKey(key string) string {
	switch {
	case strings.EqualFold(key, "metadata"):
		return "metadata"
	case strings.EqualFold(key, "profiles"):
		return "profiles"
	case strings.EqualFold(key, "ca_certificate"):
		return "ca_certificate"
	case strings.EqualFold(key, "file"):
		return "file"
	default:
		return ""
	}
}

func decodePerformanceProfileJSONValue(dec *json.Decoder) (interface{}, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return token, nil
	}

	switch delim {
	case '{':
		object := make(map[string]interface{})
		seenKeys := make(map[string]struct{})
		seenSensitiveKeys := make(map[string]string)
		for dec.More() {
			keyToken, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, fmt.Errorf("expected JSON object key, got %T", keyToken)
			}
			if _, exists := seenKeys[key]; exists {
				return nil, fmt.Errorf("duplicate JSON object key %q", key)
			}
			seenKeys[key] = struct{}{}
			if sensitiveKey := sensitiveJSONKey(key); sensitiveKey != "" {
				if previous, exists := seenSensitiveKeys[sensitiveKey]; exists {
					return nil, fmt.Errorf("duplicate case-insensitive JSON object key %q (conflicts with %q)", key, previous)
				}
				seenSensitiveKeys[sensitiveKey] = key
			}

			value, err := decodePerformanceProfileJSONValue(dec)
			if err != nil {
				return nil, err
			}
			object[key] = value
		}
		closing, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if closing != json.Delim('}') {
			return nil, fmt.Errorf("expected closing JSON object")
		}
		return object, nil
	case '[':
		array := make([]interface{}, 0)
		for dec.More() {
			value, err := decodePerformanceProfileJSONValue(dec)
			if err != nil {
				return nil, err
			}
			array = append(array, value)
		}
		closing, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if closing != json.Delim(']') {
			return nil, fmt.Errorf("expected closing JSON array")
		}
		return array, nil
	default:
		return nil, fmt.Errorf("unexpected JSON delimiter %q", delim)
	}
}

// SanitizePerformanceProfileCertData removes metadata.ca_certificate.file from
// single profile objects, paginated {profiles: [...]} objects, and top-level
// profile JSON arrays. It rejects malformed JSON, trailing values, and duplicate
// keys. Certificate names and unrelated fields, including 64-bit numbers via
// UseNumber, are preserved.
func SanitizePerformanceProfileCertData(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	doc, err := decodePerformanceProfileJSONValue(dec)
	if err != nil {
		return nil, err
	}
	var trailing interface{}
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, fmt.Errorf("performance profile response contains multiple JSON values")
		}
		return nil, err
	}
	if err := requirePerformanceProfileResponseShape(doc); err != nil {
		return nil, err
	}
	redactJSONValueCertData(doc)
	return json.Marshal(doc)
}

func requirePerformanceProfileResponseShape(doc interface{}) error {
	switch value := doc.(type) {
	case map[string]interface{}:
		if len(value) == 0 {
			return nil
		}
		for key, profilesValue := range value {
			if strings.EqualFold(key, "profiles") {
				items, ok := profilesValue.([]interface{})
				if !ok {
					return fmt.Errorf("performance profile page has invalid profiles field")
				}
				for _, item := range items {
					profile, ok := item.(map[string]interface{})
					if !ok {
						return fmt.Errorf("performance profile page has invalid profile item")
					}
					if !isPerformanceProfileObject(profile) {
						return fmt.Errorf("performance profile page has unsupported profile item")
					}
				}
				return nil
			}
		}
		if isPerformanceProfileObject(value) {
			return nil
		}
		return fmt.Errorf("unsupported performance profile response shape")
	case []interface{}:
		for _, item := range value {
			profile, ok := item.(map[string]interface{})
			if !ok || !isPerformanceProfileObject(profile) {
				return fmt.Errorf("unsupported performance profile array shape")
			}
		}
		return nil
	default:
		return fmt.Errorf("unsupported performance profile response shape")
	}
}

func isPerformanceProfileObject(profile map[string]interface{}) bool {
	hasProfileField := false

	for profileKey, value := range profile {
		if strings.EqualFold(profileKey, "metadata") {
			if _, ok := value.(map[string]interface{}); !ok {
				return false
			}
		}

		for _, key := range []string{"metadata", "id", "name", "duration", "loadGenerators", "load_generators"} {
			if strings.EqualFold(profileKey, key) {
				hasProfileField = true
				break
			}
		}
	}

	return hasProfileField
}
