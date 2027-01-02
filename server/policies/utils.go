package policies

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Masterminds/semver/v3"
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
		switch m := current.(type) {
		case map[string]interface{}:
			val, ok := m[key]
			if !ok {
				return defaultValue
			}
			current = val
		case map[string]string:
			val, ok := m[key]
			if !ok {
				return defaultValue
			}
			current = val
		case []interface{}:
			idx, err := strconv.Atoi(key)
			if err != nil || idx < 0 || idx >= len(m) {
				return defaultValue
			}
			current = m[idx]
		case []string:
			idx, err := strconv.Atoi(key)
			if err != nil || idx < 0 || idx >= len(m) {
				return defaultValue
			}
			current = m[idx]
		default:
			return defaultValue
		}
	}

	return current
}

// asStringInterfaceMap normalizes string-keyed maps (such as map[string]string
// from unmarshaled or meshsync-constructed configs) into map[string]interface{}.
func asStringInterfaceMap(v interface{}) (map[string]interface{}, bool) {
	switch m := v.(type) {
	case map[string]interface{}:
		return m, true
	case map[string]string:
		out := make(map[string]interface{}, len(m))
		for k, val := range m {
			out[k] = val
		}
		return out, true
	default:
		return nil, false
	}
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
	if rv := reflect.ValueOf(seed); rv.IsValid() && rv.Kind() == reflect.String {
		if _, ok := seed.(json.Marshaler); !ok {
			return rv.String()
		}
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
	arr, ok := val.([]interface{})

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
	return reflect.DeepEqual(a, b)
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

// newestRegisteredVersions returns the newest version of each model in modelSet
// among allRels. The registry can hold several versions of a model, and each
// version's copy of a relationship would otherwise be identified again.
func newestRegisteredVersions(allRels []*relationship.RelationshipDefinition, modelSet map[string]bool) map[string]string {
	newest := make(map[string]string, len(modelSet))
	for _, rel := range allRels {
		name := rel.Model.Name
		if !modelSet[name] {
			continue
		}
		version := rel.Model.Model.Version
		if current, ok := newest[name]; !ok || versionLess(current, version) {
			newest[name] = version
		}
	}
	return newest
}

// versionLess orders model versions by semver precedence. Versions that are not
// semver rank below all that are, and string order breaks the remaining ties.
// The order can differ from MeshKit's GetAllVersionDirsSortedDesc, which picks the
// version to seed but does not export its comparator. MeshKit compares numbers that
// semver does not, so it ranks "1.21.0-beta10" above "1.21.0-beta9" and "v0.9.8.4"
// above "v0.9.8".
func versionLess(a, b string) bool {
	if a == b {
		return false
	}
	va, vb := strictVersion(a), strictVersion(b)
	switch {
	case va != nil && vb != nil:
		if c := va.Compare(vb); c != 0 {
			return c < 0
		}
		return a < b
	case va != nil:
		return false
	case vb != nil:
		return true
	default:
		return a < b
	}
}

// semverPattern is strict semver with an optional leading "v". Capping numeric
// identifiers at 18 digits keeps each one within 64 bits, so the semver package
// compares prerelease numbers as numbers instead of falling back to string order.
var semverPattern = regexp.MustCompile(`^v?(0|[1-9][0-9]{0,17})\.(0|[1-9][0-9]{0,17})\.(0|[1-9][0-9]{0,17})` +
	`(-(0|[1-9][0-9]{0,17}|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*)(\.(0|[1-9][0-9]{0,17}|[0-9]*[a-zA-Z-][0-9a-zA-Z-]*))*)?` +
	`(\+[0-9a-zA-Z-]+(\.[0-9a-zA-Z-]+)*)?$`)

func strictVersion(v string) *semver.Version {
	if !semverPattern.MatchString(v) {
		return nil
	}
	sv, err := semver.StrictNewVersion(strings.TrimPrefix(v, "v"))
	if err != nil {
		return nil
	}
	return sv
}

// filterRelationshipsInScope filters relationships to those of the newest registered
// version of each model in the design, minus categories disabled in the design preferences.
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

	newest := newestRegisteredVersions(allRels, modelSet)

	var result []*relationship.RelationshipDefinition
	for _, rel := range allRels {
		if !modelSet[rel.Model.Name] || rel.Model.Model.Version != newest[rel.Model.Name] {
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
