package designcompat

import (
	"bytes"
	"encoding/json"

	"github.com/meshery/meshkit/encoding"
	"github.com/meshery/meshkit/models/patterns"
	design "github.com/meshery/schemas/models/v1beta3/design"
)

// Designs saved before schemas v1.3.152 embed each component's model in the
// v1beta1 wire shape (snake_case keys, `connection_id`, `user_id`). The
// component now embeds the v1beta2 model with a v1beta3 registrant, whose keys
// are camelCase. A typed decode silently ignores the old spellings, so a stored
// design would lose its registrant id, owner and timestamps the next time it is
// read and saved back. These maps are the exact key differences between the two
// shapes; every other key is spelled the same in both.
var (
	legacyModelKeys = map[string]string{
		"connection_id":       "registrantId",
		"components_count":    "componentsCount",
		"relationships_count": "relationshipsCount",
		"created_at":          "createdAt",
		"updated_at":          "updatedAt",
	}
	legacyRegistrantKeys = map[string]string{
		"user_id":    "owner",
		"created_at": "createdAt",
		"updated_at": "updatedAt",
		"deleted_at": "deletedAt",
	}
)

// NormalizeLegacyDesignKeys rewrites the pre-v1.3.152 spellings of each
// component's model and registrant keys to the current ones, so the typed
// decode that follows keeps them. A key already in its current spelling wins
// over a legacy duplicate. The input is returned untouched, in its original
// format, when it holds no legacy key or is not a design object.
func NormalizeLegacyDesignKeys(raw []byte) ([]byte, error) {
	doc, err := parseDoc(raw)
	if err != nil {
		return nil, err
	}
	if !normalizeDesignDoc(doc) {
		return raw, nil
	}
	return json.Marshal(doc)
}

// DecodeDesign is the one way the server turns saved or imported design text
// (JSON or YAML) into a typed design. Decode every design that is later stored,
// returned or sent on through here, never through encoding.Unmarshal directly.
func DecodeDesign(raw []byte, out *design.PatternFile) error {
	normalized, err := NormalizeLegacyDesignKeys(raw)
	if err != nil {
		return err
	}
	return encoding.Unmarshal(normalized, out)
}

// GetPatternFormat is meshkit's patterns.GetPatternFormat with legacy keys
// carried across first. A text that cannot be parsed is handed to meshkit
// unchanged so the caller gets meshkit's own decode error.
func GetPatternFormat(patternFile string) (*design.PatternFile, error) {
	normalized, err := NormalizeLegacyDesignKeys([]byte(patternFile))
	if err != nil {
		normalized = []byte(patternFile)
	}
	return patterns.GetPatternFormat(string(normalized))
}

// NormalizeLegacyDesignFields normalizes the design object under each named
// top-level key of a request body (for example `designFile`), leaving every
// other key as sent. The body is returned untouched when nothing needs to change.
func NormalizeLegacyDesignFields(raw []byte, keys ...string) ([]byte, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	changed := false
	for _, key := range keys {
		field, ok := doc[key]
		if !ok {
			continue
		}
		var d map[string]interface{}
		if err := json.Unmarshal(field, &d); err != nil || d == nil {
			continue
		}
		if !normalizeDesignDoc(d) {
			continue
		}
		b, err := json.Marshal(d)
		if err != nil {
			return nil, err
		}
		doc[key] = b
		changed = true
	}
	if !changed {
		return raw, nil
	}
	return json.Marshal(doc)
}

// parseDoc reads JSON with numbers kept exact (a float64 round trip corrupts an
// integer above 2^53, such as a buildId), falling back to YAML.
func parseDoc(raw []byte) (map[string]interface{}, error) {
	var doc map[string]interface{}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&doc); err == nil {
		return doc, nil
	}
	doc = nil
	if err := encoding.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	return doc, nil
}

func normalizeDesignDoc(doc map[string]interface{}) bool {
	components, _ := doc["components"].([]interface{})
	changed := false
	for _, c := range components {
		comp, _ := c.(map[string]interface{})
		model, _ := comp["model"].(map[string]interface{})
		if model == nil {
			continue
		}
		changed = renameKeys(model, legacyModelKeys) || changed
		if registrant, ok := model["registrant"].(map[string]interface{}); ok {
			changed = renameKeys(registrant, legacyRegistrantKeys) || changed
		}
	}
	return changed
}

func renameKeys(m map[string]interface{}, renames map[string]string) bool {
	changed := false
	for old, current := range renames {
		v, ok := m[old]
		if !ok {
			continue
		}
		delete(m, old)
		if _, taken := m[current]; !taken {
			m[current] = v
		}
		changed = true
	}
	return changed
}
