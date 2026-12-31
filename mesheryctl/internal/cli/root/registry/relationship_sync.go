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
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	_rel "github.com/meshery/schemas/models/v1beta3/relationship"
	"google.golang.org/api/sheets/v4"
)

const (
	relationshipsSheetTitle     = "Relationships"
	relationshipAppendBatchSize = 100
	maxSheetCellLength          = 50000
)

// relationshipExportHeaders defines the canonical column header row written
// when exporting committed relationships to CSV. Keeping the first two rows as
// (notes row, header row) ensures meshkit.RelationshipCSVHelper parses exports
// cleanly while preserving schemaVersion and from/to component kinds.
var relationshipExportHeaders = []string{
	"Model",
	"Version",
	"kind",
	"type",
	"subType",
	"schemaVersion",
	"allow.from.kind",
	"allow.to.kind",
	"metadata.description",
	"docs",
	"metadata.styles",
	"evalPolicy",
	"selectors.deny.from",
	"selectors.deny.to",
	"selectors.allow.from",
	"selectors.allow.to",
	"selector",
	"filename",
	"Complete Definition",
	"metadata.isAnnotation",
	"status",
	"PublishToRegistry",
}

var relationshipExportNoteRow = []string{
	"Meshery Relationship Definitions",
	"Model version owning the relationship definition",
	"",
	"",
	"",
	"Relationship schema version",
	"Allowed source component kinds",
	"Allowed target component kinds",
	"",
	"",
	"",
	"",
	"",
	"",
	"",
	"",
	"Selector JSON array",
	"Committed relationship JSON filename",
	"",
	"",
	"",
	"",
}

// RelationshipSyncRecord captures the flattened spreadsheet metadata extracted
// from a committed relationship definition JSON file under models/.
type RelationshipSyncRecord struct {
	Model              string
	Version            string
	Kind               string
	Type               string
	SubType            string
	SchemaVersion      string
	AllowFromKinds     string
	AllowToKinds       string
	Description        string
	Docs               string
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

// RelationshipSyncSummary summarizes a relationship export/sync run.
type RelationshipSyncSummary struct {
	Scanned          int
	ExistingMatched  int
	Missing          int
	Updated          int
	Appended         int
	SkippedOversized int
	OversizedFiles   []string
	ExportedPath     string
	DryRun           bool
}

type relationshipSyncOptions struct {
	ModelsDir              string
	ModelFilter            string
	SpreadsheetID          string
	RelationshipsCSVPath   string
	ExportRelationshipsCSV string
	SyncToSheet            bool
	DryRun                 bool
	SheetsService          *sheets.Service
	SheetIndex             *relationshipSheetIndex
}

type existingRelationshipRow struct {
	rowNum int
	values []string
}

type relationshipRowUpdate struct {
	rowNum int
	record RelationshipSyncRecord
}

type relationshipSheetIndex struct {
	headers      []string
	headerRowIdx int
	exactRows    map[string]existingRelationshipRow
	wildcardKeys map[string]struct{}
	fallbackKeys map[string]struct{}
}

func logSyncInfo(args ...interface{}) {
	if utils.Log != nil {
		utils.Log.Info(args...)
	}
}

func logSyncWarn(format string, args ...interface{}) {
	if utils.Log != nil {
		utils.Log.Warnf(format, args...)
	}
}

// SyncCommittedRelationships scans committed relationship JSON files under
// opts.ModelsDir, reconciles them against either the live Google Spreadsheet
// (reusing opts.SheetIndex when provided) or a local CSV export when supplied,
// optionally writes missing and changed rows to an export CSV, and optionally
// updates changed existing rows in place and appends missing entries to the
// Relationships tab.
func SyncCommittedRelationships(ctx context.Context, opts relationshipSyncOptions) (*RelationshipSyncSummary, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	scanned, err := ScanCommittedRelationships(opts.ModelsDir, opts.ModelFilter)
	if err != nil {
		return nil, err
	}

	summary := &RelationshipSyncSummary{
		Scanned: len(scanned),
		DryRun:  opts.DryRun,
	}

	var index *relationshipSheetIndex
	if opts.SheetsService != nil && opts.SpreadsheetID != "" && strings.TrimSpace(opts.RelationshipsCSVPath) != "" {
		return nil, utils.ErrInvalidArgument(fmt.Errorf("cannot specify both Google Sheets and a local --relationships-csv path"))
	}
	if strings.TrimSpace(opts.RelationshipsCSVPath) != "" && strings.TrimSpace(opts.ExportRelationshipsCSV) != "" {
		if err := validateDistinctRelationshipCSVPaths(opts.RelationshipsCSVPath, opts.ExportRelationshipsCSV); err != nil {
			return nil, err
		}
	}
	if opts.SheetsService != nil && opts.SpreadsheetID != "" {
		index = opts.SheetIndex
		if index == nil {
			index, err = loadExistingRelationshipsFromSheet(ctx, opts.SheetsService, opts.SpreadsheetID, opts.ModelFilter)
			if err != nil {
				return nil, err
			}
		}
		if opts.SyncToSheet {
			if err := validateRelationshipSheetIndex(index, opts.ModelsDir); err != nil {
				return nil, err
			}
		}
	} else if strings.TrimSpace(opts.RelationshipsCSVPath) != "" {
		index, err = loadExistingRelationshipsFromCSV(opts.RelationshipsCSVPath, opts.ModelFilter)
		if err != nil {
			return nil, err
		}
	}

	missing, updates, toExport, matched := reconcileRelationships(scanned, index)
	if index != nil {
		summary.ExistingMatched = matched
	}
	summary.Missing = len(missing)

	if strings.TrimSpace(opts.ExportRelationshipsCSV) != "" {
		if err := ExportRelationshipsCSV(opts.ExportRelationshipsCSV, toExport); err != nil {
			return nil, err
		}
		summary.ExportedPath = opts.ExportRelationshipsCSV
		logSyncInfo(fmt.Sprintf("Exported %d relationship definitions to %s", len(toExport), opts.ExportRelationshipsCSV))
	}

	if opts.SyncToSheet {
		if opts.DryRun {
			if len(updates) > 0 {
				logSyncInfo(fmt.Sprintf("Dry-run: %d committed relationships scanned, %d already present, %d missing would be synced, %d existing would be updated",
					summary.Scanned, summary.ExistingMatched, summary.Missing, len(updates)))
			} else {
				logSyncInfo(fmt.Sprintf("Dry-run: %d committed relationships scanned, %d already present, %d missing would be synced",
					summary.Scanned, summary.ExistingMatched, summary.Missing))
			}
			return summary, nil
		}

		if opts.SheetsService == nil || opts.SpreadsheetID == "" {
			return nil, ErrUpdateRegistry(fmt.Errorf("spreadsheet service and ID are required when syncing relationships to Google Sheets"), opts.ModelsDir)
		}

		updated, updateOversized, err := UpdateRelationshipsInSheet(ctx, opts.SheetsService, opts.SpreadsheetID, index.headers, updates)
		summary.Updated = updated
		summary.OversizedFiles = append(summary.OversizedFiles, updateOversized...)
		summary.SkippedOversized = len(summary.OversizedFiles)
		if err != nil {
			logSyncWarn("Relationship sync failed after updated=%d, appended=%d, skipped_oversized=%d: %v", updated, 0, len(summary.OversizedFiles), err)
			return summary, ErrUpdateRegistry(fmt.Errorf("updated %d rows, appended %d rows and skipped %d oversized rows before failure: %v", updated, 0, len(summary.OversizedFiles), err), opts.ModelsDir)
		}

		dataStartRow := index.headerRowIdx + 2 // 1-based row immediately after header row
		appended, appendOversized, err := AppendRelationshipsToSheet(ctx, opts.SheetsService, opts.SpreadsheetID, index.headers, dataStartRow, missing)
		summary.Appended = appended
		summary.OversizedFiles = append(summary.OversizedFiles, appendOversized...)
		summary.SkippedOversized = len(summary.OversizedFiles)
		if err != nil {
			logSyncWarn("Relationship sync failed after updated=%d, appended=%d, skipped_oversized=%d: %v", updated, appended, len(summary.OversizedFiles), err)
			return summary, ErrUpdateRegistry(fmt.Errorf("updated %d rows, appended %d rows and skipped %d oversized rows before failure: %v", updated, appended, len(summary.OversizedFiles), err), opts.ModelsDir)
		}
		logSyncInfo(fmt.Sprintf("Relationship sync complete: scanned=%d, already_present=%d, missing=%d, updated=%d, appended=%d, skipped_oversized=%d",
			summary.Scanned, summary.ExistingMatched, summary.Missing, summary.Updated, summary.Appended, summary.SkippedOversized))
	}

	return summary, nil
}

// ScanCommittedRelationships walks modelsDir for relationships/*.json files and
// extracts normalized RelationshipSyncRecord entries sorted by model, version,
// and filename.
func ScanCommittedRelationships(modelsDir, modelFilter string) ([]RelationshipSyncRecord, error) {
	info, err := os.Stat(modelsDir)
	if err != nil {
		return nil, ErrUpdateRegistry(err, modelsDir)
	}
	if !info.IsDir() {
		return nil, ErrUpdateRegistry(fmt.Errorf("models path %q is not a directory", modelsDir), modelsDir)
	}

	modelFilter = strings.TrimSpace(modelFilter)
	var records []RelationshipSyncRecord

	walkErr := filepath.WalkDir(modelsDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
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
		pathModel, pathVersion := extractModelVersionFromRelPath(relPath)
		if modelFilter != "" && pathModel != "" && !strings.EqualFold(strings.TrimSpace(pathModel), modelFilter) {
			// Skip reading files belonging to other models when directory name already excludes them.
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return utils.ErrFileRead(err)
		}

		rec, err := parseRelationshipDefinitionFile(data, pathModel, pathVersion, relPath)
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

func extractModelVersionFromRelPath(relPath string) (string, string) {
	parts := strings.Split(filepath.ToSlash(relPath), "/")
	for i, part := range parts {
		if part != "relationships" {
			continue
		}
		switch {
		case i >= 2:
			return parts[0], parts[1]
		case i == 1:
			return parts[0], ""
		}
	}
	return "", ""
}

func parseRelationshipDefinitionFile(data []byte, fallbackModel, fallbackVersion, relPath string) (RelationshipSyncRecord, error) {
	var def _rel.RelationshipDefinition
	if err := json.Unmarshal(data, &def); err != nil {
		modelHint := fallbackModel
		if modelHint == "" {
			modelHint = relPath
		}
		return RelationshipSyncRecord{}, ErrParsingRelationship(err, modelHint)
	}

	modelName := strings.TrimSpace(def.Model.Name)
	if modelName == "" {
		modelName = strings.TrimSpace(fallbackModel)
	}
	if modelName == "" {
		return RelationshipSyncRecord{}, ErrParsingRelationship(fmt.Errorf("relationship %s is missing model.name", relPath), relPath)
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

	fromKinds, toKinds := extractSelectorComponentKinds(def.Selectors)
	rawFields := extractRawRelationshipFields(data)

	return RelationshipSyncRecord{
		Model:              modelName,
		Version:            modelVersion,
		Kind:               strings.TrimSpace(string(def.Kind)),
		Type:               strings.TrimSpace(def.RelationshipType),
		SubType:            strings.TrimSpace(def.SubType),
		SchemaVersion:      strings.TrimSpace(string(def.SchemaVersion)),
		AllowFromKinds:     strings.Join(fromKinds, ", "),
		AllowToKinds:       strings.Join(toKinds, ", "),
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

func extractSelectorComponentKinds(selectors *_rel.SelectorSet) ([]string, []string) {
	if selectors == nil {
		return nil, nil
	}

	fromSeen := make(map[string]struct{})
	toSeen := make(map[string]struct{})
	var fromKinds []string
	var toKinds []string

	appendKinds := func(items []_rel.SelectorItem, seen map[string]struct{}, out *[]string) {
		for _, item := range items {
			kind := "*"
			if item.Kind != nil && strings.TrimSpace(*item.Kind) != "" {
				kind = strings.TrimSpace(*item.Kind)
			}
			if _, exists := seen[kind]; exists {
				continue
			}
			seen[kind] = struct{}{}
			*out = append(*out, kind)
		}
	}

	for _, sel := range *selectors {
		appendKinds(sel.Allow.From, fromSeen, &fromKinds)
		appendKinds(sel.Allow.To, toSeen, &toKinds)
	}
	return fromKinds, toKinds
}

type rawRelationshipJSONFields struct {
	selectors          string
	styles             string
	allowFrom          string
	allowTo            string
	denyFrom           string
	denyTo             string
	completeDefinition string
}

// extractRawRelationshipFields preserves exact raw JSON payloads (including
// v1alpha3 kebab-case metadata.styles and snake_case match_strategy_matrix)
// instead of round-tripping through v1beta3 structs that would drop them.
func extractRawRelationshipFields(data []byte) rawRelationshipJSONFields {
	var fields rawRelationshipJSONFields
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

	if rawSelectors, ok := top["selectors"]; ok && isNonNullJSON(rawSelectors) {
		compacted := compactJSONBytes(rawSelectors)
		if compacted != "" && compacted != "[]" {
			fields.selectors = compacted
		}
		var items []struct {
			Allow *struct {
				From []json.RawMessage `json:"from"`
				To   []json.RawMessage `json:"to"`
			} `json:"allow"`
			Deny *struct {
				From []json.RawMessage `json:"from"`
				To   []json.RawMessage `json:"to"`
			} `json:"deny"`
		}
		if err := json.Unmarshal(rawSelectors, &items); err == nil {
			var allowFrom, allowTo, denyFrom, denyTo []json.RawMessage
			for _, item := range items {
				if item.Allow != nil {
					allowFrom = append(allowFrom, item.Allow.From...)
					allowTo = append(allowTo, item.Allow.To...)
				}
				if item.Deny != nil {
					denyFrom = append(denyFrom, item.Deny.From...)
					denyTo = append(denyTo, item.Deny.To...)
				}
			}
			fields.allowFrom = marshalCompactedRawArray(allowFrom)
			fields.allowTo = marshalCompactedRawArray(allowTo)
			fields.denyFrom = marshalCompactedRawArray(denyFrom)
			fields.denyTo = marshalCompactedRawArray(denyTo)
		}
	}

	return fields
}

func marshalCompactedRawArray(items []json.RawMessage) string {
	if len(items) == 0 {
		return ""
	}
	b, err := json.Marshal(items)
	if err != nil {
		return ""
	}
	return compactJSONBytes(b)
}

func compactJSONBytes(raw []byte) string {
	if !isNonNullJSON(raw) {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return strings.TrimSpace(string(raw))
	}
	return buf.String()
}

func isNonNullJSON(raw []byte) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// ExportRelationshipsCSV writes records as a two-header-row CSV file matching
// the Relationships spreadsheet convention.
func ExportRelationshipsCSV(csvPath string, records []RelationshipSyncRecord) error {
	dir := filepath.Dir(csvPath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return ErrUpdateRegistry(err, csvPath)
		}
	}

	f, err := os.Create(csvPath)
	if err != nil {
		return ErrUpdateRegistry(err, csvPath)
	}

	writer := csv.NewWriter(f)
	if err := writer.Write(relationshipExportNoteRow); err != nil {
		_ = f.Close()
		return ErrUpdateRegistry(err, csvPath)
	}
	if err := writer.Write(relationshipExportHeaders); err != nil {
		_ = f.Close()
		return ErrUpdateRegistry(err, csvPath)
	}
	for _, rec := range records {
		if err := writer.Write(rec.toExportRow()); err != nil {
			_ = f.Close()
			return ErrUpdateRegistry(err, csvPath)
		}
	}

	writer.Flush()
	if err := writer.Error(); err != nil {
		_ = f.Close()
		return ErrUpdateRegistry(err, csvPath)
	}
	if err := f.Close(); err != nil {
		return ErrUpdateRegistry(err, csvPath)
	}
	return nil
}

func (r RelationshipSyncRecord) toExportRow() []string {
	return []string{
		r.Model,
		r.Version,
		r.Kind,
		r.Type,
		r.SubType,
		r.SchemaVersion,
		r.AllowFromKinds,
		r.AllowToKinds,
		r.Description,
		r.Docs,
		r.Styles,
		r.EvalPolicy,
		r.SelectorsDenyFrom,
		r.SelectorsDenyTo,
		r.SelectorsAllowFrom,
		r.SelectorsAllowTo,
		r.Selector,
		r.Filename,
		r.CompleteDefinition,
		r.IsAnnotation,
		r.Status,
		r.PublishToRegistry,
	}
}

func loadExistingRelationshipsFromSheet(ctx context.Context, srv *sheets.Service, spreadsheetID, modelFilter string) (*relationshipSheetIndex, error) {
	resp, err := srv.Spreadsheets.Values.Get(spreadsheetID, relationshipsSheetTitle).Context(ctx).Do()
	if err != nil || resp == nil {
		if err == nil {
			err = fmt.Errorf("empty response reading %q tab", relationshipsSheetTitle)
		}
		return nil, ErrUpdateRegistry(err, relationshipsSheetTitle)
	}
	if resp.HTTPStatusCode != 0 && resp.HTTPStatusCode != 200 {
		return nil, ErrUpdateRegistry(fmt.Errorf("Google Sheets returned HTTP status %d reading %q tab", resp.HTTPStatusCode, relationshipsSheetTitle), relationshipsSheetTitle)
	}

	rows := make([][]string, 0, len(resp.Values))
	for _, rawRow := range resp.Values {
		strRow := make([]string, len(rawRow))
		for i, cell := range rawRow {
			if cell != nil {
				strRow[i] = fmt.Sprint(cell)
			}
		}
		rows = append(rows, strRow)
	}

	return buildRelationshipSheetIndex(rows, modelFilter)
}

func loadExistingRelationshipsFromCSV(csvPath, modelFilter string) (*relationshipSheetIndex, error) {
	f, err := os.Open(csvPath)
	if err != nil {
		return nil, utils.ErrFileRead(err)
	}
	defer func() { _ = f.Close() }()

	reader := utils.NewCSVReader(f)
	reader.FieldsPerRecord = -1
	rows, err := reader.ReadAll()
	if err != nil {
		return nil, utils.ErrFileRead(err)
	}

	return buildRelationshipSheetIndex(rows, modelFilter)
}

func buildRelationshipSheetIndex(rows [][]string, modelFilter string) (*relationshipSheetIndex, error) {
	headerIdx, headers, ok := detectRelationshipHeaderRow(rows)
	if !ok {
		return nil, ErrUpdateRegistry(fmt.Errorf("could not locate column header row containing %q in %s", "Model", relationshipsSheetTitle), relationshipsSheetTitle)
	}

	colIndex := make(map[string]int, len(headers))
	for i, h := range headers {
		norm := normalizeRelationshipHeader(h)
		if norm != "" {
			if _, exists := colIndex[norm]; !exists {
				colIndex[norm] = i
			}
		}
	}

	idx := &relationshipSheetIndex{
		headers:      headers,
		headerRowIdx: headerIdx,
		exactRows:    make(map[string]existingRelationshipRow),
		wildcardKeys: make(map[string]struct{}),
		fallbackKeys: make(map[string]struct{}),
	}

	getCell := func(row []string, keys ...string) string {
		for _, k := range keys {
			if c, found := colIndex[k]; found && c < len(row) {
				return strings.TrimSpace(row[c])
			}
		}
		return ""
	}

	modelFilter = strings.TrimSpace(modelFilter)
	for offset, row := range rows[headerIdx+1:] {
		model := getCell(row, "model")
		if model == "" {
			continue
		}
		if modelFilter != "" && !strings.EqualFold(strings.TrimSpace(model), modelFilter) {
			continue
		}

		version := getCell(row, "version")
		filename := normalizeRelationshipFilename(getCell(row, "filename"))
		if filename != "" {
			if version == "*" {
				idx.wildcardKeys[wildcardRelationshipKey(model, filename)] = struct{}{}
			} else {
				key := exactRelationshipKey(model, version, filename)
				if _, exists := idx.exactRows[key]; !exists {
					idx.exactRows[key] = existingRelationshipRow{
						rowNum: headerIdx + 2 + offset,
						values: row,
					}
				}
			}
			continue
		}

		rawSelector := getCell(row, "selector")
		if !isNonNullJSON([]byte(rawSelector)) {
			continue
		}
		kind := getCell(row, "kind")
		relType := getCell(row, "type")
		subType := getCell(row, "subtype")
		evalPolicy := getCell(row, "evalpolicy")
		idx.fallbackKeys[fallbackRelationshipKey(model, version, kind, relType, subType, evalPolicy, rawSelector)] = struct{}{}
	}

	return idx, nil
}

func detectRelationshipHeaderRow(rows [][]string) (int, []string, bool) {
	isHeaderRow := func(row []string) bool {
		hasModel := false
		hasSecondary := false
		for _, cell := range row {
			switch normalizeRelationshipHeader(cell) {
			case "model":
				hasModel = true
			case "version", "kind", "type", "subtype", "schemaversion",
				"allow.from.kind", "allow.to.kind", "metadata.description",
				"evalpolicy", "selector", "filename", "complete definition",
				"publishtoregistry":
				hasSecondary = true
			}
			if hasModel && hasSecondary {
				return true
			}
		}
		return false
	}

	// Check row 0 first so an actual header row wins over a header-like data row
	// at row 1; otherwise fall back to row 1 for notes-plus-header sheets.
	if len(rows) > 0 && isHeaderRow(rows[0]) {
		return 0, rows[0], true
	}
	if len(rows) > 1 && isHeaderRow(rows[1]) {
		return 1, rows[1], true
	}
	return -1, nil, false
}

func normalizeRelationshipHeader(header string) string {
	return strings.ToLower(strings.TrimSpace(header))
}

func validateDistinctRelationshipCSVPaths(relCSVPath, exportCSVPath string) error {
	relInfo, relErr := os.Stat(relCSVPath)
	exportInfo, exportErr := os.Stat(exportCSVPath)
	if relErr == nil && exportErr == nil && os.SameFile(relInfo, exportInfo) {
		return utils.ErrInvalidArgument(fmt.Errorf("--export-relationships-csv (%s) cannot point to the same file as --relationships-csv (%s)", exportCSVPath, relCSVPath))
	}
	relAbs, relAbsErr := filepath.Abs(relCSVPath)
	exportAbs, exportAbsErr := filepath.Abs(exportCSVPath)
	if relAbsErr == nil && exportAbsErr == nil && filepath.Clean(relAbs) == filepath.Clean(exportAbs) {
		return utils.ErrInvalidArgument(fmt.Errorf("--export-relationships-csv (%s) cannot point to the same file as --relationships-csv (%s)", exportCSVPath, relCSVPath))
	}
	return nil
}

var requiredRelationshipSyncHeaders = []string{
	"version",
	"kind",
	"type",
	"subtype",
	"schemaversion",
	"allow.from.kind",
	"allow.to.kind",
	"selector",
	"filename",
}

func validateRelationshipSheetIndex(index *relationshipSheetIndex, modelsDir string) error {
	if index == nil || len(index.headers) == 0 {
		return ErrUpdateRegistry(fmt.Errorf("Relationships sheet header row is missing or unreadable"), modelsDir)
	}
	if missing := missingRelationshipSyncHeaders(index.headers); len(missing) > 0 {
		return utils.ErrInvalidArgument(fmt.Errorf("Relationships sheet header row must include %s (missing: %s) so synced rows remain complete and deduplicable",
			strings.Join(requiredRelationshipSyncHeaders, ", "),
			strings.Join(missing, ", ")))
	}
	return nil
}

func missingRelationshipSyncHeaders(headers []string) []string {
	present := make(map[string]struct{}, len(headers))
	for _, h := range headers {
		if norm := normalizeRelationshipHeader(h); norm != "" {
			present[norm] = struct{}{}
		}
	}
	var missing []string
	for _, req := range requiredRelationshipSyncHeaders {
		if _, ok := present[req]; !ok {
			missing = append(missing, req)
		}
	}
	return missing
}

func normalizeRelationshipFilename(filename string) string {
	trimmed := strings.TrimSpace(filename)
	if trimmed == "" {
		return ""
	}
	return strings.ToLower(filepath.Base(strings.ReplaceAll(trimmed, "\\", "/")))
}

func exactRelationshipKey(model, version, filename string) string {
	return strings.ToLower(strings.TrimSpace(model)) + "\x00" + strings.TrimSpace(version) + "\x00" + normalizeRelationshipFilename(filename)
}

func wildcardRelationshipKey(model, filename string) string {
	return strings.ToLower(strings.TrimSpace(model)) + "\x00*\x00" + normalizeRelationshipFilename(filename)
}

func canonicalizeSelectorJSON(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !isNonNullJSON([]byte(trimmed)) {
		return ""
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	var parsed interface{}
	if err := dec.Decode(&parsed); err != nil {
		return compactJSONBytes([]byte(trimmed))
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return compactJSONBytes([]byte(trimmed))
	}
	canonical, err := json.Marshal(parsed)
	if err != nil {
		return compactJSONBytes([]byte(trimmed))
	}
	return string(canonical)
}

func fallbackRelationshipKey(model, version, kind, relType, subType, evalPolicy, selector string) string {
	return strings.Join([]string{
		strings.ToLower(strings.TrimSpace(model)),
		strings.TrimSpace(version),
		strings.ToLower(strings.TrimSpace(kind)),
		strings.ToLower(strings.TrimSpace(relType)),
		strings.ToLower(strings.TrimSpace(subType)),
		strings.TrimSpace(evalPolicy),
		canonicalizeSelectorJSON(selector),
	}, "\x00")
}

// FilterMissingRelationships filters scanned records against existing sheet keys,
// includes exact-key matches whose mapped columns changed, and deduplicates
// identical keys within scanned itself without mutating idx.
func FilterMissingRelationships(scanned []RelationshipSyncRecord, idx *relationshipSheetIndex) ([]RelationshipSyncRecord, int) {
	_, _, toExport, matched := reconcileRelationships(scanned, idx)
	return toExport, matched
}

func reconcileRelationships(scanned []RelationshipSyncRecord, idx *relationshipSheetIndex) (missing []RelationshipSyncRecord, updates []relationshipRowUpdate, toExport []RelationshipSyncRecord, matched int) {
	seen := make(map[string]struct{}, len(scanned))

	for _, rec := range scanned {
		exact := exactRelationshipKey(rec.Model, rec.Version, rec.Filename)
		if idx != nil {
			wildcard := wildcardRelationshipKey(rec.Model, rec.Filename)
			if _, ok := idx.wildcardKeys[wildcard]; ok {
				matched++
				continue
			}
			if existing, ok := idx.exactRows[exact]; ok {
				if relationshipsMatchForSheet(rec, existing, idx.headers) {
					matched++
					continue
				}
				if _, dup := seen[exact]; dup {
					matched++
					continue
				}
				seen[exact] = struct{}{}
				updates = append(updates, relationshipRowUpdate{
					rowNum: existing.rowNum,
					record: rec,
				})
				toExport = append(toExport, rec)
				continue
			}
			if isNonNullJSON([]byte(rec.Selector)) {
				versions := []string{rec.Version, "*"}
				policies := []string{""}
				if trimmedPolicy := strings.TrimSpace(rec.EvalPolicy); trimmedPolicy != "" {
					policies = []string{trimmedPolicy, ""}
				}
				matchedFallback := false
				for _, v := range versions {
					for _, p := range policies {
						if _, ok := idx.fallbackKeys[fallbackRelationshipKey(rec.Model, v, rec.Kind, rec.Type, rec.SubType, p, rec.Selector)]; ok {
							matchedFallback = true
							break
						}
					}
					if matchedFallback {
						break
					}
				}
				if matchedFallback {
					matched++
					continue
				}
			}
		}

		if _, dup := seen[exact]; dup {
			matched++
			continue
		}
		seen[exact] = struct{}{}
		missing = append(missing, rec)
		toExport = append(toExport, rec)
	}

	return missing, updates, toExport, matched
}

func relationshipsMatchForSheet(rec RelationshipSyncRecord, existing existingRelationshipRow, headers []string) bool {
	valuesByHeader := recordValuesByHeader(rec)
	for i, header := range headers {
		norm := normalizeRelationshipHeader(header)
		expected, mapped := valuesByHeader[norm]
		if !mapped {
			continue
		}
		actual := ""
		if i < len(existing.values) {
			actual = existing.values[i]
		}
		if !sheetCellValuesEqual(norm, actual, expected) {
			return false
		}
	}
	return true
}

func sheetCellValuesEqual(normHeader, actual, expected string) bool {
	switch normHeader {
	case "model", "metadata.isannotation", "publishtoregistry":
		return strings.EqualFold(strings.TrimSpace(actual), strings.TrimSpace(expected))
	case "filename":
		return normalizeRelationshipFilename(actual) == normalizeRelationshipFilename(expected)
	case "selector",
		"metadata.styles",
		"selectors.deny.from",
		"selectors.deny.to",
		"selectors.allow.from",
		"selectors.allow.to",
		"complete definition":
		return canonicalizeSelectorJSON(actual) == canonicalizeSelectorJSON(expected)
	default:
		return strings.TrimSpace(actual) == strings.TrimSpace(expected)
	}
}

// UpdateRelationshipsInSheet updates changed relationship rows in place using
// Values.BatchUpdate with RAW input mode, writing only contiguous runs of
// mapped header columns so unmapped tracking/formula columns stay untouched.
// Rows containing any mapped cell over 50,000 characters are skipped with a warning.
func UpdateRelationshipsInSheet(ctx context.Context, srv *sheets.Service, spreadsheetID string, sheetHeaders []string, updates []relationshipRowUpdate) (int, []string, error) {
	if len(updates) == 0 {
		return 0, nil, nil
	}

	var prepared [][]*sheets.ValueRange
	var oversized []string

	for _, upd := range updates {
		ranges, tooLargeCol := buildMappedColumnUpdateRanges(upd.rowNum, upd.record, sheetHeaders)
		if tooLargeCol != "" {
			logSyncWarn("Skipping relationship update %s: column %q exceeds Google Sheets %d-character cell limit", upd.record.RelativePath, tooLargeCol, maxSheetCellLength)
			oversized = append(oversized, upd.record.RelativePath)
			continue
		}
		if len(ranges) == 0 {
			continue
		}
		prepared = append(prepared, ranges)
	}

	if len(prepared) == 0 {
		return 0, oversized, nil
	}

	updated := 0
	for start := 0; start < len(prepared); start += relationshipAppendBatchSize {
		end := start + relationshipAppendBatchSize
		if end > len(prepared) {
			end = len(prepared)
		}
		var data []*sheets.ValueRange
		for _, ranges := range prepared[start:end] {
			data = append(data, ranges...)
		}
		resp, err := srv.Spreadsheets.Values.BatchUpdate(spreadsheetID, &sheets.BatchUpdateValuesRequest{
			ValueInputOption: "RAW",
			Data:             data,
		}).Context(ctx).Do()
		if err != nil {
			return updated, oversized, ErrUpdateRegistry(err, relationshipsSheetTitle)
		}
		if resp != nil && resp.HTTPStatusCode != 0 && resp.HTTPStatusCode != 200 {
			return updated, oversized, ErrUpdateRegistry(fmt.Errorf("Google Sheets batchUpdate returned HTTP status %d", resp.HTTPStatusCode), relationshipsSheetTitle)
		}
		updated += end - start
	}

	return updated, oversized, nil
}

func buildMappedColumnUpdateRanges(rowNum int, rec RelationshipSyncRecord, headers []string) ([]*sheets.ValueRange, string) {
	valuesByHeader := recordValuesByHeader(rec)
	var ranges []*sheets.ValueRange
	var runStart int
	var runVals []interface{}

	flush := func() {
		if len(runVals) == 0 {
			return
		}
		startCol := columnIndexToA1(runStart)
		endCol := columnIndexToA1(runStart + len(runVals) - 1)
		rng := fmt.Sprintf("%s!%s%d:%s%d", relationshipsSheetTitle, startCol, rowNum, endCol, rowNum)
		ranges = append(ranges, &sheets.ValueRange{
			Range:          rng,
			MajorDimension: "ROWS",
			Values:         [][]interface{}{runVals},
		})
		runVals = nil
	}

	for i, header := range headers {
		norm := normalizeRelationshipHeader(header)
		val, mapped := valuesByHeader[norm]
		if !mapped {
			flush()
			continue
		}
		if utf8.RuneCountInString(val) > maxSheetCellLength {
			return nil, header
		}
		if len(runVals) == 0 {
			runStart = i
		}
		runVals = append(runVals, val)
	}
	flush()
	return ranges, ""
}

func columnIndexToA1(idx int) string {
	var buf []byte
	for n := idx + 1; n > 0; n = (n - 1) / 26 {
		buf = append(buf, byte('A'+(n-1)%26))
	}
	for i, j := 0, len(buf)-1; i < j; i, j = i+1, j-1 {
		buf[i], buf[j] = buf[j], buf[i]
	}
	return string(buf)
}

// AppendRelationshipsToSheet maps each missing relationship record onto the
// spreadsheet's live header columns and appends rows in batches using RAW input
// mode to avoid formula interpretation. Rows containing a cell over 50,000
// characters are skipped with a warning so they do not reject the batch.
func AppendRelationshipsToSheet(ctx context.Context, srv *sheets.Service, spreadsheetID string, sheetHeaders []string, dataStartRow int, records []RelationshipSyncRecord) (int, []string, error) {
	if len(records) == 0 {
		return 0, nil, nil
	}
	if dataStartRow < 2 {
		dataStartRow = 2
	}

	var rowsToAppend [][]interface{}
	var oversized []string

	for _, rec := range records {
		row, tooLargeCol := mapRecordToSheetHeaders(rec, sheetHeaders)
		if tooLargeCol != "" {
			logSyncWarn("Skipping relationship %s: column %q exceeds Google Sheets %d-character cell limit", rec.RelativePath, tooLargeCol, maxSheetCellLength)
			oversized = append(oversized, rec.RelativePath)
			continue
		}
		if len(row) == 0 {
			continue
		}
		rowsToAppend = append(rowsToAppend, row)
	}

	if len(rowsToAppend) == 0 {
		return 0, oversized, nil
	}

	appendRange := fmt.Sprintf("%s!A%d", relationshipsSheetTitle, dataStartRow)
	appended := 0
	for start := 0; start < len(rowsToAppend); start += relationshipAppendBatchSize {
		end := start + relationshipAppendBatchSize
		if end > len(rowsToAppend) {
			end = len(rowsToAppend)
		}
		batch := rowsToAppend[start:end]
		resp, err := srv.Spreadsheets.Values.Append(spreadsheetID, appendRange, &sheets.ValueRange{
			MajorDimension: "ROWS",
			Range:          appendRange,
			Values:         batch,
		}).InsertDataOption("INSERT_ROWS").ValueInputOption("RAW").Context(ctx).Do()
		if err != nil {
			return appended, oversized, ErrUpdateRegistry(err, relationshipsSheetTitle)
		}
		if resp != nil && resp.HTTPStatusCode != 0 && resp.HTTPStatusCode != 200 {
			return appended, oversized, ErrUpdateRegistry(fmt.Errorf("Google Sheets append returned HTTP status %d", resp.HTTPStatusCode), relationshipsSheetTitle)
		}
		appended += len(batch)
	}

	return appended, oversized, nil
}

func recordValuesByHeader(rec RelationshipSyncRecord) map[string]string {
	return map[string]string{
		"model":                 rec.Model,
		"version":               rec.Version,
		"kind":                  rec.Kind,
		"type":                  rec.Type,
		"subtype":               rec.SubType,
		"schemaversion":         rec.SchemaVersion,
		"allow.from.kind":       rec.AllowFromKinds,
		"allow.to.kind":         rec.AllowToKinds,
		"metadata.description":  rec.Description,
		"metadata.styles":       rec.Styles,
		"evalpolicy":            rec.EvalPolicy,
		"selectors.deny.from":   rec.SelectorsDenyFrom,
		"selectors.deny.to":     rec.SelectorsDenyTo,
		"selectors.allow.from":  rec.SelectorsAllowFrom,
		"selectors.allow.to":    rec.SelectorsAllowTo,
		"selector":              rec.Selector,
		"filename":              rec.Filename,
		"complete definition":   rec.CompleteDefinition,
		"metadata.isannotation": rec.IsAnnotation,
		"status":                rec.Status,
		"publishtoregistry":     rec.PublishToRegistry,
	}
}

func mapRecordToSheetHeaders(rec RelationshipSyncRecord, headers []string) ([]interface{}, string) {
	valuesByHeader := recordValuesByHeader(rec)

	row := make([]interface{}, len(headers))
	lastNonEmpty := -1
	for i, header := range headers {
		norm := normalizeRelationshipHeader(header)
		val, mapped := valuesByHeader[norm]
		if !mapped || val == "" {
			row[i] = ""
			continue
		}
		if utf8.RuneCountInString(val) > maxSheetCellLength {
			return nil, header
		}
		row[i] = val
		lastNonEmpty = i
	}
	if lastNonEmpty < 0 {
		return nil, ""
	}
	// Trim trailing empty cells so right-hand formula/tracking columns stay untouched.
	return row[:lastNonEmpty+1], ""
}
