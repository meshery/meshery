package policies

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/meshery/schemas/models/v1beta2/relationship"
)

// objectGetNested traverses a nested map following the given path segments.
// Returns defaultValue if any segment is missing or the path is invalid.
func objectGetNested(obj interface{}, path []string, defaultValue interface{}) interface{} {
	if len(path) == 0 {
		return obj
	}

	current := obj
	for _, key := range path {
		value := reflect.ValueOf(current)
		for value.IsValid() && (value.Kind() == reflect.Interface || value.Kind() == reflect.Pointer) {
			if value.IsNil() {
				return defaultValue
			}
			value = value.Elem()
		}
		if !value.IsValid() {
			return defaultValue
		}
		switch value.Kind() {
		case reflect.Map:
			if value.Type().Key().Kind() != reflect.String {
				return defaultValue
			}
			mapKey := reflect.New(value.Type().Key()).Elem()
			mapKey.SetString(key)
			mapValue := value.MapIndex(mapKey)
			if !mapValue.IsValid() {
				return defaultValue
			}
			current = mapValue.Interface()
		case reflect.Slice, reflect.Array:
			if value.Kind() == reflect.Slice && value.Type().Elem().Kind() == reflect.Uint8 {
				return defaultValue
			}
			idx, err := strconv.Atoi(key)
			if err != nil || idx < 0 || idx >= value.Len() {
				return defaultValue
			}
			current = value.Index(idx).Interface()
		case reflect.Struct:
			normalized, ok := asStringInterfaceMap(value.Interface())
			if !ok || normalized == nil {
				return defaultValue
			}
			next, exists := normalized[key]
			if !exists {
				return defaultValue
			}
			current = next
		default:
			return defaultValue
		}
	}

	return current
}

// asStringInterfaceMap normalizes string-keyed maps into map[string]interface{}.
func asStringInterfaceMap(v interface{}) (map[string]interface{}, bool) {
	value := reflect.ValueOf(v)
	if !value.IsValid() {
		return nil, false
	}
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil, true
		}
		value = value.Elem()
	}
	if value.Kind() == reflect.Map && value.Type().Key().Kind() == reflect.String {
		if value.IsNil() {
			return nil, true
		}
		out := make(map[string]interface{}, value.Len())
		iter := value.MapRange()
		for iter.Next() {
			out[iter.Key().String()] = iter.Value().Interface()
		}
		return out, true
	}
	if value.Kind() == reflect.Struct {
		encoded, err := json.Marshal(value.Interface())
		if err != nil {
			return nil, false
		}
		decoded, err := decodeJSONValue(encoded)
		if err != nil {
			return nil, false
		}
		out, ok := decoded.(map[string]interface{})
		if !ok {
			return nil, false
		}
		return out, true
	}
	return nil, false
}

func isNilValue(v interface{}) bool {
	value := reflect.ValueOf(v)
	if !value.IsValid() {
		return true
	}
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

func asInterfaceSlice(v interface{}) ([]interface{}, bool) {
	value := reflect.ValueOf(v)
	if !value.IsValid() || (value.Kind() != reflect.Slice && value.Kind() != reflect.Array) {
		return nil, false
	}
	if value.Kind() == reflect.Slice && value.Type().Elem().Kind() == reflect.Uint8 {
		return nil, false
	}
	if value.Kind() == reflect.Slice && value.IsNil() {
		return nil, true
	}
	out := make([]interface{}, value.Len())
	for i := range out {
		out[i] = value.Index(i).Interface()
	}
	return out, true
}

// popFirst returns a new slice without the first element.
func popFirst(arr []string) []string {
	if len(arr) <= 1 {
		return nil
	}
	result := make([]string, len(arr)-1)
	copy(result, arr[1:])
	return result
}

// popLast returns a new slice without the last element.
func popLast(arr []string) []string {
	if len(arr) <= 1 {
		return nil
	}
	result := make([]string, len(arr)-1)
	copy(result, arr[:len(arr)-1])
	return result
}

// isDirectReference checks if the reference is direct (does not end with "_").
func isDirectReference(ref []string) bool {
	if len(ref) == 0 {
		return true
	}
	return ref[len(ref)-1] != "_"
}

// canonicalSeed converts a seed to a canonical string representation.
// Strings pass through verbatim; everything else goes through json.Marshal so
// typed structs containing pointer fields don't leak %v memory addresses into
// the seed (which would make staticUUID non-deterministic across processes).
func canonicalSeed(seed interface{}) string {
	switch v := seed.(type) {
	case nil:
		return ""
	case string:
		return v
	}
	if b, err := json.Marshal(seed); err == nil {
		return string(b)
	}
	return fmt.Sprintf("%v", seed)
}

// newUUID generates a new UUID from a seed and current time.
func newUUID(seed interface{}) uuid.UUID {
	now := fmt.Sprintf("%d", time.Now().UnixNano())
	data := canonicalSeed(seed) + now
	return uuid.NewV5(uuid.NamespaceDNS, data)
}

// staticUUID generates a deterministic UUID from a seed (no time component).
func staticUUID(seed interface{}) uuid.UUID {
	return uuid.NewV5(uuid.NamespaceDNS, canonicalSeed(seed))
}

type compiledRegexEntry struct {
	re  *regexp.Regexp
	err error
}

const regexCacheMaxEntries = 256

var (
	regexCacheMu sync.Mutex
	regexCache   = make(map[string]compiledRegexEntry, regexCacheMaxEntries)
)

func compileRegexCached(pattern string) (*regexp.Regexp, error) {
	regexCacheMu.Lock()
	defer regexCacheMu.Unlock()

	if entry, ok := regexCache[pattern]; ok {
		return entry.re, entry.err
	}
	re, err := regexp.Compile(pattern)
	if len(regexCache) == regexCacheMaxEntries {
		regexCache = make(map[string]compiledRegexEntry, regexCacheMaxEntries)
	}
	regexCache[pattern] = compiledRegexEntry{re: re, err: err}
	return re, err
}

// matchName checks if a component name matches a selector pattern.
// Supports wildcards ("*"), exact match, and regex match.
func matchName(name, pattern string) bool {
	if pattern == "*" {
		return true
	}
	if name == pattern {
		return true
	}
	re, err := compileRegexCached(pattern)
	return err == nil && re.MatchString(name)
}

// resolvePath resolves wildcards ("_") in a path against an object.
// Wildcards represent array indices and are resolved to the last available index.
func resolvePath(path []string, obj map[string]interface{}) []string {
	paths := resolvePaths(path, obj)
	if len(paths) == 0 {
		return path
	}
	return paths[len(paths)-1]
}

// resolvePaths resolves wildcards ("_") in a path against an object to concrete paths
// for every matching array element. If the array is absent or empty, or if there are no
// wildcards, it behaves consistently with resolvePath (defaults index to "0" or returns original path).
func resolvePaths(path []string, obj map[string]interface{}) [][]string {
	wildcardIdx := -1
	for i, p := range path {
		if p == "_" {
			wildcardIdx = i
			break
		}
	}

	if wildcardIdx == -1 {
		return [][]string{path}
	}

	prefix := path[:wildcardIdx]
	suffix := path[wildcardIdx+1:]

	val := objectGetNested(obj, prefix, nil)
	arr, ok := asInterfaceSlice(val)

	if !ok || len(arr) == 0 {
		concretePath := make([]string, 0, len(path))
		concretePath = append(concretePath, prefix...)
		concretePath = append(concretePath, "0")
		concretePath = append(concretePath, suffix...)
		return resolvePaths(concretePath, obj)
	}

	var results [][]string
	for i := 0; i < len(arr); i++ {
		concretePath := make([]string, 0, len(path))
		concretePath = append(concretePath, prefix...)
		concretePath = append(concretePath, strconv.Itoa(i))
		concretePath = append(concretePath, suffix...)
		subResolved := resolvePaths(concretePath, obj)
		results = append(results, subResolved...)
	}
	return results
}

// deepEqual does a deep comparison of two interface{} values.
func deepEqual(a, b interface{}) bool {
	return jsonEquivalent(a, b)
}

func jsonEquivalent(a, b interface{}) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	if scalarEquivalent, comparable := jsonScalarEquivalent(a, b); comparable {
		return scalarEquivalent
	}
	aJSON, aErr := json.Marshal(a)
	bJSON, bErr := json.Marshal(b)
	if aErr != nil || bErr != nil {
		return reflect.DeepEqual(a, b)
	}
	aValue, aErr := decodeJSONValue(aJSON)
	bValue, bErr := decodeJSONValue(bJSON)
	if aErr != nil || bErr != nil {
		return reflect.DeepEqual(a, b)
	}
	return jsonValuesEquivalent(aValue, bValue)
}

func decodeJSONValue(data []byte) (interface{}, error) {
	var value interface{}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	err := decoder.Decode(&value)
	return value, err
}

func jsonScalarEquivalent(a, b interface{}) (bool, bool) {
	if a == nil || b == nil {
		return a == nil && b == nil, true
	}
	switch aValue := a.(type) {
	case string:
		bValue, ok := b.(string)
		return ok && aValue == bValue, true
	case bool:
		bValue, ok := b.(bool)
		return ok && aValue == bValue, true
	case json.Number:
		bValue, ok := jsonNumberValue(b)
		if !ok {
			return false, true
		}
		return exactJSONNumbers(string(aValue), bValue), true
	}
	aNumber, aOK := jsonNumberValue(a)
	bNumber, bOK := jsonNumberValue(b)
	if aOK && bOK {
		return exactJSONNumbers(aNumber, bNumber), true
	}
	aKind := reflect.TypeOf(a).Kind()
	bKind := reflect.TypeOf(b).Kind()
	if (aKind == reflect.String || bKind == reflect.String) ||
		(aKind == reflect.Bool || bKind == reflect.Bool) {
		return false, true
	}
	return false, false
}

func jsonNumberValue(v interface{}) (string, bool) {
	if number, ok := v.(json.Number); ok {
		return string(number), true
	}
	value := reflect.ValueOf(v)
	switch value.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(value.Int(), 10), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(value.Uint(), 10), true
	case reflect.Float32:
		encoded, err := json.Marshal(value.Interface())
		return string(encoded), err == nil
	case reflect.Float64:
		encoded, err := json.Marshal(value.Interface())
		return string(encoded), err == nil
	default:
		return "", false
	}
}

func exactJSONNumbers(a, b string) bool {
	aNumber, aOK := new(big.Rat).SetString(a)
	bNumber, bOK := new(big.Rat).SetString(b)
	return aOK && bOK && aNumber.Cmp(bNumber) == 0
}

func jsonValuesEquivalent(a, b interface{}) bool {
	switch aValue := a.(type) {
	case json.Number:
		bValue, ok := b.(json.Number)
		if !ok {
			return false
		}
		aNumber, aOK := new(big.Rat).SetString(string(aValue))
		bNumber, bOK := new(big.Rat).SetString(string(bValue))
		return aOK && bOK && aNumber.Cmp(bNumber) == 0
	case []interface{}:
		bValue, ok := b.([]interface{})
		if !ok || len(aValue) != len(bValue) {
			return false
		}
		for i := range aValue {
			if !jsonValuesEquivalent(aValue[i], bValue[i]) {
				return false
			}
		}
		return true
	case map[string]interface{}:
		bValue, ok := b.(map[string]interface{})
		if !ok || len(aValue) != len(bValue) {
			return false
		}
		for key, aMember := range aValue {
			bMember, ok := bValue[key]
			if !ok || !jsonValuesEquivalent(aMember, bMember) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(a, b)
	}
}

// uuidFromString parses a UUID from a string, returning zero UUID on error.
func uuidFromString(s string) (uuid.UUID, error) {
	return uuid.FromString(s)
}

// deepCopyDesign creates a deep copy of a PatternFile via JSON round-trip.
func deepCopyDesign(design *pattern.PatternFile) *pattern.PatternFile {
	data, err := json.Marshal(design)
	if err != nil {
		return design
	}
	var cp pattern.PatternFile
	if err := json.Unmarshal(data, &cp); err != nil {
		return design
	}
	return &cp
}

// deepCopyRelDef creates a deep copy of a RelationshipDefinition via JSON round-trip.
func deepCopyRelDef(rel *relationship.RelationshipDefinition) *relationship.RelationshipDefinition {
	data, err := json.Marshal(rel)
	if err != nil {
		return rel
	}
	var cp relationship.RelationshipDefinition
	if err := json.Unmarshal(data, &cp); err != nil {
		return rel
	}
	return &cp
}

// Relationship status constants. Uses schema-defined values where available.
const (
	StatusApproved   = string(relationship.Approved)
	StatusDeleted    = string(relationship.Deleted)
	StatusPending    = string(relationship.Pending)
	StatusIdentified = "identified"
)

// getRelStatus returns the status string of a relationship, or empty if nil.
func getRelStatus(rel *relationship.RelationshipDefinition) string {
	if rel.Status == nil {
		return ""
	}
	return string(*rel.Status)
}

// setRelStatus sets the status on a relationship.
func setRelStatus(rel *relationship.RelationshipDefinition, status string) {
	s := relationship.RelationshipDefinitionStatus(status)
	rel.Status = &s
}

// getModelsInDesign extracts unique model names from design components.
// Checks both ModelReference.Name and Model.Name for compatibility with
// designs that may only have one or the other populated.
func getModelsInDesign(design *pattern.PatternFile) []string {
	seen := make(map[string]bool)
	var names []string
	for _, comp := range design.Components {
		name := comp.ModelReference.Name
		if name == "" && comp.Model != nil {
			name = comp.Model.Name
		}
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	return names
}

// filterRelationshipsInScope filters relationships to those matching models in the design.
func filterRelationshipsInScope(
	allRels []*relationship.RelationshipDefinition,
	modelNames []string,
	design *pattern.PatternFile,
) []*relationship.RelationshipDefinition {
	modelSet := make(map[string]bool, len(modelNames))
	for _, name := range modelNames {
		modelSet[name] = true
	}

	var layerPrefs map[string]interface{}
	if design.Preferences != nil {
		if layers, ok := design.Preferences.Layers["relationships"]; ok {
			if m, ok := layers.(map[string]interface{}); ok {
				layerPrefs = m
			}
		}
	}

	var result []*relationship.RelationshipDefinition
	for _, rel := range allRels {
		if !modelSet[rel.Model.Name] {
			continue
		}
		if layerPrefs != nil {
			key := strings.ToLower(string(rel.Kind)) + "-" + strings.ToLower(rel.RelationshipType) + "-" + strings.ToLower(rel.SubType)
			if v, exists := layerPrefs[key]; exists {
				if b, ok := v.(bool); ok && !b {
					continue
				}
			}
		}
		result = append(result, rel)
	}
	return result
}

// toGenericMap converts any struct to a map[string]interface{} via JSON round-trip.
func toGenericMap(v interface{}) (map[string]interface{}, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var result map[string]interface{}
	err = json.Unmarshal(data, &result)
	return result, err
}
