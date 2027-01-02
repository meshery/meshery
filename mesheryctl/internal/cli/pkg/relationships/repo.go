// # Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package relationships

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	meshkitutils "github.com/meshery/meshkit/utils"
	_rel "github.com/meshery/schemas/models/v1beta3/relationship"
)

// CommittedRelationship captures flattened metadata extracted from a committed
// relationship definition JSON file under models/.
type CommittedRelationship struct {
	Model              string
	Version            string
	Kind               string
	Type               string
	SubType            string
	SchemaVersion      string
	Description        string
	Styles             string
	EvalPolicy         string
	SelectorsDenyFrom  string
	SelectorsDenyTo    string
	SelectorsAllowFrom string
	SelectorsAllowTo   string
	Selector           string
	Filename           string
	CompleteDefinition string
	IsAnnotation       string
	Status             string
	PublishToRegistry  string
	RelativePath       string
}

// ToRelationshipCSV converts a committed repo relationship into the
// meshkit RelationshipCSV representation consumed by docs/website publishers.
func (r CommittedRelationship) ToRelationshipCSV() meshkitRegistryUtils.RelationshipCSV {
	return meshkitRegistryUtils.RelationshipCSV{
		Model:             r.Model,
		Version:           r.Version,
		KIND:              r.Kind,
		Type:              r.Type,
		SubType:           r.SubType,
		Status:            r.Status,
		PublishToRegistry: r.PublishToRegistry,
		Description:       r.Description,
		IsAnnotation:      r.IsAnnotation,
		Styles:            r.Styles,
		EvalPolicy:        r.EvalPolicy,
		Selector:          r.Selector,
		Filename:          r.Filename,
	}
}

// LoadLatestCommittedRelationships scans modelsDir and loads relationship
// definitions from the newest version directory of each model (as ordered by
// meshkit's GetAllVersionDirsSortedDesc) so historical model versions do not
// duplicate entries in docs and website output.
func LoadLatestCommittedRelationships(modelsDir, modelFilter string) ([]CommittedRelationship, error) {
	info, err := os.Stat(modelsDir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("models path %q is not a directory", modelsDir)
	}

	modelEntries, err := os.ReadDir(modelsDir)
	if err != nil {
		return nil, err
	}

	modelFilter = strings.TrimSpace(modelFilter)
	var records []CommittedRelationship

	for _, modelEntry := range modelEntries {
		if !modelEntry.IsDir() {
			continue
		}
		dirModelName := modelEntry.Name()
		if modelFilter != "" && !strings.EqualFold(strings.TrimSpace(dirModelName), modelFilter) {
			continue
		}

		modelPath := filepath.Join(modelsDir, dirModelName)
		versionRecords, err := loadLatestRelationshipsForModel(modelsDir, modelPath, dirModelName, modelFilter)
		if err != nil {
			return nil, fmt.Errorf("load relationships for model %s: %w", dirModelName, err)
		}
		records = append(records, versionRecords...)
	}

	sort.Slice(records, func(i, j int) bool {
		if records[i].Model != records[j].Model {
			return records[i].Model < records[j].Model
		}
		if records[i].Version != records[j].Version {
			return records[i].Version < records[j].Version
		}
		if records[i].Filename != records[j].Filename {
			return records[i].Filename < records[j].Filename
		}
		return records[i].RelativePath < records[j].RelativePath
	})

	return records, nil
}

// loadLatestRelationshipsForModel iterates version directories of modelPath
// from newest to oldest (via meshkit's GetAllVersionDirsSortedDesc) and returns
// the relationships from the newest version directory that actually contains
// relationship definitions. This avoids duplicating entries across historical
// versions while preventing silent drops when a newly added version directory
// has no relationships yet.
func loadLatestRelationshipsForModel(modelsDir, modelPath, dirModelName, modelFilter string) ([]CommittedRelationship, error) {
	entries, err := os.ReadDir(modelPath)
	if err != nil {
		return nil, err
	}
	hasSubdir := false
	for _, entry := range entries {
		if entry.IsDir() {
			hasSubdir = true
			break
		}
	}
	if !hasSubdir {
		return nil, nil
	}

	dirs, err := meshkitutils.GetAllVersionDirsSortedDesc(modelPath)
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 {
		return nil, nil
	}

	newestKinds, hasNewestComponents, err := loadVersionComponentKinds(dirs[0])
	if err != nil {
		return nil, err
	}

	for idx, versionDir := range dirs {
		versionName := filepath.Base(versionDir)
		versionRecords, err := loadRelationshipsInVersionDir(modelsDir, versionDir, dirModelName, versionName, modelFilter)
		if err != nil {
			return nil, err
		}
		if len(versionRecords) == 0 {
			continue
		}
		if idx == 0 || !hasNewestComponents {
			return versionRecords, nil
		}

		// When falling back to an older version, exclude relationships that
		// reference component kinds removed from the newest version so
		// carry-forward exclusions are not undone in publish/docs output.
		olderKinds, hasOlderComponents, err := loadVersionComponentKinds(versionDir)
		if err != nil {
			return nil, err
		}
		if !hasOlderComponents {
			return versionRecords, nil
		}
		compatible := filterCompatibleHistoricalRelationships(versionRecords, dirModelName, olderKinds, newestKinds)
		return compatible, nil
	}
	return nil, nil
}

func loadVersionComponentKinds(versionDir string) (map[string]struct{}, bool, error) {
	kinds := make(map[string]struct{})
	foundDir := false
	err := filepath.WalkDir(versionDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == "components" {
				foundDir = true
			}
			return nil
		}
		if filepath.Base(filepath.Dir(path)) != "components" || !strings.EqualFold(filepath.Ext(d.Name()), ".json") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var comp struct {
			Component struct {
				Kind string `json:"kind"`
			} `json:"component"`
		}
		if err := json.Unmarshal(data, &comp); err != nil {
			return err
		}
		kind := strings.TrimSpace(comp.Component.Kind)
		if kind == "" {
			kind = strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
		}
		if kind != "" {
			kinds[kind] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return kinds, foundDir, nil
}

// MissingKindsFromModel reports the component kinds referenced in a
// relationship's allow selectors (including nested match.from / match.to
// selectors) that existed in previousKinds for modelName and are absent from
// componentKinds. Deny selectors are ignored because removing a denied kind
// does not invalidate allowed matches.
func MissingKindsFromModel(data []byte, modelName string, previousKinds, componentKinds map[string]struct{}) ([]string, error) {
	var relationship struct {
		Selectors []struct {
			Allow struct {
				From []selectorEndpoint `json:"from"`
				To   []selectorEndpoint `json:"to"`
			} `json:"allow"`
		} `json:"selectors"`
	}
	if err := json.Unmarshal(data, &relationship); err != nil {
		return nil, fmt.Errorf("decode relationship: %w", err)
	}

	missing := make(map[string]struct{})
	checkKind := func(endpoint selectorEndpoint) {
		// Kinds absent from the previous version, such as "self", are not
		// component kinds this model could have dropped.
		if endpoint.Kind == "" || endpoint.Kind == "*" || (endpoint.Model.Name != "" && !strings.EqualFold(endpoint.Model.Name, modelName)) {
			return
		}
		if _, existed := previousKinds[endpoint.Kind]; !existed {
			return
		}
		if _, exists := componentKinds[endpoint.Kind]; !exists {
			missing[endpoint.Kind] = struct{}{}
		}
	}
	for _, selector := range relationship.Selectors {
		for _, group := range [][]selectorEndpoint{selector.Allow.From, selector.Allow.To} {
			for _, endpoint := range group {
				checkKind(endpoint)
				for _, matched := range endpoint.Match.From {
					checkKind(matched)
				}
				for _, matched := range endpoint.Match.To {
					checkKind(matched)
				}
			}
		}
	}

	kinds := make([]string, 0, len(missing))
	for kind := range missing {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	return kinds, nil
}

type selectorEndpoint struct {
	Kind  string `json:"kind"`
	Model struct {
		Name string `json:"name"`
	} `json:"model"`
	Match struct {
		From []selectorEndpoint `json:"from"`
		To   []selectorEndpoint `json:"to"`
	} `json:"match"`
}

func filterCompatibleHistoricalRelationships(records []CommittedRelationship, modelName string, olderKinds, newestKinds map[string]struct{}) []CommittedRelationship {
	compatible := make([]CommittedRelationship, 0, len(records))
	for _, rec := range records {
		missing, err := MissingKindsFromModel([]byte(rec.CompleteDefinition), modelName, olderKinds, newestKinds)
		if err != nil || len(missing) == 0 {
			compatible = append(compatible, rec)
		}
	}
	return compatible
}

func loadRelationshipsInVersionDir(modelsDir, versionDir, fallbackModel, fallbackVersion, modelFilter string) ([]CommittedRelationship, error) {
	var records []CommittedRelationship
	walkErr := filepath.WalkDir(versionDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), ".json") {
			return nil
		}
		if filepath.Base(filepath.Dir(path)) != "relationships" {
			return nil
		}

		relPath, err := filepath.Rel(modelsDir, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}

		rec, err := ParseRelationshipDefinition(data, fallbackModel, fallbackVersion, relPath)
		if err != nil {
			return err
		}
		if modelFilter != "" && !strings.EqualFold(strings.TrimSpace(rec.Model), modelFilter) {
			return nil
		}
		records = append(records, rec)
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}
	return records, nil
}

// ParseRelationshipDefinition parses a single committed relationship JSON file
// into a CommittedRelationship while preserving raw JSON fields (styles,
// selectors, and compacted complete definition).
func ParseRelationshipDefinition(data []byte, fallbackModel, fallbackVersion, relPath string) (CommittedRelationship, error) {
	var def _rel.RelationshipDefinition
	if err := json.Unmarshal(data, &def); err != nil {
		return CommittedRelationship{}, fmt.Errorf("parse relationship %s: %w", relPath, err)
	}

	modelName := strings.TrimSpace(def.Model.Name)
	if modelName == "" {
		modelName = strings.TrimSpace(fallbackModel)
	}
	if modelName == "" {
		return CommittedRelationship{}, fmt.Errorf("relationship %s is missing model.name", relPath)
	}

	modelVersion := strings.TrimSpace(def.Model.Model.Version)
	if modelVersion == "" {
		modelVersion = strings.TrimSpace(fallbackVersion)
	}

	status := ""
	if def.Status != nil {
		status = strings.TrimSpace(string(*def.Status))
	}
	publishToRegistry := "true"
	if strings.EqualFold(status, "disabled") || strings.EqualFold(status, "deleted") || strings.EqualFold(status, "ignored") {
		publishToRegistry = "false"
	}

	evalPolicy := ""
	if def.EvaluationQuery != nil {
		evalPolicy = *def.EvaluationQuery
	}

	description := ""
	isAnnotation := "false"
	if def.RelationshipMetadata != nil {
		if def.RelationshipMetadata.Description != nil {
			description = *def.RelationshipMetadata.Description
		}
		if def.RelationshipMetadata.IsAnnotation != nil {
			isAnnotation = strconv.FormatBool(*def.RelationshipMetadata.IsAnnotation)
		}
	}

	rawFields := extractRawFields(data)

	return CommittedRelationship{
		Model:              modelName,
		Version:            modelVersion,
		Kind:               strings.TrimSpace(string(def.Kind)),
		Type:               strings.TrimSpace(def.RelationshipType),
		SubType:            strings.TrimSpace(def.SubType),
		SchemaVersion:      strings.TrimSpace(string(def.SchemaVersion)),
		Description:        description,
		Styles:             rawFields.styles,
		EvalPolicy:         evalPolicy,
		SelectorsDenyFrom:  rawFields.denyFrom,
		SelectorsDenyTo:    rawFields.denyTo,
		SelectorsAllowFrom: rawFields.allowFrom,
		SelectorsAllowTo:   rawFields.allowTo,
		Selector:           rawFields.selectors,
		Filename:           filepath.Base(filepath.ToSlash(relPath)),
		CompleteDefinition: rawFields.completeDefinition,
		IsAnnotation:       isAnnotation,
		Status:             status,
		PublishToRegistry:  publishToRegistry,
		RelativePath:       filepath.ToSlash(relPath),
	}, nil
}

type rawJSONFields struct {
	selectors          string
	styles             string
	allowFrom          string
	allowTo            string
	denyFrom           string
	denyTo             string
	completeDefinition string
}

func extractRawFields(data []byte) rawJSONFields {
	var fields rawJSONFields
	fields.completeDefinition = compactJSONBytes(data)

	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return fields
	}

	if rawMeta, ok := top["metadata"]; ok && isNonNullJSON(rawMeta) {
		var meta map[string]json.RawMessage
		if err := json.Unmarshal(rawMeta, &meta); err == nil {
			if rawStyles, ok := meta["styles"]; ok && isNonNullJSON(rawStyles) {
				fields.styles = compactJSONBytes(rawStyles)
			}
		}
	}

	rawSelectors, ok := top["selectors"]
	if !ok || !isNonNullJSON(rawSelectors) {
		return fields
	}
	fields.selectors = compactJSONBytes(rawSelectors)

	var selectorSet []struct {
		Allow *struct {
			From []json.RawMessage `json:"from"`
			To   []json.RawMessage `json:"to"`
		} `json:"allow"`
		Deny *struct {
			From []json.RawMessage `json:"from"`
			To   []json.RawMessage `json:"to"`
		} `json:"deny"`
	}
	if err := json.Unmarshal(rawSelectors, &selectorSet); err != nil {
		return fields
	}

	var allowFrom, allowTo, denyFrom, denyTo []json.RawMessage
	for _, sel := range selectorSet {
		if sel.Allow != nil {
			allowFrom = append(allowFrom, sel.Allow.From...)
			allowTo = append(allowTo, sel.Allow.To...)
		}
		if sel.Deny != nil {
			denyFrom = append(denyFrom, sel.Deny.From...)
			denyTo = append(denyTo, sel.Deny.To...)
		}
	}
	fields.allowFrom = marshalCompactedArray(allowFrom)
	fields.allowTo = marshalCompactedArray(allowTo)
	fields.denyFrom = marshalCompactedArray(denyFrom)
	fields.denyTo = marshalCompactedArray(denyTo)
	return fields
}

func marshalCompactedArray(items []json.RawMessage) string {
	if len(items) == 0 {
		return ""
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		if isNonNullJSON(item) {
			parts = append(parts, compactJSONBytes(item))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func compactJSONBytes(raw []byte) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, trimmed); err != nil {
		return string(trimmed)
	}
	return buf.String()
}

func isNonNullJSON(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}
