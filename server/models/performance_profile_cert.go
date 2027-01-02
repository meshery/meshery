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

// RedactPerformanceProfileCertMetadata removes ca_certificate file data from
// metadata without mutating the input.
func RedactPerformanceProfileCertMetadata(metadata map[string]interface{}) (map[string]interface{}, bool) {
	return redactProfileMetadata(metadata)
}

func redactProfileMetadata(metadata map[string]interface{}) (map[string]interface{}, bool) {
	var out map[string]interface{}
	for key, value := range metadata {
		if !strings.EqualFold(key, "ca_certificate") {
			continue
		}
		certificate, ok := value.(map[string]interface{})
		if !ok {
			continue
		}
		var cleanCertificate map[string]interface{}
		for certKey := range certificate {
			if !strings.EqualFold(certKey, "file") {
				continue
			}
			if cleanCertificate == nil {
				cleanCertificate = maps.Clone(certificate)
			}
			delete(cleanCertificate, certKey)
		}
		if cleanCertificate == nil {
			continue
		}
		if out == nil {
			out = maps.Clone(metadata)
		}
		out[key] = cleanCertificate
	}
	if out == nil {
		return metadata, false
	}
	return out, true
}

func redactPerformanceProfileObject(profile map[string]interface{}) bool {
	for key, value := range profile {
		if strings.EqualFold(key, "metadata") {
			metadata, ok := value.(map[string]interface{})
			if !ok {
				return false
			}
			clean, changed := redactProfileMetadata(metadata)
			if changed {
				profile[key] = clean
			}
			return changed
		}
	}
	return false
}

type performanceProfileJSONRole int

const (
	performanceProfileJSONTop performanceProfileJSONRole = iota
	performanceProfileJSONProfiles
	performanceProfileJSONProfile
	performanceProfileJSONMetadata
	performanceProfileJSONCACertificate
	performanceProfileJSONOther
)

func sensitiveJSONKey(role performanceProfileJSONRole, key string) string {
	switch role {
	case performanceProfileJSONTop:
		switch {
		case strings.EqualFold(key, "profiles"):
			return "profiles"
		case strings.EqualFold(key, "metadata"):
			return "metadata"
		}
	case performanceProfileJSONProfile:
		if strings.EqualFold(key, "metadata") {
			return "metadata"
		}
	case performanceProfileJSONMetadata:
		if strings.EqualFold(key, "ca_certificate") {
			return "ca_certificate"
		}
	case performanceProfileJSONCACertificate:
		if strings.EqualFold(key, "file") {
			return "file"
		}
	}
	return ""
}

func childJSONRole(role performanceProfileJSONRole, key string) performanceProfileJSONRole {
	switch role {
	case performanceProfileJSONTop:
		switch {
		case strings.EqualFold(key, "profiles"):
			return performanceProfileJSONProfiles
		case strings.EqualFold(key, "metadata"):
			return performanceProfileJSONMetadata
		}
	case performanceProfileJSONProfile:
		if strings.EqualFold(key, "metadata") {
			return performanceProfileJSONMetadata
		}
	case performanceProfileJSONMetadata:
		if strings.EqualFold(key, "ca_certificate") {
			return performanceProfileJSONCACertificate
		}
	}
	return performanceProfileJSONOther
}

func decodePerformanceProfileJSONValue(dec *json.Decoder, role performanceProfileJSONRole) (interface{}, error) {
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
			if sensitiveKey := sensitiveJSONKey(role, key); sensitiveKey != "" {
				if previous, exists := seenSensitiveKeys[sensitiveKey]; exists {
					return nil, fmt.Errorf("duplicate case-insensitive JSON object key %q (conflicts with %q)", key, previous)
				}
				seenSensitiveKeys[sensitiveKey] = key
			}

			value, err := decodePerformanceProfileJSONValue(dec, childJSONRole(role, key))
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
		itemRole := performanceProfileJSONOther
		if role == performanceProfileJSONProfiles {
			itemRole = performanceProfileJSONProfile
		}
		for dec.More() {
			value, err := decodePerformanceProfileJSONValue(dec, itemRole)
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
// single profile objects and paginated {profiles: [...]} objects. It rejects
// malformed JSON, trailing values, and duplicate sensitive keys on the profile
// certificate redaction path. Certificate names and unrelated fields, including
// 64-bit numbers via UseNumber, are preserved.
func SanitizePerformanceProfileCertData(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	doc, err := decodePerformanceProfileJSONValue(dec, performanceProfileJSONTop)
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
	switch value := doc.(type) {
	case map[string]interface{}:
		if profiles, ok := getCaseInsensitive(value, "profiles"); ok {
			if items, ok := profiles.([]interface{}); ok {
				for _, item := range items {
					redactPerformanceProfileObject(item.(map[string]interface{}))
				}
			}
		} else {
			redactPerformanceProfileObject(value)
		}
	}
	return json.Marshal(doc)
}

func getCaseInsensitive(object map[string]interface{}, wanted string) (interface{}, bool) {
	for key, value := range object {
		if strings.EqualFold(key, wanted) {
			return value, true
		}
	}
	return nil, false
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
				if !ok && profilesValue != nil {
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
	default:
		return fmt.Errorf("unsupported performance profile response shape")
	}
}

func isPerformanceProfileObject(profile map[string]interface{}) bool {
	hasProfileField := false

	for profileKey, value := range profile {
		if strings.EqualFold(profileKey, "metadata") && value != nil {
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
