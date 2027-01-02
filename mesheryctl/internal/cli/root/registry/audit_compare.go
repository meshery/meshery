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

package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/meshery/meshkit/encoding"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	"github.com/meshery/meshkit/schema"
	mutils "github.com/meshery/meshkit/utils"
	_rel "github.com/meshery/schemas/models/v1alpha3/relationship"
	comp "github.com/meshery/schemas/models/v1beta3/component"
)

var auditModelFieldPaths = []string{
	"name",
	"displayName",
	"category.name",
	"subCategory",
	"description",
	"status",
	"registrant.kind",
	"metadata.shape",
	"metadata.primaryColor",
	"metadata.secondaryColor",
	"metadata.styleOverrides",
	"metadata.capabilities",
	"metadata.isAnnotation",
	"metadata.svgColor",
	"metadata.svgWhite",
	"metadata.svgComplete",
}

var auditRelationshipFieldPaths = []string{
	"kind",
	"type",
	"subType",
	"status",
	"evaluationQuery",
	"metadata.description",
	"metadata.isAnnotation",
	"metadata.styles",
	"selectors",
}

// auditModelFieldColumns maps a compared model field to the spreadsheet column
// that controls it. Fields without a column (for example the model name) cannot
// be synced by rewriting cells.
var auditModelFieldColumns = map[string]string{
	"displayName":             "modelDisplayName",
	"category.name":           "category",
	"subCategory":             "subCategory",
	"description":             "description",
	"status":                  "publishToRegistry",
	"registrant.kind":         "registrant",
	"metadata.shape":          "shape",
	"metadata.primaryColor":   "primaryColor",
	"metadata.secondaryColor": "secondaryColor",
	"metadata.styleOverrides": "styleOverrides",
	"metadata.capabilities":   "capabilities",
	"metadata.isAnnotation":   "isAnnotation",
	"metadata.svgColor":       "svgColor",
	"metadata.svgWhite":       "svgWhite",
	"metadata.svgComplete":    "svgComplete",
}

var auditComponentFieldColumns = map[string]string{
	"description":           "description",
	"status":                "status",
	"component.schema":      "schema",
	"component.version":     "version",
	"metadata.genealogy":    "genealogy",
	"metadata.isAnnotation": "isAnnotation",
}

var auditRelationshipFieldColumns = map[string]string{
	"kind":                  "kind",
	"type":                  "type",
	"subType":               "subType",
	"status":                "status",
	"evaluationQuery":       "evalPolicy",
	"metadata.description":  "metadata.description",
	"metadata.isAnnotation": "metadata.isAnnotation",
	"metadata.styles":       "metadata.styles",
	"selectors":             "selector",
}

// auditCompareResult is the outcome of comparing one repository file with the
// definition derived from a spreadsheet row.
type auditCompareResult struct {
	missing bool
	diffs   []auditFieldDiff
	message string
}

func auditFull(src *auditSource, modelsDir, modelFilter string) []auditEntry {
	entries := make([]auditEntry, 0)
	entries = append(entries, auditFullModels(src, modelsDir, modelFilter)...)
	entries = append(entries, auditFullComponents(src, modelsDir, modelFilter)...)
	entries = append(entries, auditFullRelationships(src, modelsDir, modelFilter)...)
	return entries
}

func auditFullModels(src *auditSource, modelsDir, modelFilter string) []auditEntry {
	var entries []auditEntry
	for _, modelCSV := range src.models {
		row := src.modelRows.next(auditModelKey(modelCSV.Model))
		if strings.TrimSpace(modelCSV.Model) == "" {
			continue
		}
		if modelFilter != "" && modelCSV.Model != modelFilter {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(modelCSV.PublishToRegistry), "true") {
			continue
		}
		sheetRow := auditRowNumber(row)
		modelDir := filepath.Join(modelsDir, modelCSV.Model)
		versions, err := auditModelVersions(modelDir, auditCoreVersion(modelCSV))
		if err != nil {
			entries = append(entries, auditEntry{
				Kind:     auditKindModel,
				Model:    modelCSV.Model,
				Name:     modelCSV.ModelDisplayName,
				Path:     auditRepoPath(modelsDir, modelDir),
				SheetRow: sheetRow,
				Status:   auditStatusMissingInRepo,
				Message:  "model directory is not present in the repository",
			})
			continue
		}
		if len(versions) == 0 {
			entries = append(entries, auditEntry{
				Kind:     auditKindModel,
				Model:    modelCSV.Model,
				Name:     modelCSV.ModelDisplayName,
				Path:     auditRepoPath(modelsDir, modelDir),
				SheetRow: sheetRow,
				Status:   auditStatusMissingInRepo,
				Message:  "no model versions found in the repository",
			})
			continue
		}
		for _, version := range versions {
			filePath := filepath.Join(modelDir, version, "v1.0.0", "model.json")
			result := auditCompareModel(modelCSV, version, filePath)
			entries = append(entries, auditEntryForCompare(
				auditKindModel, modelCSV.Model, version, modelCSV.ModelDisplayName,
				auditRepoPath(modelsDir, filePath), sheetRow, result,
			))
		}
	}
	return entries
}

func auditFullComponents(src *auditSource, modelsDir, modelFilter string) []auditEntry {
	var entries []auditEntry
	coreVersions := auditModelCoreVersions(src.models)
	published := auditPublishedModelRegistrants(src)

	registrants := make([]string, 0, len(src.components))
	for registrant := range src.components {
		registrants = append(registrants, registrant)
	}
	sort.Strings(registrants)

	for _, registrant := range registrants {
		models := src.components[registrant]
		modelNames := make([]string, 0, len(models))
		for modelName := range models {
			modelNames = append(modelNames, modelName)
		}
		sort.Strings(modelNames)

		for _, modelName := range modelNames {
			if !published[strings.TrimSpace(modelName)][auditRegistrantKey(registrant)] {
				continue
			}
			for _, componentCSV := range models[modelName] {
				row := src.componentRows.next(auditComponentKey(componentCSV.Model, componentCSV.Component))
				if strings.TrimSpace(componentCSV.Model) == "" || strings.TrimSpace(componentCSV.Component) == "" {
					continue
				}
				if modelFilter != "" && componentCSV.Model != modelFilter {
					continue
				}
				sheetRow := auditRowNumber(row)
				modelDir := filepath.Join(modelsDir, componentCSV.Model)
				versions, err := auditModelVersions(modelDir, coreVersions[strings.TrimSpace(componentCSV.Model)])
				if err != nil {
					entries = append(entries, auditEntry{
						Kind:     auditKindComponent,
						Model:    componentCSV.Model,
						Name:     componentCSV.Component,
						Path:     auditRepoPath(modelsDir, modelDir),
						SheetRow: sheetRow,
						Status:   auditStatusMissingInRepo,
						Message:  "model directory is not present in the repository",
					})
					continue
				}
				if len(versions) == 0 {
					entries = append(entries, auditEntry{
						Kind:     auditKindComponent,
						Model:    componentCSV.Model,
						Name:     componentCSV.Component,
						Path:     auditRepoPath(modelsDir, modelDir),
						SheetRow: sheetRow,
						Status:   auditStatusMissingInRepo,
						Message:  "no model versions found in the repository",
					})
					continue
				}
				found := false
				for _, version := range versions {
					filePath := filepath.Join(modelDir, version, "v1.0.0", "components", componentCSV.Component+".json")
					if !auditFileExists(filePath) {
						continue
					}
					found = true
					result := auditCompareComponent(componentCSV, filePath)
					entries = append(entries, auditEntryForCompare(
						auditKindComponent, componentCSV.Model, version, componentCSV.Component,
						auditRepoPath(modelsDir, filePath), sheetRow, result,
					))
				}
				if !found {
					entries = append(entries, auditEntry{
						Kind:     auditKindComponent,
						Model:    componentCSV.Model,
						Name:     componentCSV.Component,
						Path:     auditRepoPath(modelsDir, modelDir),
						SheetRow: sheetRow,
						Status:   auditStatusMissingInRepo,
						Message:  "component file is not present in any model version in the repository",
					})
				}
			}
		}
	}
	return entries
}

func auditRegistrantKey(registrant string) string {
	return strings.ToLower(strings.Join(strings.Fields(registrant), ""))
}

func auditPublishedModelRegistrants(src *auditSource) map[string]map[string]bool {
	published := make(map[string]map[string]bool)
	for _, modelCSV := range src.models {
		if !strings.EqualFold(strings.TrimSpace(modelCSV.PublishToRegistry), "true") {
			continue
		}
		model := strings.TrimSpace(modelCSV.Model)
		if model == "" {
			continue
		}
		if published[model] == nil {
			published[model] = make(map[string]bool)
		}
		published[model][auditRegistrantKey(modelCSV.Registrant)] = true
	}
	return published
}

// publishedModelRegistrant returns the normalized registrant of the published
// model row backing a model directory. Component rows from other registrants
// under the same model are not generated for that model and must be ignored.
func (s *auditSource) publishedModelRegistrant(model string) string {
	model = strings.TrimSpace(model)
	for _, modelCSV := range s.models {
		if strings.TrimSpace(modelCSV.Model) != model {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(modelCSV.PublishToRegistry), "true") {
			continue
		}
		if registrant := auditRegistrantKey(modelCSV.Registrant); registrant != "" {
			return registrant
		}
	}
	return ""
}

func (s *auditSource) componentRowsForPublished(model string, rows []*auditSheetRow) []*auditSheetRow {
	preferred := s.publishedModelRegistrant(model)
	if preferred == "" || s.componentSheet == nil {
		// A component is owned by the registrant of its published model row.
		// Without a published model row there is no owner to match, so never
		// fall back to another registrant's component rows.
		return nil
	}
	matched := make([]*auditSheetRow, 0, len(rows))
	for _, row := range rows {
		if auditRegistrantKey(s.componentSheet.rowValue(row, "registrant")) == preferred {
			matched = append(matched, row)
		}
	}
	return matched
}

func auditFullRelationships(src *auditSource, modelsDir, modelFilter string) []auditEntry {
	var entries []auditEntry
	for _, relationshipCSV := range src.relationships {
		row := src.relationshipRows.next(auditRelationshipKey(relationshipCSV.Model, auditRelationshipFilename(relationshipCSV.Filename)))
		if strings.TrimSpace(relationshipCSV.Model) == "" {
			continue
		}
		if modelFilter != "" && relationshipCSV.Model != modelFilter {
			continue
		}
		filename := auditRelationshipFilename(relationshipCSV.Filename)
		if filename == "" || !auditRelationshipPublishedCSV(relationshipCSV) {
			continue
		}
		sheetRow := auditRowNumber(row)
		version := strings.TrimSpace(relationshipCSV.Version)
		versions := []string{version}
		if version == "*" {
			modelDir := filepath.Join(modelsDir, relationshipCSV.Model)
			dirs, err := auditModelVersions(modelDir, "")
			if err != nil {
				entries = append(entries, auditEntry{
					Kind:     auditKindRelationship,
					Model:    relationshipCSV.Model,
					Version:  "*",
					Name:     filename,
					Path:     auditRepoPath(modelsDir, modelDir),
					SheetRow: sheetRow,
					Status:   auditStatusMissingInRepo,
					Message:  "model directory is not present in the repository",
				})
				continue
			}
			if len(dirs) == 0 {
				entries = append(entries, auditEntry{
					Kind:     auditKindRelationship,
					Model:    relationshipCSV.Model,
					Version:  "*",
					Name:     filename,
					Path:     auditRepoPath(modelsDir, modelDir),
					SheetRow: sheetRow,
					Status:   auditStatusMissingInRepo,
					Message:  "no model versions found in the repository",
				})
				continue
			}
			versions = dirs
		}

		for _, resolvedVersion := range versions {
			filePath := filepath.Join(modelsDir, relationshipCSV.Model, resolvedVersion, "v1.0.0", "relationships", filename)
			result := auditCompareRelationship(relationshipCSV, resolvedVersion, filePath)
			entries = append(entries, auditEntryForCompare(
				auditKindRelationship, relationshipCSV.Model, resolvedVersion, filename,
				auditRepoPath(modelsDir, filePath), sheetRow, result,
			))
		}
	}
	return entries
}

func auditChangedFiles(src *auditSource, modelsDir string, changed []string, modelFilter string) []auditEntry {
	entries := make([]auditEntry, 0, len(changed))
	for _, repoPath := range changed {
		target, ok := parseAuditChangedPath(repoPath)
		if !ok {
			continue
		}
		if modelFilter != "" && target.model != modelFilter {
			continue
		}
		relative := strings.TrimPrefix(repoPath, "models/")
		diskPath := filepath.Join(modelsDir, filepath.FromSlash(relative))
		exists := auditFileExists(diskPath)

		switch target.kind {
		case auditKindModel:
			rows := filterPublishedAuditModelRows(src.modelSheet, src.modelRows.all(auditModelKey(target.model)))
			models := matchingAuditModelCSVs(src.models, target.model)
			if len(rows) == 0 && len(models) == 0 {
				if exists {
					entries = append(entries, auditNotInSpreadsheetEntry(target, repoPath, "no spreadsheet row matches this model"))
				}
				continue
			}
			if len(models) == 0 {
				for _, row := range rows {
					entries = append(entries, auditOutOfSyncEntry(target, repoPath, row.Row, "spreadsheet row could not be parsed as a model definition"))
				}
				continue
			}
			for i, modelCSV := range models {
				sheetRow := 0
				if i < len(rows) {
					sheetRow = rows[i].Row
				}
				result := auditCompareModel(modelCSV, target.version, diskPath)
				entries = append(entries, auditEntryForCompare(
					auditKindModel, target.model, target.version, modelCSV.ModelDisplayName,
					repoPath, sheetRow, result,
				))
			}
			for _, row := range rows[minAuditInt(len(rows), len(models)):] {
				entries = append(entries, auditOutOfSyncEntry(target, repoPath, row.Row, "spreadsheet row could not be parsed as a model definition"))
			}

		case auditKindComponent:
			rows := src.componentRowsForPublished(target.model, src.componentRows.all(auditComponentKey(target.model, target.name)))
			components := matchingAuditComponentCSVs(src, target.model, target.name)
			if len(rows) == 0 && len(components) == 0 {
				if exists {
					entries = append(entries, auditNotInSpreadsheetEntry(target, repoPath, "no spreadsheet row matches this component"))
				}
				continue
			}
			if len(components) == 0 {
				for _, row := range rows {
					entries = append(entries, auditOutOfSyncEntry(target, repoPath, row.Row, "spreadsheet row could not be parsed as a component definition"))
				}
				continue
			}
			for i, componentCSV := range components {
				sheetRow := 0
				if i < len(rows) {
					sheetRow = rows[i].Row
				}
				result := auditCompareComponent(componentCSV, diskPath)
				entries = append(entries, auditEntryForCompare(
					auditKindComponent, target.model, target.version, target.name,
					repoPath, sheetRow, result,
				))
			}
			for _, row := range rows[minAuditInt(len(rows), len(components)):] {
				entries = append(entries, auditOutOfSyncEntry(target, repoPath, row.Row, "spreadsheet row could not be parsed as a component definition"))
			}

		case auditKindRelationship:
			rows := matchingAuditRelationshipRows(src.relationshipSheet, src.relationshipRows.all(auditRelationshipKey(target.model, target.name)), target.version)
			relationships := matchingAuditRelationshipCSVs(src.relationships, target.model, target.name, target.version)
			if len(rows) == 0 && len(relationships) == 0 {
				if exists {
					entries = append(entries, auditNotInSpreadsheetEntry(target, repoPath, "no published spreadsheet row matches this relationship version"))
				}
				continue
			}
			if len(relationships) == 0 {
				for _, row := range rows {
					entries = append(entries, auditOutOfSyncEntry(target, repoPath, row.Row, "spreadsheet row could not be parsed as a relationship definition"))
				}
				continue
			}
			for i, relationshipCSV := range relationships {
				sheetRow := 0
				if i < len(rows) {
					sheetRow = rows[i].Row
				}
				result := auditCompareRelationship(relationshipCSV, target.version, diskPath)
				entries = append(entries, auditEntryForCompare(
					auditKindRelationship, target.model, target.version, target.name,
					repoPath, sheetRow, result,
				))
			}
			for _, row := range rows[minAuditInt(len(rows), len(relationships)):] {
				entries = append(entries, auditOutOfSyncEntry(target, repoPath, row.Row, "spreadsheet row could not be parsed as a relationship definition"))
			}
		}
	}
	return entries
}

type auditChangedTarget struct {
	kind    string
	model   string
	version string
	name    string
}

func parseAuditChangedPath(repoPath string) (auditChangedTarget, bool) {
	parts := strings.Split(repoPath, "/")
	if len(parts) < 5 || parts[0] != "models" || parts[1] == "" || parts[2] == "" || parts[3] != "v1.0.0" {
		return auditChangedTarget{}, false
	}
	target := auditChangedTarget{
		model:   parts[1],
		version: parts[2],
	}
	switch {
	case len(parts) == 5 && parts[4] == "model.json":
		target.kind = auditKindModel
		target.name = parts[1]
		return target, true
	case len(parts) == 6 && parts[4] == "components" && strings.HasSuffix(parts[5], ".json"):
		target.kind = auditKindComponent
		target.name = strings.TrimSuffix(parts[5], ".json")
		if target.name == "" {
			return auditChangedTarget{}, false
		}
		return target, true
	case len(parts) == 6 && parts[4] == "relationships" && strings.HasSuffix(parts[5], ".json"):
		target.kind = auditKindRelationship
		target.name = parts[5]
		if target.name == ".json" {
			return auditChangedTarget{}, false
		}
		return target, true
	default:
		return auditChangedTarget{}, false
	}
}

func minAuditInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}

func filterPublishedAuditModelRows(sheet *auditSheet, rows []*auditSheetRow) []*auditSheetRow {
	matched := make([]*auditSheetRow, 0, len(rows))
	for _, row := range rows {
		if strings.EqualFold(strings.TrimSpace(auditSheetValue(sheet, row, "publishToRegistry")), "true") {
			matched = append(matched, row)
		}
	}
	return matched
}

func matchingAuditModelCSVs(models []meshkitRegistryUtils.ModelCSV, model string) []meshkitRegistryUtils.ModelCSV {
	key := auditModelKey(model)
	var matched []meshkitRegistryUtils.ModelCSV
	for _, modelCSV := range models {
		if auditModelKey(modelCSV.Model) != key {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(modelCSV.PublishToRegistry), "true") {
			continue
		}
		matched = append(matched, modelCSV)
	}
	return matched
}

func matchingAuditComponentCSVs(src *auditSource, model, component string) []meshkitRegistryUtils.ComponentCSV {
	preferred := src.publishedModelRegistrant(model)
	if preferred == "" || src.components == nil {
		return nil
	}
	key := auditComponentKey(model, component)
	registrants := make([]string, 0, len(src.components))
	for registrant := range src.components {
		registrants = append(registrants, registrant)
	}
	sort.Strings(registrants)

	var matched []meshkitRegistryUtils.ComponentCSV
	for _, registrant := range registrants {
		components := src.components[registrant]
		modelNames := make([]string, 0, len(components))
		for modelName := range components {
			modelNames = append(modelNames, modelName)
		}
		sort.Strings(modelNames)
		for _, modelName := range modelNames {
			for _, componentCSV := range components[modelName] {
				if auditComponentKey(componentCSV.Model, componentCSV.Component) != key {
					continue
				}
				if auditRegistrantKey(componentCSV.Registrant) != preferred {
					continue
				}
				matched = append(matched, componentCSV)
			}
		}
	}
	return matched
}

func matchingAuditRelationshipRows(sheet *auditSheet, rows []*auditSheetRow, version string) []*auditSheetRow {
	var matched []*auditSheetRow
	for _, row := range rows {
		if !auditRelationshipRowPublished(sheet, row) {
			continue
		}
		rowVersion := strings.TrimSpace(auditSheetValue(sheet, row, "version"))
		if rowVersion == "*" || rowVersion == version {
			matched = append(matched, row)
		}
	}
	return matched
}

func matchingAuditRelationshipCSVs(relationships []meshkitRegistryUtils.RelationshipCSV, modelName, filename, version string) []meshkitRegistryUtils.RelationshipCSV {
	key := auditRelationshipKey(modelName, filename)
	var matched []meshkitRegistryUtils.RelationshipCSV
	for _, relationshipCSV := range relationships {
		if !auditRelationshipPublishedCSV(relationshipCSV) {
			continue
		}
		if auditRelationshipKey(relationshipCSV.Model, auditRelationshipFilename(relationshipCSV.Filename)) != key {
			continue
		}
		rowVersion := strings.TrimSpace(relationshipCSV.Version)
		if rowVersion == "*" || rowVersion == version {
			matched = append(matched, relationshipCSV)
		}
	}
	return matched
}

func findAuditRelationshipCSV(relationships []meshkitRegistryUtils.RelationshipCSV, modelName, filename, version string) (meshkitRegistryUtils.RelationshipCSV, bool) {
	matched := matchingAuditRelationshipCSVs(relationships, modelName, filename, version)
	if len(matched) == 0 {
		return meshkitRegistryUtils.RelationshipCSV{}, false
	}
	return matched[0], true
}

func auditNotInSpreadsheetEntry(target auditChangedTarget, repoPath, message string) auditEntry {
	return auditEntry{
		Kind:    target.kind,
		Model:   target.model,
		Version: target.version,
		Name:    target.name,
		Path:    repoPath,
		Status:  auditStatusNotInSpreadsheet,
		Message: message,
	}
}

func auditOutOfSyncEntry(target auditChangedTarget, repoPath string, sheetRow int, message string) auditEntry {
	return auditEntry{
		Kind:     target.kind,
		Model:    target.model,
		Version:  target.version,
		Name:     target.name,
		Path:     repoPath,
		SheetRow: sheetRow,
		Status:   auditStatusOutOfSync,
		Message:  message,
	}
}

func auditEntryForCompare(kind, modelName, version, name, repoPath string, sheetRow int, result auditCompareResult) auditEntry {
	entry := auditEntry{
		Kind:     kind,
		Model:    modelName,
		Version:  version,
		Name:     name,
		Path:     repoPath,
		SheetRow: sheetRow,
	}
	switch {
	case result.missing:
		entry.Status = auditStatusMissingInRepo
		entry.Message = result.message
		if entry.Message == "" {
			entry.Message = "repository file is missing"
		}
	case len(result.diffs) > 0:
		entry.Status = auditStatusOutOfSync
		entry.Differences = result.diffs
		entry.Message = result.message
	case result.message != "":
		entry.Status = auditStatusOutOfSync
		entry.Message = result.message
	default:
		entry.Status = auditStatusInSync
	}
	return entry
}

func auditCoreVersion(modelCSV meshkitRegistryUtils.ModelCSV) string {
	registrant := strings.ToLower(strings.Join(strings.Fields(modelCSV.Registrant), ""))
	if registrant != "meshery" {
		return ""
	}
	parts := strings.Split(modelCSV.SourceURL, "/")
	if len(parts) >= 9 {
		return strings.TrimSpace(parts[8])
	}
	return ""
}

func auditModelCoreVersions(models []meshkitRegistryUtils.ModelCSV) map[string]string {
	coreVersions := make(map[string]string)
	for _, modelCSV := range models {
		key := strings.TrimSpace(modelCSV.Model)
		if key == "" {
			continue
		}
		if version := auditCoreVersion(modelCSV); version != "" {
			coreVersions[key] = version
		}
	}
	return coreVersions
}

func auditModelVersions(modelDir, pinnedVersion string) ([]string, error) {
	if pinnedVersion != "" {
		if info, err := os.Stat(filepath.Join(modelDir, pinnedVersion)); err == nil && info.IsDir() {
			return []string{pinnedVersion}, nil
		}
	}
	dirEntries, err := os.ReadDir(modelDir)
	if err != nil {
		return nil, err
	}
	if pinnedVersion != "" {
		// The model directory exists but the pinned core version does not.
		// Return the pinned version so the missing definition is reported.
		return []string{pinnedVersion}, nil
	}
	var versions []string
	for _, entry := range dirEntries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name == "svg" || name == "overrides" {
			continue
		}
		versions = append(versions, name)
	}
	sort.Strings(versions)
	return versions, nil
}

func auditDecodeJSONMap(data []byte) (map[string]interface{}, error) {
	var value map[string]interface{}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if value == nil {
		return nil, errors.New("expected a JSON object")
	}
	var trailing interface{}
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, errors.New("unexpected content after JSON object")
		}
		return nil, err
	}
	return value, nil
}

func auditGetPath(object map[string]interface{}, path string) (interface{}, bool) {
	var current interface{} = object
	for _, part := range strings.Split(path, ".") {
		asMap, ok := current.(map[string]interface{})
		if !ok {
			return nil, false
		}
		current, ok = asMap[part]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

func auditCanonicalJSONValue(value interface{}) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}
	return string(encoded)
}

func auditShowValue(value interface{}, ok bool) string {
	if !ok {
		return auditMissingValue
	}
	if text, isString := value.(string); isString && len(text) > auditDisplayValueMaxLen {
		// Avoid marshaling very large SVG or schema strings only to truncate them.
		return auditTruncate(auditCanonicalJSONValue(text[:auditDisplayValueMaxLen]), auditDisplayValueMaxLen)
	}
	return auditTruncate(auditCanonicalJSONValue(value), auditDisplayValueMaxLen)
}

func auditComparePathList(repo, expected map[string]interface{}, paths []string) []auditFieldDiff {
	var diffs []auditFieldDiff
	for _, path := range paths {
		repoValue, repoOK := auditGetPath(repo, path)
		expectedValue, expectedOK := auditGetPath(expected, path)
		// An absent field and an explicit null carry the same meaning for the
		// spreadsheet-backed subset of fields.
		if reflect.DeepEqual(repoValue, expectedValue) {
			continue
		}
		diffs = append(diffs, auditFieldDiff{
			Field: path,
			Repo:  auditShowValue(repoValue, repoOK),
			Sheet: auditShowValue(expectedValue, expectedOK),
		})
	}
	return diffs
}

func auditDiffJSON(prefix string, before, after interface{}) []auditFieldDiff {
	switch beforeValue := before.(type) {
	case map[string]interface{}:
		afterValue, ok := after.(map[string]interface{})
		if !ok {
			return []auditFieldDiff{{
				Field: auditDiffPath(prefix),
				Repo:  auditShowValue(before, true),
				Sheet: auditShowValue(after, true),
			}}
		}
		keySet := make(map[string]struct{}, len(beforeValue)+len(afterValue))
		for key := range beforeValue {
			keySet[key] = struct{}{}
		}
		for key := range afterValue {
			keySet[key] = struct{}{}
		}
		keys := make([]string, 0, len(keySet))
		for key := range keySet {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		var diffs []auditFieldDiff
		for _, key := range keys {
			path := key
			if prefix != "" {
				path = prefix + "." + key
			}
			beforeChild, beforeOK := beforeValue[key]
			afterChild, afterOK := afterValue[key]
			// An explicit null object member and an absent member carry the
			// same meaning when comparing JSON definitions.
			if beforeOK && beforeChild == nil {
				beforeOK = false
			}
			if afterOK && afterChild == nil {
				afterOK = false
			}
			switch {
			case !beforeOK && !afterOK:
				continue
			case beforeOK && afterOK:
				diffs = append(diffs, auditDiffJSON(path, beforeChild, afterChild)...)
			case !beforeOK:
				diffs = append(diffs, auditDiffAgainstMissing(path, afterChild, true)...)
			default:
				diffs = append(diffs, auditDiffAgainstMissing(path, beforeChild, false)...)
			}
		}
		return diffs

	case []interface{}:
		afterValue, ok := after.([]interface{})
		if !ok {
			return []auditFieldDiff{{
				Field: auditDiffPath(prefix),
				Repo:  auditShowValue(before, true),
				Sheet: auditShowValue(after, true),
			}}
		}
		length := len(beforeValue)
		if len(afterValue) > length {
			length = len(afterValue)
		}
		var diffs []auditFieldDiff
		for i := 0; i < length; i++ {
			path := fmt.Sprintf("%s[%d]", prefix, i)
			switch {
			case i >= len(beforeValue):
				diffs = append(diffs, auditDiffAgainstMissing(path, afterValue[i], true)...)
			case i >= len(afterValue):
				diffs = append(diffs, auditDiffAgainstMissing(path, beforeValue[i], false)...)
			default:
				diffs = append(diffs, auditDiffJSON(path, beforeValue[i], afterValue[i])...)
			}
		}
		return diffs

	default:
		if reflect.DeepEqual(before, after) {
			return nil
		}
		return []auditFieldDiff{{
			Field: auditDiffPath(prefix),
			Repo:  auditShowValue(before, true),
			Sheet: auditShowValue(after, true),
		}}
	}
}

func auditDiffAgainstMissing(prefix string, value interface{}, repoMissing bool) []auditFieldDiff {
	switch typed := value.(type) {
	case map[string]interface{}:
		if len(typed) == 0 {
			return []auditFieldDiff{auditMissingDiff(prefix, value, repoMissing)}
		}
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		var diffs []auditFieldDiff
		for _, key := range keys {
			path := key
			if prefix != "" {
				path = prefix + "." + key
			}
			diffs = append(diffs, auditDiffAgainstMissing(path, typed[key], repoMissing)...)
		}
		return diffs
	case []interface{}:
		if len(typed) == 0 {
			return []auditFieldDiff{auditMissingDiff(prefix, value, repoMissing)}
		}
		var diffs []auditFieldDiff
		for i, child := range typed {
			diffs = append(diffs, auditDiffAgainstMissing(fmt.Sprintf("%s[%d]", prefix, i), child, repoMissing)...)
		}
		return diffs
	default:
		return []auditFieldDiff{auditMissingDiff(prefix, value, repoMissing)}
	}
}

func auditMissingDiff(path string, value interface{}, repoMissing bool) auditFieldDiff {
	diff := auditFieldDiff{Field: auditDiffPath(path)}
	if repoMissing {
		diff.Repo = auditMissingValue
		diff.Sheet = auditShowValue(value, true)
	} else {
		diff.Repo = auditShowValue(value, true)
		diff.Sheet = auditMissingValue
	}
	return diff
}

func auditDiffPath(prefix string) string {
	if prefix == "" {
		return "(root)"
	}
	return prefix
}

func auditCompareModel(modelCSV meshkitRegistryUtils.ModelCSV, version, repoPath string) auditCompareResult {
	data, err := os.ReadFile(repoPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return auditCompareResult{missing: true, message: "model file is not present in the repository"}
		}
		return auditCompareResult{message: fmt.Sprintf("reading repository model file: %v", err)}
	}
	repo, err := auditDecodeJSONMap(data)
	if err != nil {
		return auditCompareResult{message: fmt.Sprintf("repository model file is not valid JSON: %v", err)}
	}
	expectedDefinition := modelCSV.CreateModelDefinition(version, "v1.0.0")
	expectedBytes, err := json.Marshal(expectedDefinition)
	if err != nil {
		return auditCompareResult{message: fmt.Sprintf("building expected model definition: %v", err)}
	}
	expected, err := auditDecodeJSONMap(expectedBytes)
	if err != nil {
		return auditCompareResult{message: fmt.Sprintf("decoding expected model definition: %v", err)}
	}
	return auditCompareResult{
		diffs: auditComparePathList(repo, expected, auditModelFieldPaths),
	}
}

func auditCompareComponent(componentCSV meshkitRegistryUtils.ComponentCSV, repoPath string) auditCompareResult {
	data, err := os.ReadFile(repoPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return auditCompareResult{missing: true, message: "component file is not present in the repository"}
		}
		return auditCompareResult{message: fmt.Sprintf("reading repository component file: %v", err)}
	}
	var definition comp.ComponentDefinition
	if err := json.Unmarshal(data, &definition); err != nil {
		return auditCompareResult{
			message: fmt.Sprintf("repository component file does not match the component schema: %v", err),
		}
	}
	beforeBytes, err := json.Marshal(&definition)
	if err != nil {
		return auditCompareResult{message: fmt.Sprintf("serializing repository component definition: %v", err)}
	}
	before, err := auditDecodeJSONMap(beforeBytes)
	if err != nil {
		return auditCompareResult{message: fmt.Sprintf("decoding repository component definition: %v", err)}
	}

	updated := definition
	csvCopy := componentCSV
	if err := csvCopy.UpdateCompDefinition(&updated); err != nil {
		return auditCompareResult{
			message: fmt.Sprintf("applying spreadsheet values to the component definition: %v", err),
		}
	}
	updated.Metadata.Genealogy = csvCopy.Genealogy

	afterBytes, err := json.Marshal(&updated)
	if err != nil {
		return auditCompareResult{message: fmt.Sprintf("serializing updated component definition: %v", err)}
	}
	after, err := auditDecodeJSONMap(afterBytes)
	if err != nil {
		return auditCompareResult{message: fmt.Sprintf("decoding updated component definition: %v", err)}
	}

	return auditCompareResult{
		diffs: auditDiffJSON("", before, after),
	}
}

func auditCompareRelationship(relationshipCSV meshkitRegistryUtils.RelationshipCSV, version, repoPath string) auditCompareResult {
	data, err := os.ReadFile(repoPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return auditCompareResult{missing: true, message: "relationship file is not present in the repository"}
		}
		return auditCompareResult{message: fmt.Sprintf("reading repository relationship file: %v", err)}
	}
	repo, err := auditDecodeJSONMap(data)
	if err != nil {
		return auditCompareResult{message: fmt.Sprintf("repository relationship file is not valid JSON: %v", err)}
	}
	expectedDefinition, err := auditRelationshipFromCSV(relationshipCSV, version)
	if err != nil {
		return auditCompareResult{
			message: fmt.Sprintf("spreadsheet relationship definition is invalid: %v", err),
		}
	}
	expectedBytes, err := json.Marshal(expectedDefinition)
	if err != nil {
		return auditCompareResult{message: fmt.Sprintf("building expected relationship definition: %v", err)}
	}
	expected, err := auditDecodeJSONMap(expectedBytes)
	if err != nil {
		return auditCompareResult{message: fmt.Sprintf("decoding expected relationship definition: %v", err)}
	}
	return auditCompareResult{
		diffs: auditComparePathList(repo, expected, auditRelationshipFieldPaths),
	}
}

// auditRelationshipFromCSV mirrors the definition built by meshkit's
// ProcessRelationships so the audit compares the same spreadsheet-backed fields
// that regeneration writes.
func auditRelationshipFromCSV(relationshipCSV meshkitRegistryUtils.RelationshipCSV, version string) (_rel.RelationshipDefinition, error) {
	var relationship _rel.RelationshipDefinition
	relationship.SchemaVersion = schema.RelationshipSchemaVersionV1Beta2
	relationship.Kind = _rel.RelationshipDefinitionKind(mutils.ReplaceSpacesWithHyphenAndConvertToLowercase(relationshipCSV.KIND))
	relationship.RelationshipType = mutils.ReplaceSpacesWithHyphenAndConvertToLowercase(relationshipCSV.Type)
	relationship.SubType = mutils.ReplaceSpacesWithHyphenAndConvertToLowercase(relationshipCSV.SubType)
	evaluationQuery := relationshipCSV.EvalPolicy
	relationship.EvaluationQuery = &evaluationQuery
	status := relationshipCSV.Status
	relationship.Status = (*_rel.RelationshipDefinitionStatus)(&status)
	relationship.Version = "v1.0.0"
	// Populate the existing relationship.Model reference through its JSON
	// shape so this code does not need to import the deprecated v1beta1 model
	// package directly.
	modelReference, err := json.Marshal(map[string]interface{}{
		"name":  relationshipCSV.Model,
		"model": map[string]string{"version": version},
	})
	if err != nil {
		return relationship, fmt.Errorf("building relationship model reference: %w", err)
	}
	if err := json.Unmarshal(modelReference, &relationship.Model); err != nil {
		return relationship, fmt.Errorf("decoding relationship model reference: %w", err)
	}

	var styles _rel.RelationshipDefinitionMetadataStyles
	if relationshipCSV.Styles != "" {
		if err := encoding.Unmarshal([]byte(relationshipCSV.Styles), &styles); err != nil {
			return relationship, fmt.Errorf("metadata.styles is not valid JSON: %w", err)
		}
	}
	annotation := mutils.ReplaceSpacesAndConvertToLowercase(relationshipCSV.IsAnnotation) == "true"
	relationship.Metadata = &_rel.RelationshipMetadata{
		Description:  &relationshipCSV.Description,
		IsAnnotation: &annotation,
		Styles:       &styles,
	}

	if relationshipCSV.Selector != "" {
		var selectorSet _rel.SelectorSet
		if err := encoding.Unmarshal([]byte(relationshipCSV.Selector), &selectorSet); err != nil {
			return relationship, fmt.Errorf("selector is not valid JSON: %w", err)
		}
		relationship.Selectors = &selectorSet
	}
	return relationship, nil
}

func auditJSONTextAt(repo map[string]interface{}, path string) string {
	value, ok := auditGetPath(repo, path)
	if !ok || value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	return auditCanonicalJSONValue(value)
}

func auditJSONCellAt(repo map[string]interface{}, path string) string {
	value, ok := auditGetPath(repo, path)
	if !ok || value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	return auditCanonicalJSONValue(value)
}

// auditBoolTextAt returns the spreadsheet text for a repository Boolean.
// Values that are not JSON Booleans (absent, null, strings, numbers) cannot be
// reproduced by reading the spreadsheet Boolean back, so they are reported as
// not derivable and sync leaves them unresolved.
func auditBoolTextAt(repo map[string]interface{}, path string) (string, bool) {
	value, ok := auditGetPath(repo, path)
	if !ok {
		return "", false
	}
	typed, ok := value.(bool)
	if !ok {
		return "", false
	}
	return strconv.FormatBool(typed), true
}

func auditModelPublishText(repo map[string]interface{}) string {
	status := auditJSONTextAt(repo, "status")
	return strconv.FormatBool(strings.EqualFold(strings.TrimSpace(status), "enabled"))
}

func auditModelSyncValues(repo map[string]interface{}) map[string]string {
	values := map[string]string{
		"modelDisplayName":  auditJSONTextAt(repo, "displayName"),
		"category":          auditJSONTextAt(repo, "category.name"),
		"subCategory":       auditJSONTextAt(repo, "subCategory"),
		"description":       auditJSONTextAt(repo, "description"),
		"shape":             auditJSONTextAt(repo, "metadata.shape"),
		"primaryColor":      auditJSONTextAt(repo, "metadata.primaryColor"),
		"secondaryColor":    auditJSONTextAt(repo, "metadata.secondaryColor"),
		"styleOverrides":    auditJSONCellAt(repo, "metadata.styleOverrides"),
		"capabilities":      auditJSONCellAt(repo, "metadata.capabilities"),
		"svgColor":          auditJSONTextAt(repo, "metadata.svgColor"),
		"svgWhite":          auditJSONTextAt(repo, "metadata.svgWhite"),
		"svgComplete":       auditJSONTextAt(repo, "metadata.svgComplete"),
		"publishToRegistry": auditModelPublishText(repo),
	}
	if isAnnotation, ok := auditBoolTextAt(repo, "metadata.isAnnotation"); ok {
		values["isAnnotation"] = isAnnotation
	}
	return values
}

func auditComponentSyncValues(repo map[string]interface{}) map[string]string {
	values := map[string]string{
		"description":    auditJSONTextAt(repo, "description"),
		"schema":         auditJSONTextAt(repo, "component.schema"),
		"version":        auditJSONTextAt(repo, "component.version"),
		"status":         auditJSONTextAt(repo, "status"),
		"shape":          auditJSONTextAt(repo, "styles.shape"),
		"primaryColor":   auditJSONTextAt(repo, "styles.primaryColor"),
		"secondaryColor": auditJSONTextAt(repo, "styles.secondaryColor"),
		"svgColor":       auditJSONTextAt(repo, "styles.svgColor"),
		"svgWhite":       auditJSONTextAt(repo, "styles.svgWhite"),
		"svgComplete":    auditJSONTextAt(repo, "styles.svgComplete"),
		"capabilities":   auditJSONCellAt(repo, "capabilities"),
		"genealogy":      auditJSONTextAt(repo, "metadata.genealogy"),
	}
	if isAnnotation, ok := auditBoolTextAt(repo, "metadata.isAnnotation"); ok {
		values["isAnnotation"] = isAnnotation
	}
	if stylesValue, ok := auditGetPath(repo, "styles"); ok {
		if styles, ok := stylesValue.(map[string]interface{}); ok {
			overrides := make(map[string]interface{})
			for key, value := range styles {
				if !auditComponentBasicStyleKey(key) {
					overrides[key] = value
				}
			}
			if len(overrides) > 0 {
				values["styleOverrides"] = auditCanonicalJSONValue(overrides)
			} else {
				values["styleOverrides"] = ""
			}
		} else {
			values["styleOverrides"] = ""
		}
	} else {
		values["styleOverrides"] = ""
	}
	return values
}

func auditComponentBasicStyleKey(key string) bool {
	switch key {
	case "shape", "primaryColor", "secondaryColor", "svgColor", "svgWhite", "svgComplete":
		return true
	default:
		return false
	}
}

func auditRelationshipSyncValues(repo map[string]interface{}) map[string]string {
	values := map[string]string{
		"kind":                 auditJSONTextAt(repo, "kind"),
		"type":                 auditJSONTextAt(repo, "type"),
		"subType":              auditJSONTextAt(repo, "subType"),
		"status":               auditJSONTextAt(repo, "status"),
		"evalPolicy":           auditJSONTextAt(repo, "evaluationQuery"),
		"metadata.description": auditJSONTextAt(repo, "metadata.description"),
		"metadata.styles":      auditJSONCellAt(repo, "metadata.styles"),
		"selector":             auditJSONCellAt(repo, "selectors"),
	}
	if isAnnotation, ok := auditBoolTextAt(repo, "metadata.isAnnotation"); ok {
		values["metadata.isAnnotation"] = isAnnotation
	}
	return values
}

func auditColumnForField(kind, field string) (string, bool) {
	switch kind {
	case auditKindModel:
		column, ok := auditModelFieldColumns[field]
		return column, ok
	case auditKindComponent:
		if column, ok := auditComponentFieldColumns[field]; ok {
			return column, true
		}
		if strings.HasPrefix(field, "capabilities") {
			return "capabilities", true
		}
		if strings.HasPrefix(field, "styles.") {
			switch strings.TrimPrefix(field, "styles.") {
			case "shape":
				return "shape", true
			case "primaryColor":
				return "primaryColor", true
			case "secondaryColor":
				return "secondaryColor", true
			case "svgColor":
				return "svgColor", true
			case "svgWhite":
				return "svgWhite", true
			case "svgComplete":
				return "svgComplete", true
			default:
				return "styleOverrides", true
			}
		}
		if field == "styles" {
			return "styleOverrides", true
		}
		return "", false
	case auditKindRelationship:
		if column, ok := auditRelationshipFieldColumns[field]; ok {
			return column, true
		}
		if strings.HasPrefix(field, "metadata.styles.") {
			return "metadata.styles", true
		}
		if strings.HasPrefix(field, "selectors.") || strings.HasPrefix(field, "selectors[") {
			return "selector", true
		}
		return "", false
	default:
		return "", false
	}
}

type auditSyncPlan struct {
	Updates    []auditSyncUpdate
	Skipped    []auditSyncSkip
	Unresolved int
}

func auditEntrySyncKey(entry auditEntry) string {
	switch entry.Kind {
	case auditKindModel:
		return auditModelKey(entry.Model)
	case auditKindComponent:
		return auditComponentKey(entry.Model, entry.Name)
	case auditKindRelationship:
		return auditRelationshipKey(entry.Model, entry.Name)
	default:
		return ""
	}
}

// auditSyncValuesForEntry reads the repository file referenced by entry and
// derives the spreadsheet cell values from it. It is evaluated lazily by
// --sync so a full audit does not retain large schema and SVG payloads for
// every entry.
func auditSyncValuesForEntry(entry auditEntry, modelsDir string) (map[string]string, error) {
	rel, err := auditRepoRelativePath(entry.Path, modelsDir)
	if err != nil {
		return nil, err
	}
	diskPath := filepath.Join(modelsDir, filepath.FromSlash(rel))
	data, err := os.ReadFile(diskPath)
	if err != nil {
		return nil, err
	}
	repo, err := auditDecodeJSONMap(data)
	if err != nil {
		return nil, err
	}
	switch entry.Kind {
	case auditKindModel:
		return auditModelSyncValues(repo), nil
	case auditKindComponent:
		return auditComponentSyncValues(repo), nil
	case auditKindRelationship:
		return auditRelationshipSyncValues(repo), nil
	default:
		return nil, fmt.Errorf("unsupported entry kind %q", entry.Kind)
	}
}

func auditRepoRelativePath(entryPath, modelsDir string) (string, error) {
	path := filepath.ToSlash(strings.TrimSpace(entryPath))
	if path == "" {
		return "", errors.New("entry has no repository path")
	}
	if strings.HasPrefix(path, "models/") {
		return strings.TrimPrefix(path, "models/"), nil
	}
	base := filepath.Base(filepath.Clean(modelsDir))
	if base != "" && base != "." && strings.HasPrefix(path, base+"/") {
		return strings.TrimPrefix(path, base+"/"), nil
	}
	return "", fmt.Errorf("path %q is not inside the models directory", entryPath)
}

type auditSyncTarget struct {
	sheet  *auditSheet
	row    *auditSheetRow
	reason string
}

func resolveAuditSyncTarget(src *auditSource, entry auditEntry) auditSyncTarget {
	sheet := src.sheetFor(entry.Kind)
	rowIndex := src.rowIndexFor(entry.Kind)
	if sheet == nil || rowIndex == nil {
		return auditSyncTarget{reason: "spreadsheet data is not available for this entry kind"}
	}
	rows := rowIndex.all(auditEntrySyncKey(entry))
	if entry.Kind == auditKindComponent {
		rows = src.componentRowsForPublished(entry.Model, rows)
	}
	if len(rows) == 0 {
		return auditSyncTarget{sheet: sheet, reason: "no matching spreadsheet row was found"}
	}
	if len(rows) > 1 {
		return auditSyncTarget{sheet: sheet, reason: "multiple spreadsheet rows match this entry; refusing to guess which row to update"}
	}
	row := rows[0]
	if entry.Kind == auditKindRelationship {
		rowVersion := strings.TrimSpace(sheet.rowValue(row, "version"))
		if rowVersion != "" && rowVersion != "*" && strings.TrimSpace(entry.Version) != "" && rowVersion != strings.TrimSpace(entry.Version) {
			return auditSyncTarget{sheet: sheet, row: row, reason: "spreadsheet relationship version does not match the audited version"}
		}
	}
	return auditSyncTarget{sheet: sheet, row: row}
}

func auditSyncCellKey(sheetName string, row, colIndex int) string {
	return fmt.Sprintf("%s\x00%d\x00%d", sheetName, row, colIndex)
}

// auditCollectSyncDesiredValues gathers the repository value every audited
// version wants to write into each spreadsheet cell. In-sync entries are
// included so a proposed update cannot silently break another version that
// shares the same spreadsheet row.
func auditCollectSyncDesiredValues(src *auditSource, entries []auditEntry, modelsDir string) map[string]map[string]struct{} {
	valuesByCell := make(map[string]map[string]struct{})
	for _, entry := range entries {
		if entry.Status != auditStatusInSync && entry.Status != auditStatusOutOfSync {
			continue
		}
		target := resolveAuditSyncTarget(src, entry)
		if target.reason != "" || target.sheet == nil || target.row == nil {
			continue
		}
		syncValues, err := auditSyncValuesForEntry(entry, modelsDir)
		if err != nil {
			continue
		}
		for column, desired := range syncValues {
			colIndex, ok := target.sheet.Column(column)
			if !ok {
				continue
			}
			cellKey := auditSyncCellKey(target.sheet.Name, target.row.Row, colIndex)
			values := valuesByCell[cellKey]
			if values == nil {
				values = make(map[string]struct{})
				valuesByCell[cellKey] = values
			}
			values[desired] = struct{}{}
		}
	}
	return valuesByCell
}

func auditConflictingCellValue(values map[string]struct{}, desired string) bool {
	for value := range values {
		if value != desired {
			return true
		}
	}
	return false
}

func planAuditSync(src *auditSource, entries []auditEntry, modelsDir string) auditSyncPlan {
	plan := auditSyncPlan{Updates: []auditSyncUpdate{}}
	seenCells := make(map[string]int)
	conflictedCells := make(map[string]bool)
	desiredByCell := auditCollectSyncDesiredValues(src, entries, modelsDir)

	for _, entry := range entries {
		if !entry.isDrift() {
			continue
		}
		skipBase := auditSyncSkip{Kind: entry.Kind, Model: entry.Model, Name: entry.Name, Row: entry.SheetRow}
		if entry.Status != auditStatusOutOfSync {
			skip := skipBase
			switch entry.Status {
			case auditStatusMissingInRepo:
				skip.Reason = "the file is missing from the repository; one-way sync only updates existing spreadsheet cells and never creates or deletes rows"
			case auditStatusNotInSpreadsheet:
				skip.Reason = "no matching spreadsheet row exists; one-way sync never creates spreadsheet rows"
			default:
				skip.Reason = "entry cannot be synced in the GitHub-to-spreadsheet direction"
			}
			plan.Skipped = append(plan.Skipped, skip)
			plan.Unresolved++
			continue
		}

		target := resolveAuditSyncTarget(src, entry)
		if target.reason != "" {
			skip := skipBase
			if target.row != nil {
				skip.Row = target.row.Row
			}
			skip.Reason = target.reason
			plan.Skipped = append(plan.Skipped, skip)
			plan.Unresolved++
			continue
		}
		sheet := target.sheet
		row := target.row
		skipBase.Row = row.Row

		syncValues, err := auditSyncValuesForEntry(entry, modelsDir)
		if err != nil {
			skip := skipBase
			skip.Reason = fmt.Sprintf("repository file cannot be read to derive spreadsheet values: %v", err)
			plan.Skipped = append(plan.Skipped, skip)
			plan.Unresolved++
			continue
		}

		uncovered := false
		claimed := make(map[string]string)
		added := 0
		coveredByQueued := 0
		conflicted := false
		removeQueuedUpdate := func(cellKey string, existingIndex int) {
			plan.Updates = append(plan.Updates[:existingIndex], plan.Updates[existingIndex+1:]...)
			for k, idx := range seenCells {
				if idx > existingIndex {
					seenCells[k] = idx - 1
				}
			}
			delete(seenCells, cellKey)
		}
		for _, diff := range entry.Differences {
			column, ok := auditColumnForField(entry.Kind, diff.Field)
			if !ok {
				plan.Skipped = append(plan.Skipped, auditSyncSkip{
					Kind: entry.Kind, Model: entry.Model, Name: entry.Name, Row: row.Row, Field: diff.Field,
					Reason: "no spreadsheet column is mapped for this field",
				})
				plan.Unresolved++
				uncovered = true
				continue
			}
			if !sheet.HasColumn(column) {
				plan.Skipped = append(plan.Skipped, auditSyncSkip{
					Kind: entry.Kind, Model: entry.Model, Name: entry.Name, Row: row.Row, Field: diff.Field,
					Reason: fmt.Sprintf("the %s sheet has no %q column", sheet.Name, column),
				})
				plan.Unresolved++
				uncovered = true
				continue
			}
			if entry.Kind == auditKindModel && column == "registrant" {
				// Component rows are scoped to the spreadsheet registrant that
				// owns the model row. Rewriting only the model's registrant
				// would orphan those component rows, so ownership transfer is
				// intentionally excluded from one-way sync.
				plan.Skipped = append(plan.Skipped, auditSyncSkip{
					Kind: entry.Kind, Model: entry.Model, Name: entry.Name, Row: row.Row, Field: diff.Field,
					Reason: "changing a model's registrant is not supported by one-way sync because component rows are scoped to the current registrant",
				})
				plan.Unresolved++
				uncovered = true
				continue
			}
			desired, ok := syncValues[column]
			if !ok {
				plan.Skipped = append(plan.Skipped, auditSyncSkip{
					Kind: entry.Kind, Model: entry.Model, Name: entry.Name, Row: row.Row, Field: diff.Field,
					Reason: fmt.Sprintf("repository value for column %q could not be derived or is not representable in the spreadsheet", column),
				})
				plan.Unresolved++
				uncovered = true
				continue
			}
			if _, handled := claimed[column]; handled {
				// Several related diff paths can map to the same spreadsheet
				// column (for example, extra component style keys all map to
				// styleOverrides); one cell update covers all of them.
				continue
			}
			claimed[column] = diff.Field

			colIndex, ok := sheet.Column(column)
			if !ok {
				continue
			}
			current := auditSheetValue(sheet, row, column)
			if desired == current {
				continue
			}
			cellKey := auditSyncCellKey(sheet.Name, row.Row, colIndex)
			if conflictedCells[cellKey] || auditConflictingCellValue(desiredByCell[cellKey], desired) {
				conflictedCells[cellKey] = true
				if existingIndex, exists := seenCells[cellKey]; exists {
					removeQueuedUpdate(cellKey, existingIndex)
					plan.Unresolved++
				}
				plan.Skipped = append(plan.Skipped, auditSyncSkip{
					Kind: entry.Kind, Model: entry.Model, Name: entry.Name, Row: row.Row, Field: diff.Field,
					Reason: "conflicting repository values target the same spreadsheet cell",
				})
				plan.Unresolved++
				conflicted = true
				continue
			}
			if existingIndex, exists := seenCells[cellKey]; exists {
				if plan.Updates[existingIndex].New != desired {
					conflictedCells[cellKey] = true
					removeQueuedUpdate(cellKey, existingIndex)
					plan.Unresolved++
					plan.Skipped = append(plan.Skipped, auditSyncSkip{
						Kind: entry.Kind, Model: entry.Model, Name: entry.Name, Row: row.Row, Field: diff.Field,
						Reason: "conflicting repository values target the same spreadsheet cell",
					})
					plan.Unresolved++
					conflicted = true
					continue
				}
				// Equal queued update already covers this entry.
				coveredByQueued++
				continue
			}
			update := auditSyncUpdate{
				Kind:        entry.Kind,
				Model:       entry.Model,
				Name:        entry.Name,
				Sheet:       sheet.Name,
				Row:         row.Row,
				Column:      auditColumnLetters(colIndex),
				Cell:        auditCellReference(sheet.Name, row.Row, colIndex),
				Field:       diff.Field,
				Current:     current,
				New:         desired,
				colIndex:    colIndex,
				columnName:  column,
				snapshotRow: append([]string(nil), row.Cells...),
			}
			seenCells[cellKey] = len(plan.Updates)
			plan.Updates = append(plan.Updates, update)
			added++
		}

		if added == 0 && coveredByQueued == 0 && !uncovered && !conflicted {
			skip := skipBase
			skip.Reason = "no spreadsheet cell change is required to resolve the reported differences"
			plan.Skipped = append(plan.Skipped, skip)
			plan.Unresolved++
		}
	}

	sort.SliceStable(plan.Updates, func(i, j int) bool {
		left, right := plan.Updates[i], plan.Updates[j]
		if left.Sheet != right.Sheet {
			return left.Sheet < right.Sheet
		}
		if left.Row != right.Row {
			return left.Row < right.Row
		}
		return left.colIndex < right.colIndex
	})
	return plan
}
