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
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	auditTestModelHeader = []string{
		"registrant", "modelDisplayName", "model", "category", "subCategory", "description",
		"shape", "primaryColor", "secondaryColor", "styleOverrides", "capabilities",
		"svgColor", "svgWhite", "svgComplete", "isAnnotation", "publishToRegistry",
	}
	auditTestComponentHeader = []string{
		"registrant", "model", "component", "description", "shape", "primaryColor",
		"secondaryColor", "svgColor", "svgWhite", "svgComplete", "styleOverrides",
		"capabilities", "genealogy", "isAnnotation", "status", "version", "schema",
	}
	auditTestRelationshipHeader = []string{
		"Model", "Version", "kind", "type", "subType", "selector", "filename",
		"metadata.isAnnotation", "status", "metadata.styles", "evalPolicy", "publishToRegistry",
	}
)

const auditTestSelector = `[{"allow":{"from":[{"kind":"AlphaComponent"}],"to":[{"kind":"AlphaComponent"}]}}]`

func defaultAuditTestModelRow() map[string]string {
	return map[string]string{
		"registrant":        "GitHub",
		"modelDisplayName":  "Alpha Model",
		"model":             "alpha",
		"category":          "Uncategorized",
		"subCategory":       "Uncategorized",
		"description":       "Alpha description",
		"shape":             "circle",
		"primaryColor":      "#00B39F",
		"secondaryColor":    "#00D3A9",
		"isAnnotation":      "false",
		"publishToRegistry": "TRUE",
	}
}

func defaultAuditTestComponentRow() map[string]string {
	return map[string]string{
		"registrant":     "GitHub",
		"model":          "alpha",
		"component":      "AlphaComponent",
		"description":    "Alpha component description",
		"shape":          "circle",
		"primaryColor":   "#00B39F",
		"secondaryColor": "#00D3A9",
		"isAnnotation":   "FALSE",
		"status":         "TRUE",
		"version":        "v1alpha1",
		"schema":         `{"type":"object","properties":{}}`,
	}
}

func defaultAuditTestRelationshipRow() map[string]string {
	return map[string]string{
		"Model":                 "alpha",
		"Version":               "*",
		"kind":                  "edge",
		"type":                  "parent",
		"subType":               "inventory",
		"selector":              auditTestSelector,
		"filename":              "alpha-rel.json",
		"metadata.isAnnotation": "false",
		"status":                "true",
		"metadata.styles":       `{"line-color":"#00B39F","line-style":"solid"}`,
		"evalPolicy":            "",
		"publishToRegistry":     "TRUE",
		"metadata.description":  "Relationship description",
	}
}

type auditTestFixture struct {
	t         *testing.T
	root      string
	csvDir    string
	modelsDir string
	src       *auditSource
}

func silenceAuditRegistryLogs(t *testing.T) {
	t.Helper()
	oldLog, oldLogError := meshkitRegistryUtils.Log, meshkitRegistryUtils.LogError
	logger := utils.SetupMeshkitLogger("audit-test", false, io.Discard)
	meshkitRegistryUtils.Log, meshkitRegistryUtils.LogError = logger, logger
	t.Cleanup(func() {
		meshkitRegistryUtils.Log, meshkitRegistryUtils.LogError = oldLog, oldLogError
	})
}

func writeAuditTestCSV(t *testing.T, path string, header []string, rows [][]string) {
	t.Helper()
	var buf bytes.Buffer
	writer := csv.NewWriter(&buf)
	notes := make([]string, len(header))
	if len(notes) > 0 {
		notes[0] = "notes"
	}
	require.NoError(t, writer.Write(notes))
	require.NoError(t, writer.Write(header))
	for _, row := range rows {
		padded := make([]string, len(header))
		copy(padded, row)
		require.NoError(t, writer.Write(padded))
	}
	writer.Flush()
	require.NoError(t, writer.Error())
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o600))
}

func auditTestRows(header []string, rows []map[string]string) [][]string {
	result := make([][]string, 0, len(rows))
	for _, row := range rows {
		cells := make([]string, len(header))
		for i, column := range header {
			cells[i] = row[column]
		}
		result = append(result, cells)
	}
	return result
}

func newAuditTestFixture(t *testing.T, modelHeader, componentHeader, relationshipHeader []string, modelRows, componentRows, relationshipRows []map[string]string) *auditTestFixture {
	t.Helper()
	silenceAuditRegistryLogs(t)
	root := t.TempDir()
	csvDir := filepath.Join(root, "sheet")
	modelsDir := filepath.Join(root, "models")
	require.NoError(t, os.MkdirAll(csvDir, 0o755))
	require.NoError(t, os.MkdirAll(modelsDir, 0o755))

	writeAuditTestCSV(t, filepath.Join(csvDir, "Models.csv"), modelHeader, auditTestRows(modelHeader, modelRows))
	writeAuditTestCSV(t, filepath.Join(csvDir, "Components.csv"), componentHeader, auditTestRows(componentHeader, componentRows))
	if relationshipHeader != nil {
		writeAuditTestCSV(t, filepath.Join(csvDir, "Relationships.csv"), relationshipHeader, auditTestRows(relationshipHeader, relationshipRows))
	}

	src, err := loadAuditSourceFromDirectory(csvDir, "")
	require.NoError(t, err)
	return &auditTestFixture{t: t, root: root, csvDir: csvDir, modelsDir: modelsDir, src: src}
}

func defaultAuditTestFixture(t *testing.T) *auditTestFixture {
	t.Helper()
	return newAuditTestFixture(t, auditTestModelHeader, auditTestComponentHeader, auditTestRelationshipHeader,
		[]map[string]string{defaultAuditTestModelRow()},
		[]map[string]string{defaultAuditTestComponentRow()},
		[]map[string]string{defaultAuditTestRelationshipRow()},
	)
}

func auditTestModelPath(modelsDir, model, version string) string {
	return filepath.Join(modelsDir, model, version, "v1.0.0", "model.json")
}

func auditTestComponentPath(modelsDir, model, version, component string) string {
	return filepath.Join(modelsDir, model, version, "v1.0.0", "components", component+".json")
}

func auditTestRelationshipPath(modelsDir, model, version, filename string) string {
	return filepath.Join(modelsDir, model, version, "v1.0.0", "relationships", filename)
}

func writeAuditTestJSON(t *testing.T, path string, value interface{}) {
	t.Helper()
	data, err := json.MarshalIndent(value, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, append(data, '\n'), 0o600))
}

func readAuditTestJSON(t *testing.T, path string) map[string]interface{} {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var value map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &value))
	return value
}

func auditTestNestedMap(t *testing.T, parent map[string]interface{}, key string) map[string]interface{} {
	t.Helper()
	value, ok := parent[key].(map[string]interface{})
	require.True(t, ok, "expected %q to be a JSON object, got %T", key, parent[key])
	return value
}

func (fx *auditTestFixture) writeModel(model, version string) string {
	fx.t.Helper()
	modelCSV, ok := fx.src.modelLookup[auditModelKey(model)]
	require.True(fx.t, ok, "model %q not found in spreadsheet fixture", model)
	definition := modelCSV.CreateModelDefinition(version, "v1.0.0")
	path := auditTestModelPath(fx.modelsDir, model, version)
	writeAuditTestJSON(fx.t, path, definition)
	return path
}

func (fx *auditTestFixture) writeComponent(model, component, version string) string {
	fx.t.Helper()
	componentCSV, ok := fx.src.componentLookup[auditComponentKey(model, component)]
	require.True(fx.t, ok, "component %q/%q not found in spreadsheet fixture", model, component)
	isPublished := false
	if modelCSV, ok := fx.src.modelLookup[auditModelKey(model)]; ok {
		isPublished = strings.EqualFold(strings.TrimSpace(modelCSV.PublishToRegistry), "true")
	}
	definition, err := componentCSV.CreateComponentDefinition(isPublished, "v1.0.0")
	require.NoError(fx.t, err)
	path := auditTestComponentPath(fx.modelsDir, model, version, component)
	writeAuditTestJSON(fx.t, path, definition)
	return path
}

func (fx *auditTestFixture) writeRelationship(model, filename, version string) string {
	fx.t.Helper()
	relationshipCSV, ok := findAuditRelationshipCSV(fx.src.relationships, model, filename, version)
	require.True(fx.t, ok, "relationship %q/%q not found in spreadsheet fixture", model, filename)
	definition, err := auditRelationshipFromCSV(relationshipCSV, version)
	require.NoError(fx.t, err)
	path := auditTestRelationshipPath(fx.modelsDir, model, version, filename)
	writeAuditTestJSON(fx.t, path, definition)
	return path
}

// writeRelationshipAtVersion writes a repository relationship at version from
// the spreadsheet row matching model+filename regardless of the row's Version
// column. It is used to simulate a repository file whose version does not match
// any published spreadsheet row.
func (fx *auditTestFixture) writeRelationshipAtVersion(model, filename, version string) string {
	fx.t.Helper()
	key := auditRelationshipKey(model, filename)
	var relationshipCSV meshkitRegistryUtils.RelationshipCSV
	found := false
	for _, candidate := range fx.src.relationships {
		if !auditRelationshipPublishedCSV(candidate) {
			continue
		}
		if auditRelationshipKey(candidate.Model, auditRelationshipFilename(candidate.Filename)) != key {
			continue
		}
		relationshipCSV = candidate
		found = true
		break
	}
	require.True(fx.t, found, "relationship %q/%q not found in spreadsheet fixture", model, filename)
	definition, err := auditRelationshipFromCSV(relationshipCSV, version)
	require.NoError(fx.t, err)
	path := auditTestRelationshipPath(fx.modelsDir, model, version, filename)
	writeAuditTestJSON(fx.t, path, definition)
	return path
}

// writeRepo writes every published model, component, and relationship in the
// fixture source as if it had been generated from the spreadsheet.
func (fx *auditTestFixture) writeRepo(version string) {
	fx.t.Helper()
	publishedModels := make(map[string]bool)
	for _, modelCSV := range fx.src.models {
		name := strings.TrimSpace(modelCSV.Model)
		if name == "" || !strings.EqualFold(strings.TrimSpace(modelCSV.PublishToRegistry), "true") {
			continue
		}
		publishedModels[name] = true
		fx.writeModel(name, version)
	}
	for _, registrant := range fx.src.components {
		for _, components := range registrant {
			for _, componentCSV := range components {
				if strings.TrimSpace(componentCSV.Component) == "" || !publishedModels[strings.TrimSpace(componentCSV.Model)] {
					continue
				}
				fx.writeComponent(componentCSV.Model, componentCSV.Component, version)
			}
		}
	}
	for _, relationshipCSV := range fx.src.relationships {
		if strings.TrimSpace(relationshipCSV.Model) == "" || auditRelationshipFilename(relationshipCSV.Filename) == "" || !auditRelationshipPublishedCSV(relationshipCSV) {
			continue
		}
		if _, matchesVersion := findAuditRelationshipCSV(fx.src.relationships, relationshipCSV.Model, auditRelationshipFilename(relationshipCSV.Filename), version); !matchesVersion {
			continue
		}
		fx.writeRelationship(relationshipCSV.Model, auditRelationshipFilename(relationshipCSV.Filename), version)
	}
}

func (fx *auditTestFixture) allJSONFiles() []string {
	fx.t.Helper()
	var files []string
	require.NoError(fx.t, filepath.WalkDir(fx.modelsDir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasSuffix(path, ".json") {
			files = append(files, path)
		}
		return nil
	}))
	return files
}

func (fx *auditTestFixture) run(t *testing.T, opts auditOptions) (*auditReport, string, error) {
	t.Helper()
	if opts.Input == "" {
		opts.Input = fx.modelsDir
	}
	if opts.Format == "" {
		opts.Format = auditFormatText
	}
	if opts.SpreadsheetID == "" && opts.Directory == "" {
		opts.Directory = fx.csvDir
	}
	var out bytes.Buffer
	report, err := runAudit(context.Background(), opts, &out, auditDeps{})
	return report, out.String(), err
}

type fakeAuditSheetWriter struct {
	calls         int
	spreadsheetID string
	updates       []auditSyncUpdate
	err           error
}

func (f *fakeAuditSheetWriter) UpdateCells(_ context.Context, spreadsheetID string, updates []auditSyncUpdate) error {
	f.calls++
	f.spreadsheetID = spreadsheetID
	f.updates = append([]auditSyncUpdate(nil), updates...)
	return f.err
}

// runSync loads the fixture source through an injected loader, marks it as a
// spreadsheet source, and installs a fake writer so no network call is made.
func (fx *auditTestFixture) runSync(t *testing.T, writer *fakeAuditSheetWriter, extra auditOptions) (*auditReport, string, error) {
	t.Helper()
	opts := extra
	opts.SpreadsheetID = "sheet-123"
	opts.SpreadsheetCred = "cred"
	opts.Sync = true
	opts.Input = fx.modelsDir
	if opts.Format == "" {
		opts.Format = auditFormatJSON
	}
	var out bytes.Buffer
	report, err := runAudit(context.Background(), opts, &out, auditDeps{
		loadSource: func(_ context.Context, _ auditOptions) (*auditSource, error) {
			src := *fx.src
			src.origin = "spreadsheet:" + opts.SpreadsheetID
			src.spreadsheetID = opts.SpreadsheetID
			src.writer = writer
			return &src, nil
		},
	})
	return report, out.String(), err
}

func filterAuditEntries(entries []auditEntry, match func(auditEntry) bool) []auditEntry {
	var result []auditEntry
	for _, entry := range entries {
		if match(entry) {
			result = append(result, entry)
		}
	}
	return result
}

func auditEntryFields(entry auditEntry) []string {
	fields := make([]string, 0, len(entry.Differences))
	for _, diff := range entry.Differences {
		fields = append(fields, diff.Field)
	}
	return fields
}

func findAuditField(t *testing.T, entry auditEntry, field string) auditFieldDiff {
	t.Helper()
	for _, diff := range entry.Differences {
		if diff.Field == field {
			return diff
		}
	}
	t.Fatalf("field %q not found in differences for %s %s/%s: %v", field, entry.Kind, entry.Model, entry.Name, auditEntryFields(entry))
	return auditFieldDiff{}
}

func auditDifffieldsSet(entry auditEntry) map[string]bool {
	set := make(map[string]bool, len(entry.Differences))
	for _, diff := range entry.Differences {
		set[diff.Field] = true
	}
	return set
}

func syncUpdatesByCell(report *auditReport) map[string]auditSyncUpdate {
	updates := make(map[string]auditSyncUpdate)
	if report == nil || report.Sync == nil {
		return updates
	}
	for _, update := range report.Sync.Updates {
		updates[update.Cell] = update
	}
	return updates
}

func TestAuditFullReportsInSyncAcrossFormats(t *testing.T) {
	fx := defaultAuditTestFixture(t)
	fx.writeRepo("1.0.0")

	// Re-encode every repository file as compact JSON with map-sorted keys so
	// whitespace and key order differ from the generated fixtures.
	for _, path := range fx.allJSONFiles() {
		value := readAuditTestJSON(t, path)
		compact, err := json.Marshal(value)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, compact, 0o600))
	}

	report, output, err := fx.run(t, auditOptions{Format: auditFormatJSON})
	require.NoError(t, err)
	require.NotNil(t, report)
	assert.False(t, report.unresolvedDrift())
	assert.Equal(t, auditSummary{Scanned: 3, InSync: 3}, report.Summary)
	assert.True(t, report.ChangedFiles == false)

	var decoded auditReport
	require.NoError(t, json.Unmarshal([]byte(output), &decoded))
	assert.Equal(t, auditSummary{Scanned: 3, InSync: 3}, decoded.Summary)
	assert.Len(t, decoded.Entries, 3)
	for _, entry := range decoded.Entries {
		assert.Equal(t, auditStatusInSync, entry.Status)
		assert.Empty(t, entry.Differences)
	}
	assert.Contains(t, output, "\n  \"summary\": {")
	assert.Contains(t, output, "models/alpha/1.0.0/v1.0.0/model.json")

	report, output, err = fx.run(t, auditOptions{Format: auditFormatText})
	require.NoError(t, err)
	assert.False(t, report.unresolvedDrift())
	assert.Contains(t, output, "Registry audit (directory:")
	assert.Contains(t, output, "Scanned 3 entries: 3 in sync, 0 out of sync, 0 missing in repo, 0 not in spreadsheet")
	assert.NotContains(t, output, "[out-of-sync]")
	assert.NotContains(t, output, "[in-sync]")
}

func TestAuditFullDetectsModelComponentRelationshipDrift(t *testing.T) {
	fx := defaultAuditTestFixture(t)
	fx.writeRepo("1.0.0")

	modelPath := auditTestModelPath(fx.modelsDir, "alpha", "1.0.0")
	model := readAuditTestJSON(t, modelPath)
	model["displayName"] = "Changed Display Name"
	model["description"] = "Changed model description"
	model["status"] = "ignored"
	auditTestNestedMap(t, model, "registrant")["kind"] = "artifacthub"
	modelMetadata := auditTestNestedMap(t, model, "metadata")
	modelMetadata["primaryColor"] = "#000000"
	modelMetadata["isAnnotation"] = true
	modelMetadata["notCompared"] = "ignored by the audit"
	writeAuditTestJSON(t, modelPath, model)

	componentPath := auditTestComponentPath(fx.modelsDir, "alpha", "1.0.0", "AlphaComponent")
	component := readAuditTestJSON(t, componentPath)
	component["description"] = "Changed component description"
	component["status"] = "ignored"
	componentDefinition := auditTestNestedMap(t, component, "component")
	componentDefinition["version"] = "v2"
	componentDefinition["schema"] = `{"type":"string"}`
	componentMetadata := auditTestNestedMap(t, component, "metadata")
	componentMetadata["genealogy"] = "renamed"
	componentMetadata["isAnnotation"] = true
	componentStyles := auditTestNestedMap(t, component, "styles")
	componentStyles["primaryColor"] = "#111111"
	componentStyles["shape"] = "rectangle"
	writeAuditTestJSON(t, componentPath, component)

	relationshipPath := auditTestRelationshipPath(fx.modelsDir, "alpha", "1.0.0", "alpha-rel.json")
	relationship := readAuditTestJSON(t, relationshipPath)
	relationship["kind"] = "network"
	relationship["type"] = "child"
	relationship["subType"] = "binding"
	relationship["status"] = "ignored"
	relationship["evaluationQuery"] = "some-query"
	relationshipMetadata := auditTestNestedMap(t, relationship, "metadata")
	relationshipMetadata["description"] = "Changed relationship description"
	relationshipMetadata["isAnnotation"] = true
	relationshipStyles := auditTestNestedMap(t, relationshipMetadata, "styles")
	relationshipStyles["line-color"] = "#123456"
	selectors, ok := relationship["selectors"].([]interface{})
	require.True(t, ok, "expected selectors array, got %T", relationship["selectors"])
	require.NotEmpty(t, selectors)
	for _, rawSelector := range selectors {
		selectorSet, ok := rawSelector.(map[string]interface{})
		require.True(t, ok)
		allow := auditTestNestedMap(t, selectorSet, "allow")
		from, ok := allow["from"].([]interface{})
		require.True(t, ok)
		require.NotEmpty(t, from)
		fromItem, ok := from[0].(map[string]interface{})
		require.True(t, ok)
		fromItem["kind"] = "OtherComponent"
	}
	writeAuditTestJSON(t, relationshipPath, relationship)

	report, _, err := fx.run(t, auditOptions{Format: auditFormatJSON})
	require.NoError(t, err)
	require.NotNil(t, report)
	assert.True(t, report.unresolvedDrift())
	assert.Equal(t, auditSummary{Scanned: 3, OutOfSync: 3}, report.Summary)

	modelEntries := filterAuditEntries(report.Entries, func(entry auditEntry) bool { return entry.Kind == auditKindModel })
	require.Len(t, modelEntries, 1)
	modelEntry := modelEntries[0]
	assert.Equal(t, auditStatusOutOfSync, modelEntry.Status)
	assert.Equal(t, 3, modelEntry.SheetRow)
	assert.Equal(t, "Alpha Model", modelEntry.Name)
	assert.Equal(t, "models/alpha/1.0.0/v1.0.0/model.json", modelEntry.Path)
	modelFields := auditDifffieldsSet(modelEntry)
	for _, field := range []string{"displayName", "description", "status", "registrant.kind", "metadata.primaryColor", "metadata.isAnnotation"} {
		assert.True(t, modelFields[field], "expected model diff field %q in %v", field, auditEntryFields(modelEntry))
	}
	assert.False(t, modelFields["metadata.notCompared"], "fields outside the spreadsheet-backed subset must be ignored")
	displayDiff := findAuditField(t, modelEntry, "displayName")
	assert.Equal(t, `"Changed Display Name"`, displayDiff.Repo)
	assert.Equal(t, `"Alpha Model"`, displayDiff.Sheet)

	componentEntries := filterAuditEntries(report.Entries, func(entry auditEntry) bool { return entry.Kind == auditKindComponent })
	require.Len(t, componentEntries, 1)
	componentEntry := componentEntries[0]
	assert.Equal(t, auditStatusOutOfSync, componentEntry.Status)
	assert.Equal(t, 3, componentEntry.SheetRow)
	assert.Equal(t, "AlphaComponent", componentEntry.Name)
	componentFields := auditDifffieldsSet(componentEntry)
	for _, field := range []string{"description", "status", "component.schema", "component.version", "metadata.genealogy", "metadata.isAnnotation", "styles.primaryColor", "styles.shape"} {
		assert.True(t, componentFields[field], "expected component diff field %q in %v", field, auditEntryFields(componentEntry))
	}

	relationshipEntries := filterAuditEntries(report.Entries, func(entry auditEntry) bool { return entry.Kind == auditKindRelationship })
	require.Len(t, relationshipEntries, 1)
	relationshipEntry := relationshipEntries[0]
	assert.Equal(t, auditStatusOutOfSync, relationshipEntry.Status)
	assert.Equal(t, 3, relationshipEntry.SheetRow)
	assert.Equal(t, "alpha-rel.json", relationshipEntry.Name)
	relationshipFields := auditDifffieldsSet(relationshipEntry)
	for _, field := range []string{"kind", "type", "subType", "status", "evaluationQuery", "metadata.description", "metadata.isAnnotation", "metadata.styles", "selectors"} {
		assert.True(t, relationshipFields[field], "expected relationship diff field %q in %v", field, auditEntryFields(relationshipEntry))
	}

	_, textOutput, err := fx.run(t, auditOptions{Format: auditFormatText})
	require.NoError(t, err)
	assert.Contains(t, textOutput, "Scanned 3 entries: 0 in sync, 3 out of sync, 0 missing in repo, 0 not in spreadsheet")
	assert.Contains(t, textOutput, "[out-of-sync] model model=alpha version=1.0.0 name=Alpha Model row=3 path=models/alpha/1.0.0/v1.0.0/model.json")
	assert.Contains(t, textOutput, "displayName: repo=\"Changed Display Name\" sheet=\"Alpha Model\"")
	assert.Contains(t, textOutput, "[out-of-sync] component model=alpha version=1.0.0 name=AlphaComponent row=3")
	assert.Contains(t, textOutput, "[out-of-sync] relationship model=alpha version=1.0.0 name=alpha-rel.json row=3")
	assert.Contains(t, textOutput, `metadata.styles: repo={`)
	assert.Contains(t, textOutput, `"#123456"`)
}

func TestAuditFullReportsMissingDuplicatesAndSkipsRows(t *testing.T) {
	modelRows := []map[string]string{
		defaultAuditTestModelRow(),
		func() map[string]string {
			row := defaultAuditTestModelRow()
			row["description"] = "Duplicate model row description"
			return row
		}(),
		func() map[string]string {
			row := defaultAuditTestModelRow()
			row["model"] = "beta"
			row["modelDisplayName"] = "Beta Model"
			return row
		}(),
		func() map[string]string {
			row := defaultAuditTestModelRow()
			row["model"] = "gamma"
			row["publishToRegistry"] = "FALSE"
			return row
		}(),
		func() map[string]string {
			row := defaultAuditTestModelRow()
			row["model"] = ""
			return row
		}(),
	}
	componentRows := []map[string]string{
		defaultAuditTestComponentRow(),
		func() map[string]string {
			row := defaultAuditTestComponentRow()
			row["description"] = "Duplicate component row description"
			return row
		}(),
		func() map[string]string {
			row := defaultAuditTestComponentRow()
			row["component"] = "OrphanComponent"
			return row
		}(),
		func() map[string]string {
			row := defaultAuditTestComponentRow()
			row["component"] = ""
			return row
		}(),
		func() map[string]string {
			row := defaultAuditTestComponentRow()
			row["model"] = "beta"
			row["component"] = "BetaComponent"
			return row
		}(),
	}
	relationshipRows := []map[string]string{
		defaultAuditTestRelationshipRow(),
		func() map[string]string {
			row := defaultAuditTestRelationshipRow()
			row["filename"] = ""
			return row
		}(),
		func() map[string]string {
			row := defaultAuditTestRelationshipRow()
			row["filename"] = "<blank>"
			return row
		}(),
		func() map[string]string {
			row := defaultAuditTestRelationshipRow()
			row["filename"] = "unpublished.json"
			row["publishToRegistry"] = "FALSE"
			return row
		}(),
		func() map[string]string {
			row := defaultAuditTestRelationshipRow()
			row["filename"] = "gone.json"
			row["Version"] = "1.0.0"
			return row
		}(),
	}
	fx := newAuditTestFixture(t, auditTestModelHeader, auditTestComponentHeader, auditTestRelationshipHeader, modelRows, componentRows, relationshipRows)
	fx.writeModel("alpha", "1.0.0")
	fx.writeComponent("alpha", "AlphaComponent", "1.0.0")
	fx.writeRelationship("alpha", "alpha-rel.json", "1.0.0")

	report, output, err := fx.run(t, auditOptions{Format: auditFormatJSON})
	require.NoError(t, err)
	require.NotNil(t, report)
	assert.Equal(t, auditSummary{Scanned: 9, InSync: 3, OutOfSync: 2, MissingInRepo: 4}, report.Summary)
	assert.True(t, report.unresolvedDrift())

	modelEntries := filterAuditEntries(report.Entries, func(entry auditEntry) bool { return entry.Kind == auditKindModel && entry.Model == "alpha" })
	require.Len(t, modelEntries, 2, "duplicate published model rows must both be audited")
	assert.Equal(t, auditStatusInSync, modelEntries[0].Status)
	assert.Equal(t, 3, modelEntries[0].SheetRow)
	assert.Equal(t, auditStatusOutOfSync, modelEntries[1].Status)
	assert.Equal(t, 4, modelEntries[1].SheetRow)
	assert.Contains(t, findAuditField(t, modelEntries[1], "description").Sheet, "Duplicate model row description")

	betaModels := filterAuditEntries(report.Entries, func(entry auditEntry) bool { return entry.Kind == auditKindModel && entry.Model == "beta" })
	require.Len(t, betaModels, 1)
	assert.Equal(t, auditStatusMissingInRepo, betaModels[0].Status)
	assert.Equal(t, 5, betaModels[0].SheetRow)
	assert.Contains(t, betaModels[0].Message, "model directory is not present")

	gammaModels := filterAuditEntries(report.Entries, func(entry auditEntry) bool { return entry.Model == "gamma" })
	assert.Empty(t, gammaModels, "unpublished model rows are not audited in full mode")

	componentEntries := filterAuditEntries(report.Entries, func(entry auditEntry) bool { return entry.Kind == auditKindComponent && entry.Name == "AlphaComponent" })
	require.Len(t, componentEntries, 2, "duplicate component rows must both be audited")
	assert.Equal(t, auditStatusInSync, componentEntries[0].Status)
	assert.Equal(t, 3, componentEntries[0].SheetRow)
	assert.Equal(t, auditStatusOutOfSync, componentEntries[1].Status)
	assert.Equal(t, 4, componentEntries[1].SheetRow)
	assert.Contains(t, findAuditField(t, componentEntries[1], "description").Sheet, "Duplicate component row description")

	orphanEntries := filterAuditEntries(report.Entries, func(entry auditEntry) bool {
		return entry.Kind == auditKindComponent && entry.Name == "OrphanComponent"
	})
	require.Len(t, orphanEntries, 1)
	assert.Equal(t, auditStatusMissingInRepo, orphanEntries[0].Status)
	assert.Equal(t, 5, orphanEntries[0].SheetRow)
	assert.Contains(t, orphanEntries[0].Message, "component file is not present")

	betaComponentEntries := filterAuditEntries(report.Entries, func(entry auditEntry) bool { return entry.Kind == auditKindComponent && entry.Model == "beta" })
	require.Len(t, betaComponentEntries, 1)
	assert.Equal(t, auditStatusMissingInRepo, betaComponentEntries[0].Status)
	assert.Equal(t, 7, betaComponentEntries[0].SheetRow)
	assert.Contains(t, betaComponentEntries[0].Message, "model directory is not present")

	relationshipEntries := filterAuditEntries(report.Entries, func(entry auditEntry) bool { return entry.Kind == auditKindRelationship })
	require.Len(t, relationshipEntries, 2, "empty, <blank>, and unpublished relationship rows must be skipped")
	assert.Equal(t, auditStatusInSync, relationshipEntries[0].Status)
	assert.Equal(t, 3, relationshipEntries[0].SheetRow)
	assert.Equal(t, auditStatusMissingInRepo, relationshipEntries[1].Status)
	assert.Equal(t, "gone.json", relationshipEntries[1].Name)
	assert.Equal(t, 7, relationshipEntries[1].SheetRow)
	assert.Contains(t, relationshipEntries[1].Message, "relationship file is not present")

	emptyComponents := filterAuditEntries(report.Entries, func(entry auditEntry) bool { return entry.Kind == auditKindComponent && entry.Name == "" })
	assert.Empty(t, emptyComponents)
	assert.Contains(t, output, "\"missingInRepo\": 4")
}

func TestAuditFullExpandsRelationshipsAndAuditsExistingComponentVersions(t *testing.T) {
	relationshipRows := []map[string]string{
		defaultAuditTestRelationshipRow(),
		func() map[string]string {
			row := defaultAuditTestRelationshipRow()
			row["Version"] = "2.0.0"
			row["filename"] = "specific-rel.json"
			return row
		}(),
		func() map[string]string {
			row := defaultAuditTestRelationshipRow()
			row["Model"] = ""
			row["filename"] = "skip.json"
			return row
		}(),
	}
	fx := newAuditTestFixture(t, auditTestModelHeader, auditTestComponentHeader, auditTestRelationshipHeader,
		[]map[string]string{defaultAuditTestModelRow()},
		[]map[string]string{defaultAuditTestComponentRow()},
		relationshipRows)

	fx.writeModel("alpha", "1.0.0")
	fx.writeModel("alpha", "2.0.0")
	fx.writeComponent("alpha", "AlphaComponent", "1.0.0")
	fx.writeRelationship("alpha", "alpha-rel.json", "1.0.0")
	fx.writeRelationship("alpha", "specific-rel.json", "2.0.0")

	report, _, err := fx.run(t, auditOptions{Format: auditFormatJSON})
	require.NoError(t, err)
	require.NotNil(t, report)
	assert.Equal(t, auditSummary{Scanned: 6, InSync: 5, MissingInRepo: 1}, report.Summary)

	modelEntries := filterAuditEntries(report.Entries, func(entry auditEntry) bool { return entry.Kind == auditKindModel })
	require.Len(t, modelEntries, 2)
	for _, entry := range modelEntries {
		assert.Equal(t, auditStatusInSync, entry.Status)
	}
	componentEntries := filterAuditEntries(report.Entries, func(entry auditEntry) bool { return entry.Kind == auditKindComponent })
	require.Len(t, componentEntries, 1, "components are audited only in model versions where the file exists")
	assert.Equal(t, "1.0.0", componentEntries[0].Version)
	assert.Equal(t, auditStatusInSync, componentEntries[0].Status)

	wildcardEntries := filterAuditEntries(report.Entries, func(entry auditEntry) bool {
		return entry.Kind == auditKindRelationship && entry.Name == "alpha-rel.json"
	})
	require.Len(t, wildcardEntries, 2, "version * must expand across every model version directory")
	assert.Equal(t, "1.0.0", wildcardEntries[0].Version)
	assert.Equal(t, auditStatusInSync, wildcardEntries[0].Status)
	assert.Equal(t, 3, wildcardEntries[0].SheetRow)
	assert.Equal(t, "2.0.0", wildcardEntries[1].Version)
	assert.Equal(t, auditStatusMissingInRepo, wildcardEntries[1].Status)
	assert.Equal(t, 3, wildcardEntries[1].SheetRow)

	specificEntries := filterAuditEntries(report.Entries, func(entry auditEntry) bool {
		return entry.Kind == auditKindRelationship && entry.Name == "specific-rel.json"
	})
	require.Len(t, specificEntries, 1)
	assert.Equal(t, "2.0.0", specificEntries[0].Version)
	assert.Equal(t, auditStatusInSync, specificEntries[0].Status)
	assert.Equal(t, 4, specificEntries[0].SheetRow)

	skipped := filterAuditEntries(report.Entries, func(entry auditEntry) bool { return entry.Name == "skip.json" })
	assert.Empty(t, skipped)
}

func TestAuditFullFiltersComponentsByPublishedRegistrantAndReportsAbsentOnce(t *testing.T) {
	componentRows := []map[string]string{
		defaultAuditTestComponentRow(),
		func() map[string]string {
			row := defaultAuditTestComponentRow()
			row["component"] = "MissingComponent"
			return row
		}(),
		func() map[string]string {
			row := defaultAuditTestComponentRow()
			row["registrant"] = "Artifact Hub"
			row["component"] = "OtherRegistrantComponent"
			row["description"] = "Other registrant description"
			return row
		}(),
	}
	fx := newAuditTestFixture(t, auditTestModelHeader, auditTestComponentHeader, auditTestRelationshipHeader,
		[]map[string]string{defaultAuditTestModelRow()}, componentRows, []map[string]string{})
	fx.writeModel("alpha", "1.0.0")
	fx.writeModel("alpha", "2.0.0")
	fx.writeComponent("alpha", "AlphaComponent", "1.0.0")
	fx.writeComponent("alpha", "AlphaComponent", "2.0.0")

	report, _, err := fx.run(t, auditOptions{Format: auditFormatJSON})
	require.NoError(t, err)
	require.NotNil(t, report)
	// 2 model entries + 2 AlphaComponent entries + 1 missing component.
	assert.Equal(t, auditSummary{Scanned: 5, InSync: 4, MissingInRepo: 1}, report.Summary)

	alphaEntries := filterAuditEntries(report.Entries, func(entry auditEntry) bool {
		return entry.Kind == auditKindComponent && entry.Name == "AlphaComponent"
	})
	require.Len(t, alphaEntries, 2)
	assert.Equal(t, "1.0.0", alphaEntries[0].Version)
	assert.Equal(t, "2.0.0", alphaEntries[1].Version)
	for _, entry := range alphaEntries {
		assert.Equal(t, auditStatusInSync, entry.Status)
	}

	missing := filterAuditEntries(report.Entries, func(entry auditEntry) bool {
		return entry.Kind == auditKindComponent && entry.Name == "MissingComponent"
	})
	require.Len(t, missing, 1, "a component absent from every model version must be reported once")
	assert.Equal(t, auditStatusMissingInRepo, missing[0].Status)
	assert.Equal(t, "", missing[0].Version)
	assert.Equal(t, "models/alpha", missing[0].Path)
	assert.Contains(t, missing[0].Message, "not present in any model version")

	other := filterAuditEntries(report.Entries, func(entry auditEntry) bool {
		return entry.Kind == auditKindComponent && entry.Name == "OtherRegistrantComponent"
	})
	assert.Empty(t, other, "component rows from a registrant other than the published model's must not be audited")
}

func TestAuditChangedFilesPrefersPublishedModelRegistrant(t *testing.T) {
	componentRows := []map[string]string{
		func() map[string]string {
			row := defaultAuditTestComponentRow()
			row["registrant"] = "Artifact Hub"
			row["description"] = "Other registrant description"
			return row
		}(),
		defaultAuditTestComponentRow(),
	}
	fx := newAuditTestFixture(t, auditTestModelHeader, auditTestComponentHeader, auditTestRelationshipHeader,
		[]map[string]string{defaultAuditTestModelRow()}, componentRows, []map[string]string{})
	fx.writeModel("alpha", "1.0.0")
	fx.writeComponent("alpha", "AlphaComponent", "1.0.0")

	changedPath := filepath.Join(fx.root, "changed-files.txt")
	require.NoError(t, os.WriteFile(changedPath, []byte("models/alpha/1.0.0/v1.0.0/components/AlphaComponent.json\n"), 0o600))

	report, _, err := fx.run(t, auditOptions{ChangedFiles: changedPath, Format: auditFormatJSON})
	require.NoError(t, err)
	require.NotNil(t, report)
	require.Len(t, report.Entries, 1)
	assert.Equal(t, auditStatusInSync, report.Entries[0].Status)
	assert.Equal(t, 4, report.Entries[0].SheetRow, "the row from the published model's registrant must be selected")
}

func TestAuditChangedFilesMode(t *testing.T) {
	relationshipRows := []map[string]string{
		defaultAuditTestRelationshipRow(),
		func() map[string]string {
			row := defaultAuditTestRelationshipRow()
			row["filename"] = "gone.json"
			row["Version"] = "1.0.0"
			return row
		}(),
		func() map[string]string {
			row := defaultAuditTestRelationshipRow()
			row["filename"] = "version-mismatch.json"
			row["Version"] = "2.0.0"
			return row
		}(),
	}
	fx := newAuditTestFixture(t, auditTestModelHeader, auditTestComponentHeader, auditTestRelationshipHeader,
		[]map[string]string{defaultAuditTestModelRow()},
		[]map[string]string{defaultAuditTestComponentRow()},
		relationshipRows)
	fx.writeRepo("1.0.0")
	// The fixture has a spreadsheet row for gone.json; remove the generated
	// file to simulate a spreadsheet-backed file deleted in a pull request.
	require.NoError(t, os.Remove(auditTestRelationshipPath(fx.modelsDir, "alpha", "1.0.0", "gone.json")))

	// Add an extra component and model that have no spreadsheet rows.
	writeAuditTestJSON(t, auditTestComponentPath(fx.modelsDir, "alpha", "1.0.0", "NotInSheet"), map[string]interface{}{"displayName": "NotInSheet"})
	writeAuditTestJSON(t, auditTestModelPath(fx.modelsDir, "rogue", "1.0.0"), map[string]interface{}{"name": "rogue"})
	// A relationship file exists in 1.0.0, but its only sheet row is for 2.0.0.
	fx.writeRelationshipAtVersion("alpha", "version-mismatch.json", "1.0.0")

	// Drift one component; all other changed entries should be in sync or classified.
	componentPath := auditTestComponentPath(fx.modelsDir, "alpha", "1.0.0", "AlphaComponent")
	component := readAuditTestJSON(t, componentPath)
	component["description"] = "Drifted component description"
	writeAuditTestJSON(t, componentPath, component)

	changedPath := filepath.Join(fx.root, "changed-files.txt")
	changedList := strings.Join([]string{
		"models/alpha/1.0.0/v1.0.0/model.json",
		"./models/alpha/1.0.0/v1.0.0/components/AlphaComponent.json",
		"models/alpha/1.0.0/v1.0.0/components/NotInSheet.json",
		`models\alpha\1.0.0\v1.0.0\components\NotInSheet.json`,
		"models/rogue/1.0.0/v1.0.0/model.json",
		"models/alpha/1.0.0/v1.0.0/relationships/gone.json",
		"models/alpha/1.0.0/v1.0.0/relationships/alpha-rel.json",
		"models/alpha/1.0.0/v1.0.0/relationships/version-mismatch.json",
		"models/alpha/1.0.0/v1.0.0/relationships/deleted-not-in-sheet.json",
		"models/alpha/1.0.0/v1.0.0/README.md",
		"models/alpha/1.0.0/v1.0.0/components/AlphaComponent.txt",
		"mesheryctl/internal/cli/root/registry/registry.go",
		"",
	}, "\n")
	require.NoError(t, os.WriteFile(changedPath, []byte(changedList), 0o600))

	report, output, err := fx.run(t, auditOptions{ChangedFiles: changedPath, Format: auditFormatJSON})
	require.NoError(t, err)
	require.NotNil(t, report)
	assert.True(t, report.ChangedFiles)
	assert.Equal(t, auditSummary{Scanned: 7, InSync: 2, OutOfSync: 1, MissingInRepo: 1, NotInSpreadsheet: 3}, report.Summary)
	assert.True(t, report.unresolvedDrift())

	var decoded auditReport
	require.NoError(t, json.Unmarshal([]byte(output), &decoded))
	assert.True(t, decoded.ChangedFiles)
	assert.Equal(t, 7, decoded.Summary.Scanned)

	findEntry := func(kind, model, version, name string) auditEntry {
		t.Helper()
		for _, entry := range report.Entries {
			if entry.Kind == kind && entry.Model == model && entry.Version == version && entry.Name == name {
				return entry
			}
		}
		t.Fatalf("entry %s %s/%s/%s not found in %+v", kind, model, version, name, report.Entries)
		return auditEntry{}
	}

	modelEntry := findEntry(auditKindModel, "alpha", "1.0.0", "Alpha Model")
	assert.Equal(t, auditStatusInSync, modelEntry.Status)

	componentEntry := findEntry(auditKindComponent, "alpha", "1.0.0", "AlphaComponent")
	assert.Equal(t, auditStatusOutOfSync, componentEntry.Status)
	assert.Equal(t, []string{"description"}, auditEntryFields(componentEntry))

	notInSheetComponent := filterAuditEntries(report.Entries, func(entry auditEntry) bool {
		return entry.Kind == auditKindComponent && entry.Name == "NotInSheet"
	})
	require.Len(t, notInSheetComponent, 1, "duplicate changed-file paths must be de-duplicated")
	assert.Equal(t, auditStatusNotInSpreadsheet, notInSheetComponent[0].Status)
	assert.Equal(t, "models/alpha/1.0.0/v1.0.0/components/NotInSheet.json", notInSheetComponent[0].Path)
	assert.Contains(t, notInSheetComponent[0].Message, "no spreadsheet row matches this component")

	rogue := findEntry(auditKindModel, "rogue", "1.0.0", "rogue")
	assert.Equal(t, auditStatusNotInSpreadsheet, rogue.Status)
	assert.Contains(t, rogue.Message, "no spreadsheet row matches this model")

	gone := findEntry(auditKindRelationship, "alpha", "1.0.0", "gone.json")
	assert.Equal(t, auditStatusMissingInRepo, gone.Status)
	assert.Equal(t, 4, gone.SheetRow)
	assert.Contains(t, gone.Message, "relationship file is not present")

	relInSync := findEntry(auditKindRelationship, "alpha", "1.0.0", "alpha-rel.json")
	assert.Equal(t, auditStatusInSync, relInSync.Status)

	mismatch := findEntry(auditKindRelationship, "alpha", "1.0.0", "version-mismatch.json")
	assert.Equal(t, auditStatusNotInSpreadsheet, mismatch.Status)
	assert.Contains(t, mismatch.Message, "no published spreadsheet row matches this relationship version")

	ignored := filterAuditEntries(report.Entries, func(entry auditEntry) bool {
		return entry.Name == "deleted-not-in-sheet.json" || entry.Kind == "" || strings.HasPrefix(entry.Path, "mesheryctl/")
	})
	assert.Empty(t, ignored)

	// Text output in changed-files mode includes every scoped entry.
	_, textOutput, err := fx.run(t, auditOptions{ChangedFiles: changedPath, Format: auditFormatText})
	require.NoError(t, err)
	assert.Contains(t, textOutput, "Scope: changed files only")
	assert.Contains(t, textOutput, "[in-sync] model model=alpha")
	assert.Contains(t, textOutput, "[not-in-spreadsheet] component model=alpha")
	assert.Contains(t, textOutput, "[missing-in-repo] relationship model=alpha")

	// The --model filter narrows both the source rows and the changed-file scope.
	filtered, _, err := fx.run(t, auditOptions{ChangedFiles: changedPath, Model: "alpha"})
	require.NoError(t, err)
	assert.Len(t, filterAuditEntries(filtered.Entries, func(entry auditEntry) bool { return entry.Model == "rogue" }), 0)
	assert.Equal(t, 6, filtered.Summary.Scanned)
}

func TestAuditSyncAppliesOneWayGitHubToSpreadsheetUpdates(t *testing.T) {
	relationshipHeader := append(append([]string{}, auditTestRelationshipHeader...), "metadata.description")
	fx := newAuditTestFixture(t, auditTestModelHeader, auditTestComponentHeader, relationshipHeader,
		[]map[string]string{defaultAuditTestModelRow()},
		[]map[string]string{defaultAuditTestComponentRow()},
		[]map[string]string{defaultAuditTestRelationshipRow()})
	fx.writeRepo("1.0.0")

	modelPath := auditTestModelPath(fx.modelsDir, "alpha", "1.0.0")
	model := readAuditTestJSON(t, modelPath)
	model["displayName"] = "Repo Display"
	model["description"] = "Repo model description"
	model["status"] = "ignored"
	auditTestNestedMap(t, model, "registrant")["kind"] = "artifacthub"
	auditTestNestedMap(t, model, "category")["name"] = "Observability"
	model["subCategory"] = "Monitoring"
	modelMetadata := auditTestNestedMap(t, model, "metadata")
	modelMetadata["shape"] = "rectangle"
	modelMetadata["primaryColor"] = "#111111"
	modelMetadata["secondaryColor"] = "#222222"
	modelMetadata["isAnnotation"] = true
	modelMetadata["svgColor"] = `<svg id="color"/>`
	modelMetadata["svgWhite"] = `<svg id="white"/>`
	modelMetadata["svgComplete"] = `<svg id="complete"/>`
	writeAuditTestJSON(t, modelPath, model)

	componentPath := auditTestComponentPath(fx.modelsDir, "alpha", "1.0.0", "AlphaComponent")
	component := readAuditTestJSON(t, componentPath)
	component["description"] = "Repo component description"
	component["status"] = "ignored"
	componentDefinition := auditTestNestedMap(t, component, "component")
	componentDefinition["version"] = "v2"
	componentDefinition["schema"] = `{"type":"string"}`
	componentMetadata := auditTestNestedMap(t, component, "metadata")
	componentMetadata["genealogy"] = "Repo Genealogy"
	componentMetadata["isAnnotation"] = true
	componentStyles := auditTestNestedMap(t, component, "styles")
	componentStyles["shape"] = "rectangle"
	componentStyles["primaryColor"] = "#333333"
	componentStyles["secondaryColor"] = "#444444"
	componentStyles["svgColor"] = `<svg id="component-color"/>`
	componentStyles["svgWhite"] = `<svg id="component-white"/>`
	componentStyles["svgComplete"] = `<svg id="component-complete"/>`
	componentStyles["font-size"] = "12px"
	componentStyles["font-weight"] = "bold"
	writeAuditTestJSON(t, componentPath, component)

	relationshipPath := auditTestRelationshipPath(fx.modelsDir, "alpha", "1.0.0", "alpha-rel.json")
	relationship := readAuditTestJSON(t, relationshipPath)
	relationship["kind"] = "network"
	relationship["type"] = "binding"
	relationship["subType"] = "binding"
	relationship["status"] = "ignored"
	relationship["evaluationQuery"] = "some-policy"
	relationshipMetadata := auditTestNestedMap(t, relationship, "metadata")
	relationshipMetadata["description"] = "Repo relationship description"
	relationshipMetadata["isAnnotation"] = true
	relationshipStyles := auditTestNestedMap(t, relationshipMetadata, "styles")
	relationshipStyles["line-color"] = "#123456"
	selectors, ok := relationship["selectors"].([]interface{})
	require.True(t, ok)
	require.NotEmpty(t, selectors)
	for _, rawSelector := range selectors {
		selectorSet, ok := rawSelector.(map[string]interface{})
		require.True(t, ok)
		allow := auditTestNestedMap(t, selectorSet, "allow")
		from, ok := allow["from"].([]interface{})
		require.True(t, ok)
		fromItem, ok := from[0].(map[string]interface{})
		require.True(t, ok)
		fromItem["kind"] = "OtherComponent"
	}
	writeAuditTestJSON(t, relationshipPath, relationship)

	writer := &fakeAuditSheetWriter{}
	report, output, err := fx.runSync(t, writer, auditOptions{})
	require.NoError(t, err)
	require.NotNil(t, report)
	require.NotNil(t, report.Sync)
	assert.Equal(t, auditSyncModeGitHubToSpreadsheet, report.Sync.Mode)
	assert.True(t, report.Sync.Applied)
	require.Len(t, report.Sync.Skipped, 1, "model registrant changes must stay unresolved")
	assert.Equal(t, "registrant.kind", report.Sync.Skipped[0].Field)
	assert.Contains(t, report.Sync.Skipped[0].Reason, "registrant")
	assert.Equal(t, 1, report.Sync.Unresolved)
	assert.Equal(t, 1, writer.calls)
	assert.Equal(t, "sheet-123", writer.spreadsheetID)
	assert.Equal(t, report.Sync.Updates, writer.updates)
	assert.True(t, report.unresolvedDrift(), "ownership drift remains unresolved after sync")
	assert.Contains(t, output, `"mode": "github-to-spreadsheet"`)
	assert.Contains(t, output, `"applied": true`)

	updates := syncUpdatesByCell(report)
	_, hasRegistrantUpdate := updates["'Models'!A3"]
	assert.False(t, hasRegistrantUpdate, "sync must never rewrite the model registrant cell")
	assertUpdate := func(cell, field, current, want string) auditSyncUpdate {
		t.Helper()
		update, ok := updates[cell]
		require.True(t, ok, "expected sync update for cell %s; got %v", cell, updates)
		assert.Equal(t, field, update.Field)
		assert.Equal(t, current, update.Current)
		assert.Equal(t, want, update.New)
		return update
	}

	// Model sheet columns: A registrant, B modelDisplayName, D category,
	// E subCategory, F description, G shape, H primaryColor, I secondaryColor,
	// L svgColor, M svgWhite, N svgComplete, O isAnnotation, P publishToRegistry.
	assertUpdate("'Models'!B3", "displayName", "Alpha Model", "Repo Display")
	assertUpdate("'Models'!D3", "category.name", "Uncategorized", "Observability")
	assertUpdate("'Models'!E3", "subCategory", "Uncategorized", "Monitoring")
	assertUpdate("'Models'!F3", "description", "Alpha description", "Repo model description")
	assertUpdate("'Models'!G3", "metadata.shape", "circle", "rectangle")
	assertUpdate("'Models'!H3", "metadata.primaryColor", "#00B39F", "#111111")
	assertUpdate("'Models'!I3", "metadata.secondaryColor", "#00D3A9", "#222222")
	assertUpdate("'Models'!L3", "metadata.svgColor", "", `<svg id="color"/>`)
	assertUpdate("'Models'!M3", "metadata.svgWhite", "", `<svg id="white"/>`)
	assertUpdate("'Models'!N3", "metadata.svgComplete", "", `<svg id="complete"/>`)
	assertUpdate("'Models'!O3", "metadata.isAnnotation", "false", "true")
	assertUpdate("'Models'!P3", "status", "TRUE", "false")

	// Component sheet columns: D description, E shape, F primaryColor,
	// G secondaryColor, H svgColor, I svgWhite, J svgComplete, K styleOverrides,
	// M genealogy, N isAnnotation, O status, P version, Q schema.
	assertUpdate("'Components'!D3", "description", "Alpha component description", "Repo component description")
	assertUpdate("'Components'!E3", "styles.shape", "circle", "rectangle")
	assertUpdate("'Components'!F3", "styles.primaryColor", "#00B39F", "#333333")
	assertUpdate("'Components'!G3", "styles.secondaryColor", "#00D3A9", "#444444")
	assertUpdate("'Components'!H3", "styles.svgColor", "", `<svg id="component-color"/>`)
	assertUpdate("'Components'!I3", "styles.svgWhite", "", `<svg id="component-white"/>`)
	assertUpdate("'Components'!J3", "styles.svgComplete", "", `<svg id="component-complete"/>`)
	styleUpdate := assertUpdate("'Components'!K3", "styles.font-size", "", `{"font-size":"12px","font-weight":"bold"}`)
	assert.Equal(t, `{"font-size":"12px","font-weight":"bold"}`, styleUpdate.New)
	assertUpdate("'Components'!M3", "metadata.genealogy", "", "Repo Genealogy")
	assertUpdate("'Components'!N3", "metadata.isAnnotation", "FALSE", "true")
	assertUpdate("'Components'!O3", "status", "TRUE", "ignored")
	assertUpdate("'Components'!P3", "component.version", "v1alpha1", "v2")
	assertUpdate("'Components'!Q3", "component.schema", `{"type":"object","properties":{}}`, `{"type":"string"}`)

	// Relationship sheet columns: C kind, D type, E subType, F selector,
	// H metadata.isAnnotation, I status, J metadata.styles, K evalPolicy,
	// M metadata.description.
	assertUpdate("'Relationships'!C3", "kind", "edge", "network")
	assertUpdate("'Relationships'!D3", "type", "parent", "binding")
	assertUpdate("'Relationships'!E3", "subType", "inventory", "binding")
	assertUpdate("'Relationships'!H3", "metadata.isAnnotation", "false", "true")
	assertUpdate("'Relationships'!I3", "status", "true", "ignored")
	assertUpdate("'Relationships'!K3", "evaluationQuery", "", "some-policy")
	assertUpdate("'Relationships'!M3", "metadata.description", "Relationship description", "Repo relationship description")

	selectorUpdate, ok := updates["'Relationships'!F3"]
	require.True(t, ok, "expected selector update in %v", updates)
	assert.Contains(t, selectorUpdate.New, "OtherComponent")
	assert.Contains(t, selectorUpdate.Current, "AlphaComponent")
	stylesUpdate, ok := updates["'Relationships'!J3"]
	require.True(t, ok, "expected metadata.styles update in %v", updates)
	assert.Contains(t, stylesUpdate.New, "#123456")
	assert.Contains(t, stylesUpdate.Current, "#00B39F")

	// Every update must target an explicit sheet and row, never create rows.
	for _, update := range report.Sync.Updates {
		assert.NotZero(t, update.Row)
		assert.NotEmpty(t, update.Cell)
		assert.NotEmpty(t, update.Sheet)
	}
}

func TestAuditSyncWithNoDriftDoesNotCallWriter(t *testing.T) {
	fx := defaultAuditTestFixture(t)
	fx.writeRepo("1.0.0")

	writer := &fakeAuditSheetWriter{}
	report, output, err := fx.runSync(t, writer, auditOptions{})
	require.NoError(t, err)
	require.NotNil(t, report.Sync)
	assert.Equal(t, auditSyncModeGitHubToSpreadsheet, report.Sync.Mode)
	assert.False(t, report.Sync.Applied)
	assert.Empty(t, report.Sync.Updates)
	assert.Empty(t, report.Sync.Skipped)
	assert.Equal(t, 0, report.Sync.Unresolved)
	assert.Equal(t, 0, writer.calls, "an in-sync audit must not issue a Sheets API write")
	assert.False(t, report.unresolvedDrift())
	assert.Contains(t, output, `"updates": []`)
}

func TestAuditSyncSkipsUnmappedMissingAmbiguousAndUnpublishedColumnDrift(t *testing.T) {
	modelRows := []map[string]string{
		defaultAuditTestModelRow(),
		func() map[string]string {
			row := defaultAuditTestModelRow()
			row["model"] = "beta"
			row["modelDisplayName"] = "Beta Model"
			return row
		}(),
	}
	componentRows := []map[string]string{
		defaultAuditTestComponentRow(),
		defaultAuditTestComponentRow(),
	}
	relationshipRows := []map[string]string{
		defaultAuditTestRelationshipRow(),
	}
	fx := newAuditTestFixture(t, auditTestModelHeader, auditTestComponentHeader, auditTestRelationshipHeader,
		modelRows, componentRows, relationshipRows)
	// beta is intentionally missing from the repository.
	fx.writeModel("alpha", "1.0.0")
	fx.writeComponent("alpha", "AlphaComponent", "1.0.0")
	fx.writeRelationship("alpha", "alpha-rel.json", "1.0.0")

	modelPath := auditTestModelPath(fx.modelsDir, "alpha", "1.0.0")
	model := readAuditTestJSON(t, modelPath)
	model["name"] = "wrong-name"
	writeAuditTestJSON(t, modelPath, model)

	componentPath := auditTestComponentPath(fx.modelsDir, "alpha", "1.0.0", "AlphaComponent")
	component := readAuditTestJSON(t, componentPath)
	component["description"] = "Drifted component description"
	writeAuditTestJSON(t, componentPath, component)

	relationshipPath := auditTestRelationshipPath(fx.modelsDir, "alpha", "1.0.0", "alpha-rel.json")
	relationship := readAuditTestJSON(t, relationshipPath)
	auditTestNestedMap(t, relationship, "metadata")["description"] = "Repo relationship description"
	writeAuditTestJSON(t, relationshipPath, relationship)

	writer := &fakeAuditSheetWriter{}
	report, _, err := fx.runSync(t, writer, auditOptions{})
	require.NoError(t, err)
	require.NotNil(t, report.Sync)
	assert.False(t, report.Sync.Applied)
	assert.Empty(t, report.Sync.Updates)
	assert.Equal(t, 0, writer.calls)
	assert.Equal(t, auditSummary{Scanned: 5, OutOfSync: 4, MissingInRepo: 1}, report.Summary)
	assert.Equal(t, 5, report.Sync.Unresolved)
	assert.True(t, report.unresolvedDrift())

	assertSyncSkip := func(kind, field, reasonContains string) {
		t.Helper()
		for _, skip := range report.Sync.Skipped {
			if skip.Kind == kind && (field == "" || skip.Field == field) && strings.Contains(skip.Reason, reasonContains) {
				return
			}
		}
		t.Fatalf("expected %s skip for field %q containing %q; got %+v", kind, field, reasonContains, report.Sync.Skipped)
	}
	assertSyncSkip(auditKindModel, "name", "no spreadsheet column is mapped for this field")
	assertSyncSkip(auditKindModel, "", "missing from the repository")
	assertSyncSkip(auditKindComponent, "", "multiple spreadsheet rows match this entry")
	assertSyncSkip(auditKindRelationship, "metadata.description", `the Relationships sheet has no "metadata.description" column`)
}

func TestAuditSyncChangedFilesSkipsNotInSpreadsheet(t *testing.T) {
	fx := defaultAuditTestFixture(t)
	fx.writeRepo("1.0.0")
	writeAuditTestJSON(t, auditTestComponentPath(fx.modelsDir, "alpha", "1.0.0", "NotInSheet"), map[string]interface{}{"displayName": "NotInSheet"})

	modelPath := auditTestModelPath(fx.modelsDir, "alpha", "1.0.0")
	model := readAuditTestJSON(t, modelPath)
	model["displayName"] = "Repo Display"
	writeAuditTestJSON(t, modelPath, model)

	changedPath := filepath.Join(fx.root, "changed.txt")
	require.NoError(t, os.WriteFile(changedPath, []byte(strings.Join([]string{
		"models/alpha/1.0.0/v1.0.0/model.json",
		"models/alpha/1.0.0/v1.0.0/components/NotInSheet.json",
	}, "\n")), 0o600))

	writer := &fakeAuditSheetWriter{}
	report, _, err := fx.runSync(t, writer, auditOptions{ChangedFiles: changedPath})
	require.NoError(t, err)
	require.NotNil(t, report.Sync)
	assert.True(t, report.ChangedFiles)
	assert.Equal(t, auditSummary{Scanned: 2, OutOfSync: 1, NotInSpreadsheet: 1}, report.Summary)
	assert.True(t, report.Sync.Applied)
	require.Len(t, report.Sync.Updates, 1)
	assert.Equal(t, "'Models'!B3", report.Sync.Updates[0].Cell)
	assert.Equal(t, "Repo Display", report.Sync.Updates[0].New)
	assert.Equal(t, 1, report.Sync.Unresolved)
	require.Len(t, report.Sync.Skipped, 1)
	assert.Equal(t, auditKindComponent, report.Sync.Skipped[0].Kind)
	assert.Equal(t, "NotInSheet", report.Sync.Skipped[0].Name)
	assert.Contains(t, report.Sync.Skipped[0].Reason, "no matching spreadsheet row exists")
	assert.True(t, report.unresolvedDrift(), "unresolved not-in-spreadsheet drift keeps the audit failing after sync")
}

func TestAuditSyncSkipsColumnMissingFromSheet(t *testing.T) {
	modelHeader := []string{
		"registrant", "modelDisplayName", "model", "category", "subCategory",
		"shape", "primaryColor", "secondaryColor", "isAnnotation", "publishToRegistry",
	}
	fx := newAuditTestFixture(t, modelHeader, auditTestComponentHeader, auditTestRelationshipHeader,
		[]map[string]string{defaultAuditTestModelRow()},
		[]map[string]string{defaultAuditTestComponentRow()},
		[]map[string]string{})
	fx.writeModel("alpha", "1.0.0")
	fx.writeComponent("alpha", "AlphaComponent", "1.0.0")

	modelPath := auditTestModelPath(fx.modelsDir, "alpha", "1.0.0")
	model := readAuditTestJSON(t, modelPath)
	model["description"] = "Description with no spreadsheet column"
	writeAuditTestJSON(t, modelPath, model)

	writer := &fakeAuditSheetWriter{}
	report, _, err := fx.runSync(t, writer, auditOptions{})
	require.NoError(t, err)
	require.NotNil(t, report.Sync)
	assert.False(t, report.Sync.Applied)
	assert.Empty(t, report.Sync.Updates)
	assert.Equal(t, 0, writer.calls)
	assert.Equal(t, 1, report.Sync.Unresolved)
	require.Len(t, report.Sync.Skipped, 1)
	assert.Equal(t, "description", report.Sync.Skipped[0].Field)
	assert.Contains(t, report.Sync.Skipped[0].Reason, `the Models sheet has no "description" column`)
	assert.True(t, report.unresolvedDrift())
}

func TestAuditSyncWriterErrorIsReportedAsAuditError(t *testing.T) {
	fx := defaultAuditTestFixture(t)
	fx.writeRepo("1.0.0")
	modelPath := auditTestModelPath(fx.modelsDir, "alpha", "1.0.0")
	model := readAuditTestJSON(t, modelPath)
	model["displayName"] = "Repo Display"
	writeAuditTestJSON(t, modelPath, model)

	writer := &fakeAuditSheetWriter{err: errors.New("sheets api unavailable")}
	report, output, err := fx.runSync(t, writer, auditOptions{})
	require.Error(t, err)
	assert.Nil(t, report)
	assert.Empty(t, output, "output must not claim sync succeeded when the writer failed")
	assert.Equal(t, ErrAuditCode, meshkiterrors.GetCode(err))
	assert.Contains(t, err.Error(), "applying 1 cell update(s) to spreadsheet sheet-123")
	assert.Contains(t, err.Error(), "sheets api unavailable")
	assert.Equal(t, 1, writer.calls)
}

func TestAuditSyncRequiresWritableSpreadsheetSource(t *testing.T) {
	fx := defaultAuditTestFixture(t)
	fx.writeRepo("1.0.0")
	var out bytes.Buffer
	report, err := runAudit(context.Background(), auditOptions{
		SpreadsheetID:   "sheet-123",
		SpreadsheetCred: "cred",
		Input:           fx.modelsDir,
		Format:          auditFormatText,
		Sync:            true,
	}, &out, auditDeps{
		loadSource: func(_ context.Context, _ auditOptions) (*auditSource, error) {
			// A directory-backed source has no spreadsheet writer.
			return fx.src, nil
		},
	})
	require.Error(t, err)
	assert.Nil(t, report)
	assert.Equal(t, ErrAuditCode, meshkiterrors.GetCode(err))
	assert.Contains(t, err.Error(), "spreadsheet sync requires a Google Spreadsheet source")
	assert.Empty(t, out.String())
}

func TestAuditOptionsValidate(t *testing.T) {
	dir := t.TempDir()
	changedFile := filepath.Join(dir, "changed.txt")
	require.NoError(t, os.WriteFile(changedFile, []byte("models/alpha/1.0.0/v1.0.0/model.json\n"), 0o600))

	tests := []struct {
		name        string
		opts        auditOptions
		wantErrText string
	}{
		{
			name:        "neither source",
			opts:        auditOptions{},
			wantErrText: "specify exactly one registry source",
		},
		{
			name:        "both sources",
			opts:        auditOptions{SpreadsheetID: "id", SpreadsheetCred: "cred", Directory: dir},
			wantErrText: "specify exactly one registry source",
		},
		{
			name:        "spreadsheet id without credential",
			opts:        auditOptions{SpreadsheetID: "id"},
			wantErrText: "--spreadsheet-cred is required with --spreadsheet-id",
		},
		{
			name:        "sync with directory source",
			opts:        auditOptions{Directory: dir, Sync: true},
			wantErrText: "--sync requires a Google Spreadsheet source and cannot be used with --directory",
		},
		{
			name:        "invalid format",
			opts:        auditOptions{Directory: dir, Format: "yaml"},
			wantErrText: `invalid --format "yaml"`,
		},
		{
			name:        "missing changed files list",
			opts:        auditOptions{Directory: dir, ChangedFiles: filepath.Join(dir, "does-not-exist.txt")},
			wantErrText: "cannot read --changed-files",
		},
		{
			name:        "changed files path is a directory",
			opts:        auditOptions{Directory: dir, ChangedFiles: dir},
			wantErrText: "is a directory; pass a file listing changed paths",
		},
		{
			name: "valid directory source",
			opts: auditOptions{Directory: dir},
		},
		{
			name: "valid directory source with json format and changed files",
			opts: auditOptions{Directory: dir, Format: "JSON", ChangedFiles: changedFile},
		},
		{
			name: "valid spreadsheet source with sync",
			opts: auditOptions{SpreadsheetID: "id", SpreadsheetCred: "cred", Format: auditFormatJSON, Sync: true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.opts.validate()
			if tt.wantErrText == "" {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
			assert.Contains(t, err.Error(), tt.wantErrText)
		})
	}
}

func TestAuditCommandRegistrationAndArgumentValidation(t *testing.T) {
	assert.Contains(t, availableSubcommands, auditCmd)
	assert.Equal(t, "audit", auditCmd.Use)
	for _, flagName := range []string{"spreadsheet-id", "spreadsheet-cred", "directory", "model", "input", "format", "changed-files", "sync"} {
		assert.NotNil(t, auditCmd.Flags().Lookup(flagName), "expected audit flag %q", flagName)
	}
	assert.Equal(t, auditFormatText, auditCmd.Flags().Lookup("format").DefValue)
	assert.Equal(t, "d", auditCmd.Flags().Lookup("directory").Shorthand)
	assert.Equal(t, "m", auditCmd.Flags().Lookup("model").Shorthand)
	assert.Equal(t, "i", auditCmd.Flags().Lookup("input").Shorthand)

	err := auditCmd.Args(auditCmd, []string{"unexpected"})
	require.Error(t, err)
	assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
	assert.Contains(t, err.Error(), "registry audit takes no arguments")

	require.NoError(t, auditCmd.Args(auditCmd, nil))
}

func TestAuditCommandReturnsDriftError(t *testing.T) {
	fx := defaultAuditTestFixture(t)
	fx.writeRepo("1.0.0")
	modelPath := auditTestModelPath(fx.modelsDir, "alpha", "1.0.0")
	model := readAuditTestJSON(t, modelPath)
	model["displayName"] = "Repo Display"
	writeAuditTestJSON(t, modelPath, model)

	flags := auditCmd.Flags()
	flagDefaults := map[string]string{
		"spreadsheet-id":   "",
		"spreadsheet-cred": "",
		"directory":        "",
		"model":            "",
		"input":            "",
		"format":           auditFormatText,
		"changed-files":    "",
		"sync":             "false",
	}
	t.Cleanup(func() {
		for name, value := range flagDefaults {
			_ = flags.Set(name, value)
		}
	})
	require.NoError(t, flags.Set("directory", fx.csvDir))
	require.NoError(t, flags.Set("input", fx.modelsDir))
	require.NoError(t, flags.Set("format", auditFormatJSON))

	var out bytes.Buffer
	auditCmd.SetOut(&out)
	t.Cleanup(func() { auditCmd.SetOut(nil) })

	err := auditCmd.RunE(auditCmd, nil)
	require.Error(t, err)
	assert.Equal(t, ErrAuditDriftCode, meshkiterrors.GetCode(err))
	assert.Contains(t, err.Error(), "audited 3 entries: 1 out of sync")
	assert.Contains(t, err.Error(), "Registry definitions are out of sync with the spreadsheet")
	assert.Contains(t, out.String(), `"status": "out-of-sync"`)
	assert.Contains(t, out.String(), `"field": "displayName"`)
	assert.Contains(t, out.String(), `"repo": "\"Repo Display\""`)
}

func TestAuditCommandReturnsNilWhenInSync(t *testing.T) {
	fx := defaultAuditTestFixture(t)
	fx.writeRepo("1.0.0")

	flags := auditCmd.Flags()
	t.Cleanup(func() {
		for name, value := range map[string]string{
			"spreadsheet-id":   "",
			"spreadsheet-cred": "",
			"directory":        "",
			"model":            "",
			"input":            "",
			"format":           auditFormatText,
			"changed-files":    "",
			"sync":             "false",
		} {
			_ = flags.Set(name, value)
		}
	})
	require.NoError(t, flags.Set("directory", fx.csvDir))
	require.NoError(t, flags.Set("input", fx.modelsDir))
	require.NoError(t, flags.Set("format", auditFormatJSON))

	var out bytes.Buffer
	auditCmd.SetOut(&out)
	t.Cleanup(func() { auditCmd.SetOut(nil) })

	require.NoError(t, auditCmd.RunE(auditCmd, nil))
	assert.Contains(t, out.String(), `"inSync": 3`)
}

func TestAuditCommandRoutesRegistryLogsAwayFromStdout(t *testing.T) {
	fx := defaultAuditTestFixture(t)
	fx.writeRepo("1.0.0")

	previous := meshkitRegistryUtils.Log
	t.Cleanup(func() { meshkitRegistryUtils.Log = previous })
	var registryLogs bytes.Buffer
	// SetupLogger with debugLevel=false forces debug logging, so any
	// "Parsing ..." notices from meshkit would be captured here.
	meshkitRegistryUtils.Log = meshkitRegistryUtils.SetupLogger("audit-test", false, &registryLogs)

	flags := auditCmd.Flags()
	t.Cleanup(func() {
		for name, value := range map[string]string{
			"spreadsheet-id":   "",
			"spreadsheet-cred": "",
			"directory":        "",
			"model":            "",
			"input":            "",
			"format":           auditFormatText,
			"changed-files":    "",
			"sync":             "false",
		} {
			_ = flags.Set(name, value)
		}
	})
	require.NoError(t, flags.Set("directory", fx.csvDir))
	require.NoError(t, flags.Set("input", fx.modelsDir))
	require.NoError(t, flags.Set("format", auditFormatJSON))

	var out bytes.Buffer
	auditCmd.SetOut(&out)
	t.Cleanup(func() { auditCmd.SetOut(nil) })

	require.NoError(t, auditCmd.RunE(auditCmd, nil))
	assert.Empty(t, registryLogs.String(), "registry parsing notices must not go through the configured stdout logger")
	var report auditReport
	require.NoError(t, json.Unmarshal(out.Bytes(), &report), "--format json must emit only the JSON report on stdout")
	assert.Equal(t, 3, report.Summary.Scanned)
	assert.Equal(t, 3, report.Summary.InSync)
}

func TestAuditCommandRejectsInvalidSpreadsheetCredential(t *testing.T) {
	flags := auditCmd.Flags()
	t.Cleanup(func() {
		for name, value := range map[string]string{
			"spreadsheet-id":   "",
			"spreadsheet-cred": "",
			"directory":        "",
			"model":            "",
			"input":            "",
			"format":           auditFormatText,
			"changed-files":    "",
			"sync":             "false",
		} {
			_ = flags.Set(name, value)
		}
	})
	require.NoError(t, flags.Set("spreadsheet-id", "sheet-123"))
	require.NoError(t, flags.Set("spreadsheet-cred", "not-a-valid-service-account-credential"))
	require.NoError(t, flags.Set("input", t.TempDir()))

	err := auditCmd.RunE(auditCmd, nil)
	require.Error(t, err)
	assert.Equal(t, ErrSheetCredentialCode, meshkiterrors.GetCode(err))
	assert.Contains(t, err.Error(), "Invalid Google Sheets credential")
}

func TestAuditErrorsFormat(t *testing.T) {
	cause := errors.New("permission denied reading sheet")
	auditErr := ErrAudit(cause, "loading the Models CSV")
	require.Error(t, auditErr)
	assert.Equal(t, ErrAuditCode, meshkiterrors.GetCode(auditErr))
	assert.Contains(t, meshkiterrors.GetSDescription(auditErr), "Unable to audit registry definitions")
	assert.Contains(t, auditErr.Error(), "loading the Models CSV: permission denied reading sheet")

	driftErr := ErrAuditDrift(auditSummary{Scanned: 5, InSync: 1, OutOfSync: 2, MissingInRepo: 1, NotInSpreadsheet: 1}, 3)
	require.Error(t, driftErr)
	assert.Equal(t, ErrAuditDriftCode, meshkiterrors.GetCode(driftErr))
	assert.Contains(t, meshkiterrors.GetSDescription(driftErr), "Registry definitions are out of sync with the spreadsheet")
	assert.Contains(t, driftErr.Error(), "audited 5 entries: 2 out of sync, 1 missing in repo, 1 not in spreadsheet, 3 unresolved after sync")
}

func TestAuditSheetCSVAndCellHelpers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sheet.csv")
	content := strings.Join([]string{
		"notes,,,",
		"\ufeffModel, ,Kind, Status ,Status",
		"alpha,ignored,edge,old,new",
		"beta,ignored,network,,other",
	}, "\n")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))

	sheet, err := parseAuditSheetCSV("Models", path)
	require.NoError(t, err)
	require.Len(t, sheet.Rows, 2)
	assert.Equal(t, 3, sheet.Rows[0].Row)
	assert.Equal(t, 4, sheet.Rows[1].Row)
	assert.Equal(t, "alpha", sheet.rowsValueForTest(0, "model"))
	assert.Equal(t, "new", sheet.rowsValueForTest(0, "status"), "later duplicate headers win, matching meshkit's CSV parser")
	assert.Equal(t, "other", sheet.rowsValueForTest(1, "status"))
	col, ok := sheet.Column("Status")
	assert.True(t, ok)
	assert.Equal(t, 4, col)
	_, ok = sheet.Column("")
	assert.False(t, ok)
	_, ok = sheet.Column("missing")
	assert.False(t, ok)
	assert.True(t, sheet.HasColumn("MODEL"))
	assert.Equal(t, `"new"`, auditShowValue(sheet.Rows[0].Cells[4], true))

	assert.Equal(t, "A", auditColumnLetters(0))
	assert.Equal(t, "Z", auditColumnLetters(25))
	assert.Equal(t, "AA", auditColumnLetters(26))
	assert.Equal(t, "AB", auditColumnLetters(27))
	assert.Equal(t, "AZ", auditColumnLetters(51))
	assert.Equal(t, "BA", auditColumnLetters(52))
	assert.Equal(t, "ZZ", auditColumnLetters(701))
	assert.Equal(t, "AAA", auditColumnLetters(702))
	assert.Equal(t, "", auditColumnLetters(-1))
	assert.Equal(t, "'Models'!K3", auditCellReference("Models", 3, 10))
	assert.Equal(t, "'Relationships'!AF12", auditCellReference("Relationships", 12, 31))

	assert.Equal(t, "modeldisplayname", normalizeAuditHeader("\ufeff Model_Display  Name "))
	assert.Equal(t, "metadata.isannotation", normalizeAuditHeader(" Metadata.IsAnnotation "))
	assert.Equal(t, "", normalizeAuditHeader("  "))

	assert.Equal(t, "", auditRelationshipFilename(""))
	assert.Equal(t, "", auditRelationshipFilename(" <blank> "))
	assert.Equal(t, "alpha.json", auditRelationshipFilename(" alpha.json "))
	assert.True(t, auditRelationshipPublishedCSV(meshkitRegistryUtils.RelationshipCSV{PublishToRegistry: ""}))
	assert.True(t, auditRelationshipPublishedCSV(meshkitRegistryUtils.RelationshipCSV{PublishToRegistry: "TRUE"}))
	assert.False(t, auditRelationshipPublishedCSV(meshkitRegistryUtils.RelationshipCSV{PublishToRegistry: " FALSE "}))

	assert.Equal(t, "(missing)", auditMissingValue)
	assert.Equal(t, "abc", auditTruncate("abcdef", 3))
	assert.Equal(t, "ab...", auditTruncate("abcdef", 5))
	assert.Equal(t, "abc", auditTruncate("abc", 5))
	assert.Equal(t, "abcdef", auditTruncate("abcdef", 0))
}

func (s *auditSheet) rowsValueForTest(index int, column string) string {
	return s.rowValue(s.Rows[index], column)
}

func TestAuditRowIndexCursorAndChangedFileNormalization(t *testing.T) {
	index := newAuditRowIndex()
	row3 := &auditSheetRow{Row: 3}
	row5 := &auditSheetRow{Row: 5}
	index.add("alpha", row3)
	index.add("alpha", row5)
	index.add("", &auditSheetRow{Row: 6})
	assert.Len(t, index.all("alpha"), 2)
	assert.Len(t, index.all(""), 0)
	assert.Equal(t, row3, index.next("alpha"))
	assert.Equal(t, row5, index.next("alpha"))
	assert.Nil(t, index.next("alpha"))
	assert.Nil(t, index.next("missing"))
	assert.Equal(t, 0, auditRowNumber(nil))
	assert.Equal(t, 5, auditRowNumber(row5))

	dir := t.TempDir()
	changedPath := filepath.Join(dir, "changed.txt")
	require.NoError(t, os.WriteFile(changedPath, []byte(strings.Join([]string{
		"models/alpha/1.0.0/v1.0.0/model.json",
		"./models/alpha/1.0.0/v1.0.0/model.json",
		`models\alpha\1.0.0\v1.0.0\model.json`,
		"  models/alpha/1.0.0/v1.0.0/components/AlphaComponent.json  ",
		"mesheryctl/internal/cli/root/registry/registry.go",
		"models/alpha/1.0.0/v1.0.0/README.md",
		"",
	}, "\n")), 0o600))
	paths, err := readAuditChangedFiles(changedPath)
	require.NoError(t, err)
	assert.Equal(t, []string{
		"models/alpha/1.0.0/v1.0.0/README.md",
		"models/alpha/1.0.0/v1.0.0/components/AlphaComponent.json",
		"models/alpha/1.0.0/v1.0.0/model.json",
	}, paths)
	_, err = readAuditChangedFiles(filepath.Join(dir, "missing.txt"))
	require.Error(t, err)
}

func TestAuditParseChangedPath(t *testing.T) {
	tests := []struct {
		path string
		want auditChangedTarget
		ok   bool
	}{
		{
			path: "models/alpha/1.0.0/v1.0.0/model.json",
			want: auditChangedTarget{kind: auditKindModel, model: "alpha", version: "1.0.0", name: "alpha"},
			ok:   true,
		},
		{
			path: "models/alpha/1.0.0/v1.0.0/components/AlphaComponent.json",
			want: auditChangedTarget{kind: auditKindComponent, model: "alpha", version: "1.0.0", name: "AlphaComponent"},
			ok:   true,
		},
		{
			path: "models/alpha/1.0.0/v1.0.0/relationships/alpha-rel.json",
			want: auditChangedTarget{kind: auditKindRelationship, model: "alpha", version: "1.0.0", name: "alpha-rel.json"},
			ok:   true,
		},
		{path: "models/alpha/1.0.0/v1.0.0/components/.json", ok: false},
		{path: "models/alpha/1.0.0/v1.0.0/relationships/.json", ok: false},
		{path: "models/alpha/1.0.0/v1.0.0/model.yaml", ok: false},
		{path: "models/alpha/1.0.0/v1.0.0/components/AlphaComponent.txt", ok: false},
		{path: "models/alpha/1.0.0/v1.0.0/other/model.json", ok: false},
		{path: "models/alpha/1.0.0/model.json", ok: false},
		{path: "server/meshmodel/alpha/model.json", ok: false},
		{
			path: "models/alpha/v2/v1.0.0/model.json",
			want: auditChangedTarget{kind: auditKindModel, model: "alpha", version: "v2", name: "alpha"},
			ok:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			got, ok := parseAuditChangedPath(tt.path)
			assert.Equal(t, tt.ok, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestAuditJSONDiffAndComparisonHelpers(t *testing.T) {
	before := map[string]interface{}{
		"a": map[string]interface{}{"b": "1", "c": []interface{}{"x", "y"}},
		"d": "same",
		"e": nil,
	}
	after := map[string]interface{}{
		"a": map[string]interface{}{"b": "2", "c": []interface{}{"x", "y", "z"}},
		"d": "same",
	}
	diffs := auditDiffJSON("", before, after)
	fields := make(map[string]auditFieldDiff)
	for _, diff := range diffs {
		fields[diff.Field] = diff
	}
	assert.Contains(t, fields, "a.b")
	assert.Equal(t, `"1"`, fields["a.b"].Repo)
	assert.Equal(t, `"2"`, fields["a.b"].Sheet)
	require.Contains(t, fields, "a.c[2]")
	assert.Equal(t, auditMissingValue, fields["a.c[2]"].Repo)
	assert.Equal(t, `"z"`, fields["a.c[2]"].Sheet)
	// An absent field and an explicit null both compare as missing.
	assert.NoError(t, func() error {
		subsetDiffs := auditDiffJSON("", before, after)
		for _, diff := range subsetDiffs {
			if diff.Field == "e" {
				t.Errorf("absent vs null field must not produce a diff, got %+v", diff)
			}
		}
		return nil
	}())

	subDiffs := auditComparePathList(before, after, []string{"d", "e", "a.b", "a.c"})
	require.Len(t, subDiffs, 2)
	assert.Equal(t, "a.b", subDiffs[0].Field)
	assert.Equal(t, "a.c", subDiffs[1].Field)

	// Scalar equality with large strings must not require JSON re-encoding.
	large := strings.Repeat("x", 1024)
	assert.Empty(t, auditDiffJSON("", map[string]interface{}{"s": large}, map[string]interface{}{"s": large}))
	shown := auditShowValue(large, true)
	assert.Contains(t, shown, "...")
	assert.LessOrEqual(t, len(shown), auditDisplayValueMaxLen)

	assert.NoError(t, func() error {
		if got := auditShowValue("short", false); got != auditMissingValue {
			t.Errorf("missing value display = %q", got)
		}
		if got := auditShowValue("a\"b", true); got != `"a\"b"` {
			t.Errorf("quoted display = %q", got)
		}
		return nil
	}())

	assert.Equal(t, "modeldisplayname", normalizeAuditHeader("modelDisplayName"))
}

func TestAuditRepoRelativePath(t *testing.T) {
	cases := []struct {
		entryPath string
		modelsDir string
		want      string
		wantErr   bool
	}{
		{"models/alpha/1.0.0/v1.0.0/model.json", "/repo/models", "alpha/1.0.0/v1.0.0/model.json", false},
		{"models/alpha/1.0.0/v1.0.0/components/C.json", "/tmp/other", "alpha/1.0.0/v1.0.0/components/C.json", false},
		{"custom/alpha/1.0.0/v1.0.0/model.json", "/tmp/custom", "alpha/1.0.0/v1.0.0/model.json", false},
		{"", "/tmp/models", "", true},
		{"elsewhere/alpha/model.json", "/tmp/models", "", true},
	}
	for _, tt := range cases {
		got, err := auditRepoRelativePath(tt.entryPath, tt.modelsDir)
		if tt.wantErr {
			require.Error(t, err, "entry %q", tt.entryPath)
			continue
		}
		require.NoError(t, err, "entry %q", tt.entryPath)
		assert.Equal(t, tt.want, got, "entry %q", tt.entryPath)
	}
}

func TestAuditRepoPath(t *testing.T) {
	assert.Equal(t, "models/alpha/1.0.0/v1.0.0/model.json",
		auditRepoPath(filepath.Join("/repo", "models"), filepath.Join("/repo", "models", "alpha", "1.0.0", "v1.0.0", "model.json")))
	assert.Equal(t, "models", auditRepoPath("/repo/models", "/repo/models"))
	// Paths outside the models directory fall back to a slash-separated path.
	assert.Equal(t, "/elsewhere/file.json", auditRepoPath("/repo/models", "/elsewhere/file.json"))
}

func TestAuditChangedFilesReportsAllConflictingDuplicatePublishedRows(t *testing.T) {
	duplicateModel := defaultAuditTestModelRow()
	duplicateModel["description"] = "Duplicate model description"
	duplicateComponent := defaultAuditTestComponentRow()
	duplicateComponent["description"] = "Duplicate component description"
	duplicateRelationship := defaultAuditTestRelationshipRow()
	duplicateRelationship["kind"] = "network"

	fx := newAuditTestFixture(t, auditTestModelHeader, auditTestComponentHeader, auditTestRelationshipHeader,
		[]map[string]string{defaultAuditTestModelRow(), duplicateModel},
		[]map[string]string{defaultAuditTestComponentRow(), duplicateComponent},
		[]map[string]string{defaultAuditTestRelationshipRow(), duplicateRelationship})
	fx.writeModel("alpha", "1.0.0")
	fx.writeComponent("alpha", "AlphaComponent", "1.0.0")
	fx.writeRelationship("alpha", "alpha-rel.json", "1.0.0")

	changedPath := filepath.Join(fx.root, "changed-files.txt")
	require.NoError(t, os.WriteFile(changedPath, []byte(strings.Join([]string{
		"models/alpha/1.0.0/v1.0.0/model.json",
		"models/alpha/1.0.0/v1.0.0/components/AlphaComponent.json",
		"models/alpha/1.0.0/v1.0.0/relationships/alpha-rel.json",
	}, "\n")), 0o600))

	report, _, err := fx.run(t, auditOptions{ChangedFiles: changedPath, Format: auditFormatJSON})
	require.NoError(t, err)
	require.NotNil(t, report)
	assert.Equal(t, auditSummary{Scanned: 6, InSync: 3, OutOfSync: 3}, report.Summary)

	for _, kind := range []string{auditKindModel, auditKindComponent, auditKindRelationship} {
		entries := filterAuditEntries(report.Entries, func(entry auditEntry) bool { return entry.Kind == kind })
		require.Len(t, entries, 2, "every duplicate published %s row must be compared", kind)
		assert.Equal(t, auditStatusInSync, entries[0].Status)
		assert.Equal(t, 3, entries[0].SheetRow)
		assert.Equal(t, auditStatusOutOfSync, entries[1].Status)
		assert.Equal(t, 4, entries[1].SheetRow)
	}
}

func TestAuditSyncKeepsUnrepresentableBooleanDiffUnresolved(t *testing.T) {
	row := defaultAuditTestRelationshipRow()
	row["metadata.isAnnotation"] = "true"
	fx := newAuditTestFixture(t, auditTestModelHeader, auditTestComponentHeader, auditTestRelationshipHeader,
		[]map[string]string{defaultAuditTestModelRow()},
		[]map[string]string{defaultAuditTestComponentRow()},
		[]map[string]string{row})
	fx.writeRepo("1.0.0")

	relationshipPath := auditTestRelationshipPath(fx.modelsDir, "alpha", "1.0.0", "alpha-rel.json")
	relationship := readAuditTestJSON(t, relationshipPath)
	auditTestNestedMap(t, relationship, "metadata")["isAnnotation"] = nil
	writeAuditTestJSON(t, relationshipPath, relationship)

	writer := &fakeAuditSheetWriter{}
	report, _, err := fx.runSync(t, writer, auditOptions{})
	require.NoError(t, err)
	require.NotNil(t, report.Sync)
	assert.False(t, report.Sync.Applied)
	assert.Empty(t, report.Sync.Updates)
	assert.Equal(t, 0, writer.calls)
	assert.True(t, report.unresolvedDrift())
	require.Len(t, report.Sync.Skipped, 1)
	assert.Equal(t, "metadata.isAnnotation", report.Sync.Skipped[0].Field)
	assert.Contains(t, report.Sync.Skipped[0].Reason, "not representable")
}

func TestAuditSyncRejectsSharedCellUpdateAgainstInSyncVersion(t *testing.T) {
	fx := newAuditTestFixture(t, auditTestModelHeader, auditTestComponentHeader, auditTestRelationshipHeader,
		[]map[string]string{defaultAuditTestModelRow()}, nil, nil)
	fx.writeModel("alpha", "1.0.0")
	versionTwo := fx.writeModel("alpha", "2.0.0")
	model := readAuditTestJSON(t, versionTwo)
	model["description"] = "Repo drift on version two"
	writeAuditTestJSON(t, versionTwo, model)

	writer := &fakeAuditSheetWriter{}
	report, _, err := fx.runSync(t, writer, auditOptions{})
	require.NoError(t, err)
	require.NotNil(t, report.Sync)
	assert.False(t, report.Sync.Applied)
	assert.Empty(t, report.Sync.Updates)
	assert.Equal(t, 0, writer.calls)
	assert.True(t, report.unresolvedDrift())
	foundConflict := false
	for _, skip := range report.Sync.Skipped {
		if skip.Field == "description" && strings.Contains(skip.Reason, "conflicting repository values") {
			foundConflict = true
		}
	}
	assert.True(t, foundConflict, "shared spreadsheet cell must reject conflicting values from in-sync version; got %+v", report.Sync.Skipped)
}

func TestAuditSyncConflictedCellStaysExcludedAcrossThreeVersions(t *testing.T) {
	fx := newAuditTestFixture(t, auditTestModelHeader, auditTestComponentHeader, auditTestRelationshipHeader,
		[]map[string]string{defaultAuditTestModelRow()}, nil, nil)
	for i, description := range []string{"Repo version one", "Repo version two", "Repo version three"} {
		version := []string{"1.0.0", "2.0.0", "3.0.0"}[i]
		path := fx.writeModel("alpha", version)
		model := readAuditTestJSON(t, path)
		model["description"] = description
		writeAuditTestJSON(t, path, model)
	}

	writer := &fakeAuditSheetWriter{}
	report, _, err := fx.runSync(t, writer, auditOptions{})
	require.NoError(t, err)
	require.NotNil(t, report.Sync)
	assert.False(t, report.Sync.Applied)
	assert.Empty(t, report.Sync.Updates, "a conflicted shared cell must stay excluded for the entire plan")
	assert.Equal(t, 0, writer.calls)
	assert.True(t, report.unresolvedDrift())
	conflictSkips := 0
	for _, skip := range report.Sync.Skipped {
		if strings.Contains(skip.Reason, "conflicting repository values") {
			conflictSkips++
		}
	}
	assert.Equal(t, 3, conflictSkips)
}

func TestAuditSyncRefusesComponentForUnpublishedModel(t *testing.T) {
	modelRow := defaultAuditTestModelRow()
	modelRow["publishToRegistry"] = "FALSE"
	fx := newAuditTestFixture(t, auditTestModelHeader, auditTestComponentHeader, auditTestRelationshipHeader,
		[]map[string]string{modelRow}, []map[string]string{defaultAuditTestComponentRow()}, nil)
	fx.writeModel("alpha", "1.0.0")
	fx.writeComponent("alpha", "AlphaComponent", "1.0.0")

	changedPath := filepath.Join(fx.root, "changed.txt")
	require.NoError(t, os.WriteFile(changedPath, []byte("models/alpha/1.0.0/v1.0.0/components/AlphaComponent.json\n"), 0o600))

	writer := &fakeAuditSheetWriter{}
	report, _, err := fx.runSync(t, writer, auditOptions{ChangedFiles: changedPath})
	require.NoError(t, err)
	require.NotNil(t, report)
	require.Len(t, report.Entries, 1)
	assert.Equal(t, auditStatusNotInSpreadsheet, report.Entries[0].Status)
	assert.False(t, report.Sync.Applied)
	assert.Empty(t, report.Sync.Updates)
	assert.Equal(t, 0, writer.calls)
}

func auditTestLiveValues(sheet *auditSheet) [][]string {
	values := [][]string{{"notes"}, append([]string(nil), sheet.Header...)}
	for _, row := range sheet.Rows {
		values = append(values, append([]string(nil), row.Cells...))
	}
	return values
}

func TestAuditSyncRefusesModelRegistrantTransfer(t *testing.T) {
	fx := defaultAuditTestFixture(t)
	fx.writeRepo("1.0.0")
	modelPath := auditTestModelPath(fx.modelsDir, "alpha", "1.0.0")
	model := readAuditTestJSON(t, modelPath)
	auditTestNestedMap(t, model, "registrant")["kind"] = "artifacthub"
	writeAuditTestJSON(t, modelPath, model)

	writer := &fakeAuditSheetWriter{}
	report, _, err := fx.runSync(t, writer, auditOptions{})
	require.NoError(t, err)
	require.NotNil(t, report.Sync)
	assert.False(t, report.Sync.Applied)
	assert.Empty(t, report.Sync.Updates)
	assert.Equal(t, 0, writer.calls)
	assert.True(t, report.unresolvedDrift())
	require.Len(t, report.Sync.Skipped, 1)
	assert.Equal(t, "registrant.kind", report.Sync.Skipped[0].Field)
	assert.Contains(t, report.Sync.Skipped[0].Reason, "registrant")
}

func TestAuditSyncVerifiesLiveRowPreconditions(t *testing.T) {
	newFixture := func() *auditTestFixture {
		fx := defaultAuditTestFixture(t)
		fx.writeRepo("1.0.0")
		modelPath := auditTestModelPath(fx.modelsDir, "alpha", "1.0.0")
		model := readAuditTestJSON(t, modelPath)
		model["description"] = "Repo model description"
		writeAuditTestJSON(t, modelPath, model)
		return fx
	}
	installLiveReader := func(fx *auditTestFixture, mutate func(values [][]string)) {
		fx.src.readSheetValues = func(_ context.Context, sheetName string) ([][]string, error) {
			var sheet *auditSheet
			switch sheetName {
			case "Models":
				sheet = fx.src.modelSheet
			case "Components":
				sheet = fx.src.componentSheet
			case "Relationships":
				sheet = fx.src.relationshipSheet
			default:
				return nil, errors.New("unexpected sheet " + sheetName)
			}
			values := auditTestLiveValues(sheet)
			if mutate != nil {
				mutate(values)
			}
			return values, nil
		}
	}

	t.Run("unchanged live sheet applies", func(t *testing.T) {
		fx := newFixture()
		installLiveReader(fx, nil)
		writer := &fakeAuditSheetWriter{}
		report, _, err := fx.runSync(t, writer, auditOptions{})
		require.NoError(t, err)
		require.NotNil(t, report.Sync)
		assert.True(t, report.Sync.Applied)
		assert.Equal(t, 1, writer.calls)
	})

	t.Run("changed target cell refuses to overwrite", func(t *testing.T) {
		fx := newFixture()
		installLiveReader(fx, func(values [][]string) {
			values[2][5] = "Concurrent description edit"
		})
		writer := &fakeAuditSheetWriter{}
		report, _, err := fx.runSync(t, writer, auditOptions{})
		require.Error(t, err)
		assert.Nil(t, report)
		assert.Contains(t, err.Error(), "changed from")
		assert.Equal(t, 0, writer.calls)
	})

	t.Run("unrelated edit on target row refuses", func(t *testing.T) {
		fx := newFixture()
		installLiveReader(fx, func(values [][]string) {
			values[2][1] = "Concurrent display edit"
		})
		writer := &fakeAuditSheetWriter{}
		report, _, err := fx.runSync(t, writer, auditOptions{})
		require.Error(t, err)
		assert.Nil(t, report)
		assert.Contains(t, err.Error(), "row 3 in the Models sheet changed")
		assert.Equal(t, 0, writer.calls)
	})

	t.Run("moved row refuses", func(t *testing.T) {
		fx := newFixture()
		installLiveReader(fx, func(values [][]string) {
			moved := append([]string(nil), values[2]...)
			moved[0] = "other"
			moved[1] = "moved"
			values[2] = moved
		})
		writer := &fakeAuditSheetWriter{}
		_, _, err := fx.runSync(t, writer, auditOptions{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "row 3 in the Models sheet changed")
		assert.Equal(t, 0, writer.calls)
	})
}

type failingAuditReportWriter struct{}

func (failingAuditReportWriter) Write([]byte) (int, error) {
	return 0, errors.New("report output closed")
}

func TestAuditRunIncludesCommittedSyncInOutputError(t *testing.T) {
	fx := defaultAuditTestFixture(t)
	fx.writeRepo("1.0.0")
	modelPath := auditTestModelPath(fx.modelsDir, "alpha", "1.0.0")
	model := readAuditTestJSON(t, modelPath)
	model["description"] = "Repo model description"
	writeAuditTestJSON(t, modelPath, model)

	writer := &fakeAuditSheetWriter{}
	opts := auditOptions{
		SpreadsheetID:   "sheet-123",
		SpreadsheetCred: "cred",
		Input:           fx.modelsDir,
		Format:          auditFormatJSON,
		Sync:            true,
	}
	report, err := runAudit(context.Background(), opts, failingAuditReportWriter{}, auditDeps{
		loadSource: func(_ context.Context, _ auditOptions) (*auditSource, error) {
			src := *fx.src
			src.origin = "spreadsheet:sheet-123"
			src.spreadsheetID = "sheet-123"
			src.writer = writer
			return &src, nil
		},
	})
	require.Error(t, err)
	require.NotNil(t, report)
	require.NotNil(t, report.Sync)
	assert.True(t, report.Sync.Applied)
	assert.Equal(t, 1, writer.calls)
	assert.Contains(t, err.Error(), "spreadsheet updates were already applied")
	assert.Contains(t, err.Error(), "committed sync result")
	assert.Contains(t, err.Error(), "'Models'!F3")
	assert.Contains(t, err.Error(), "Repo model description")
}
