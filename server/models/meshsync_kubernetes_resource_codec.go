package models

import (
	"bytes"
	"encoding/json"
	"slices"

	"github.com/meshery/meshkit/encoding"
	meshsyncmodel "github.com/meshery/meshsync/pkg/model"
)

// Exhaustive set of wire fields renamed from snake_case to camelCase in
// meshery/schemas#1646 (models/v1beta3/kubernetes_resource):
//   - KubernetesResource: clusterId (cluster_id), patternResource (pattern_resource),
//     componentMetadata (component_metadata)
//   - KubernetesResourceObjectMeta: clusterId (cluster_id)
//   - KubernetesKeyValue (labels, annotations): uniqueId (unique_id)
var (
	topLevelResourceAliases = [][2]string{
		{"clusterId", "cluster_id"},
		{"patternResource", "pattern_resource"},
		{"componentMetadata", "component_metadata"},
	}
	metaAliases = [][2]string{
		{"clusterId", "cluster_id"},
	}
	keyValueAliases = [][2]string{
		{"uniqueId", "unique_id"},
	}
)

// UnmarshalKubernetesResource decodes a KubernetesResource JSON payload using a
// tolerant-reader strategy that accepts both legacy snake_case keys and canonical
// camelCase keys. When both spellings appear in the same JSON object, camelCase
// takes precedence (including explicit null values) before typed decoding.
// Null entries in labels and annotations are dropped.
func UnmarshalKubernetesResource(data []byte) (meshsyncmodel.KubernetesResource, error) {
	var obj meshsyncmodel.KubernetesResource
	normalized, err := normalizeKubernetesResourceJSON(data)
	if err != nil {
		return obj, err
	}
	if err := encoding.Unmarshal(normalized, &obj); err != nil {
		return obj, err
	}
	dropNilKeyValues(&obj)
	return obj, nil
}

// dropNilKeyValues removes the nil pointers that null label and annotation
// entries decode to. meshsyncmodel.SetID and other readers of these slices
// dereference every entry.
func dropNilKeyValues(obj *meshsyncmodel.KubernetesResource) {
	meta := obj.KubernetesResourceMeta
	if meta == nil {
		return
	}
	isNil := func(kv *meshsyncmodel.KubernetesKeyValue) bool { return kv == nil }
	meta.Labels = slices.DeleteFunc(meta.Labels, isNil)
	meta.Annotations = slices.DeleteFunc(meta.Annotations, isNil)
}

func normalizeKubernetesResourceJSON(data []byte) ([]byte, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return data, nil
	}

	var root map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &root); err != nil {
		return nil, err
	}

	applyCanonicalAliases(root, topLevelResourceAliases)

	if rawMeta, ok := root["metadata"]; ok && !isJSONNull(rawMeta) {
		var meta map[string]json.RawMessage
		if err := json.Unmarshal(rawMeta, &meta); err == nil && meta != nil {
			applyCanonicalAliases(meta, metaAliases)
			normalizeKeyValueSlice(meta, "labels")
			normalizeKeyValueSlice(meta, "annotations")
			if updatedMeta, err := json.Marshal(meta); err == nil {
				root["metadata"] = updatedMeta
			}
		}
	}

	return json.Marshal(root)
}

func normalizeKeyValueSlice(meta map[string]json.RawMessage, field string) {
	rawSlice, ok := meta[field]
	if !ok || isJSONNull(rawSlice) {
		return
	}
	var items []map[string]json.RawMessage
	if err := json.Unmarshal(rawSlice, &items); err != nil {
		return
	}
	for _, item := range items {
		if item == nil {
			continue
		}
		applyCanonicalAliases(item, keyValueAliases)
	}
	if updatedSlice, err := json.Marshal(items); err == nil {
		meta[field] = updatedSlice
	}
}

// applyCanonicalAliases copies each present camelCase key's raw JSON value (even
// when explicitly null) onto the corresponding snake_case key so downstream typed
// decoding sees the canonical value and ignores any stale or malformed snake_case
// sibling.
func applyCanonicalAliases(obj map[string]json.RawMessage, pairs [][2]string) {
	for _, pair := range pairs {
		camelKey, snakeKey := pair[0], pair[1]
		if rawVal, ok := obj[camelKey]; ok {
			obj[snakeKey] = rawVal
		}
	}
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
