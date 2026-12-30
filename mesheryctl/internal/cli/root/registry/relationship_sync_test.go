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
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	mutils "github.com/meshery/meshkit/utils"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/sheets/v4"
)

func writeRelationshipJSONFixture(t *testing.T, modelsDir, model, version, filename, content string) string {
	t.Helper()
	dir := filepath.Join(modelsDir, model, version, "v1.0.0", "relationships")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	path := filepath.Join(dir, filename)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func saveAndResetUpdateGlobals(t *testing.T) {
	t.Helper()

	origLocation := modelLocation
	origModel := modelName
	origSheetID := spreadsheeetID
	origSheetCred := spreadsheeetCred
	origSheetGID := sheetGID
	origCompCSV := componentCSVFilePath
	origSyncRel := syncRelationships
	origExportCSV := exportRelationshipsCSV
	origRelCSV := relationshipsCSVPath
	origDryRun := updateDryRun
	origLogFile := logFile
	origLogDir := logDirPath
	origLog := utils.Log
	origRegistryLog := meshkitRegistryUtils.Log

	t.Cleanup(func() {
		closeUpdateLogFile()
		modelLocation = origLocation
		modelName = origModel
		spreadsheeetID = origSheetID
		spreadsheeetCred = origSheetCred
		sheetGID = origSheetGID
		componentCSVFilePath = origCompCSV
		syncRelationships = origSyncRel
		exportRelationshipsCSV = origExportCSV
		relationshipsCSVPath = origRelCSV
		updateDryRun = origDryRun
		logFile = origLogFile
		logDirPath = origLogDir
		utils.Log = origLog
		meshkitRegistryUtils.Log = origRegistryLog

		updateCmd.Flags().VisitAll(func(f *pflag.Flag) {
			f.Changed = false
		})
	})

	syncRelationships = false
	exportRelationshipsCSV = ""
	relationshipsCSVPath = ""
	updateDryRun = false
	modelName = ""
	componentCSVFilePath = ""
	logFile = nil
	logDirPath = filepath.Join(t.TempDir(), "logs")
}

func newTestSheetServiceCred(t *testing.T, tokenURL string) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	raw, err := json.Marshal(map[string]string{
		"type":         "service_account",
		"client_email": "registry@example.com",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		"token_uri":    tokenURL,
	})
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(raw)
}

func TestScanCommittedRelationships_ExtractsMetadataAndHandlesEdgeCases(t *testing.T) {
	modelsDir := t.TempDir()

	// v1beta2 multi-selector relationship
	writeRelationshipJSONFixture(t, modelsDir, "cert-manager", "v1.21.1", "edge-non-binding-reference-cert.json", `{
  "kind": "edge",
  "type": "non-binding",
  "subType": "reference",
  "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled",
  "evaluationQuery": "policy_eval",
  "metadata": {
    "description": "Links Issuer and ClusterIssuer to Certificate",
    "isAnnotation": false,
    "styles": {"lineColor": "#00B39F", "lineStyle": "solid"}
  },
  "model": {"name": "cert-manager", "model": {"version": "v1.21.1"}},
  "selectors": [
    {"allow": {"from": [{"kind": "ClusterIssuer"}], "to": [{"kind": "Certificate"}]}, "deny": {"from": [], "to": []}},
    {"allow": {"from": [{"kind": "Issuer"}], "to": [{"kind": "Certificate"}]}}
  ]
}`)

	// v1alpha3 relationship with nil kind, kebab-case styles, disabled status,
	// empty model fields (falls back to path), and filename that differs from JSON fields.
	writeRelationshipJSONFixture(t, modelsDir, "meshery-shapes", "0.7.1", "hierarchical-parent-inventory-mismatch.json", `{
  "kind": "edge",
  "type": "non-binding",
  "subType": "reference",
  "schemaVersion": "relationships.meshery.io/v1alpha3",
  "status": "disabled",
  "metadata": {
    "description": "Wildcard source kind",
    "isAnnotation": true,
    "styles": {"line-color": "#112233", "arrow-scale": 1.5}
  },
  "model": {"name": "", "model": {"version": ""}},
  "selectors": [
    {"allow": {"from": [{"kind": null}], "to": [{"kind": "Section"}]}}
  ]
}`)

	records, err := ScanCommittedRelationships(modelsDir, "")
	require.NoError(t, err)
	require.Len(t, records, 2)

	// Sorted alphabetically by model: cert-manager first, meshery-shapes second.
	cm := records[0]
	assert.Equal(t, "cert-manager", cm.Model)
	assert.Equal(t, "v1.21.1", cm.Version)
	assert.Equal(t, "edge", cm.Kind)
	assert.Equal(t, "non-binding", cm.Type)
	assert.Equal(t, "reference", cm.SubType)
	assert.Equal(t, "relationships.meshery.io/v1beta2", cm.SchemaVersion)
	assert.Equal(t, "ClusterIssuer, Issuer", cm.AllowFromKinds)
	assert.Equal(t, "Certificate", cm.AllowToKinds)
	assert.Equal(t, "policy_eval", cm.EvalPolicy)
	assert.Equal(t, "false", cm.IsAnnotation)
	assert.Equal(t, "enabled", cm.Status)
	assert.Equal(t, "true", cm.PublishToRegistry)
	assert.Equal(t, `{"lineColor":"#00B39F","lineStyle":"solid"}`, cm.Styles)
	assert.Equal(t, "edge-non-binding-reference-cert.json", cm.Filename)
	assert.NotEmpty(t, cm.SelectorsAllowFrom)
	assert.NotEmpty(t, cm.SelectorsAllowTo)

	ms := records[1]
	assert.Equal(t, "meshery-shapes", ms.Model)
	assert.Equal(t, "0.7.1", ms.Version)
	// Must read JSON kind/type/subType rather than filename tokens.
	assert.Equal(t, "edge", ms.Kind)
	assert.Equal(t, "non-binding", ms.Type)
	assert.Equal(t, "reference", ms.SubType)
	assert.Equal(t, "relationships.meshery.io/v1alpha3", ms.SchemaVersion)
	assert.Equal(t, "*", ms.AllowFromKinds)
	assert.Equal(t, "Section", ms.AllowToKinds)
	assert.Equal(t, "true", ms.IsAnnotation)
	assert.Equal(t, "disabled", ms.Status)
	assert.Equal(t, "false", ms.PublishToRegistry)
	// Kebab-case v1alpha3 styles must be preserved verbatim rather than dropped.
	assert.Equal(t, `{"line-color":"#112233","arrow-scale":1.5}`, ms.Styles)

	// Model filter returns only the selected model, case-insensitively and ignoring surrounding whitespace.
	filtered, err := ScanCommittedRelationships(modelsDir, "cert-manager")
	require.NoError(t, err)
	require.Len(t, filtered, 1)
	assert.Equal(t, "cert-manager", filtered[0].Model)

	mixedFiltered, err := ScanCommittedRelationships(modelsDir, "  Cert-Manager  ")
	require.NoError(t, err)
	require.Len(t, mixedFiltered, 1)
	assert.Equal(t, "cert-manager", mixedFiltered[0].Model)
}

func TestSyncCommittedRelationships_ModelFilterCaseInsensitive(t *testing.T) {
	root := t.TempDir()
	modelsDir := filepath.Join(root, "models")
	writeRelationshipJSONFixture(t, modelsDir, "alpha", "v1.0.0", "existing.json", `{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled", "model": {"name": "alpha", "model": {"version": "v1.0.0"}},
  "selectors": [{"allow": {"from": [{"kind": "Pod"}], "to": [{"kind": "ConfigMap"}]}}]
}`)
	writeRelationshipJSONFixture(t, modelsDir, "alpha", "v2.0.0", "missing.json", `{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled", "model": {"name": "alpha", "model": {"version": "v2.0.0"}},
  "selectors": [{"allow": {"from": [{"kind": "Pod"}], "to": [{"kind": "Secret"}]}}]
}`)
	writeRelationshipJSONFixture(t, modelsDir, "beta", "v1.0.0", "other.json", `{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled", "model": {"name": "beta", "model": {"version": "v1.0.0"}},
  "selectors": [{"allow": {"from": [{"kind": "Pod"}], "to": [{"kind": "Service"}]}}]
}`)

	relCSV := filepath.Join(root, "existing.csv")
	require.NoError(t, os.WriteFile(relCSV, []byte("notes\nModel,Version,filename\nAlpha,v1.0.0,existing.json\nBETA,v1.0.0,other.json\n"), 0o600))

	for _, filter := range []string{"alpha", "Alpha", "  ALPHA  "} {
		t.Run(filter, func(t *testing.T) {
			outCSV := filepath.Join(t.TempDir(), "out.csv")
			summary, err := SyncCommittedRelationships(context.Background(), relationshipSyncOptions{
				ModelsDir:              modelsDir,
				ModelFilter:            filter,
				RelationshipsCSVPath:   relCSV,
				ExportRelationshipsCSV: outCSV,
			})
			require.NoError(t, err)
			assert.Equal(t, 2, summary.Scanned)
			assert.Equal(t, 1, summary.ExistingMatched)
			assert.Equal(t, 1, summary.Missing)

			f, err := os.Open(outCSV)
			require.NoError(t, err)
			defer func() { _ = f.Close() }()
			rows, err := csv.NewReader(f).ReadAll()
			require.NoError(t, err)
			require.Len(t, rows, 3)

			colIdx := make(map[string]int, len(rows[1]))
			for i, name := range rows[1] {
				colIdx[name] = i
			}
			assert.Equal(t, "alpha", rows[2][colIdx["Model"]])
			assert.Equal(t, "v2.0.0", rows[2][colIdx["Version"]])
			assert.Equal(t, "missing.json", rows[2][colIdx["filename"]])
		})
	}
}

func TestScanCommittedRelationships_Errors(t *testing.T) {
	t.Run("missing models directory", func(t *testing.T) {
		_, err := ScanCommittedRelationships(filepath.Join(t.TempDir(), "missing"), "")
		require.Error(t, err)
		assert.Equal(t, ErrUpdateRegistryCode, meshkiterrors.GetCode(err))
	})

	t.Run("malformed JSON relationship file", func(t *testing.T) {
		modelsDir := t.TempDir()
		writeRelationshipJSONFixture(t, modelsDir, "alpha", "1.0.0", "bad.json", "{not-json")

		_, err := ScanCommittedRelationships(modelsDir, "")
		require.Error(t, err)
		assert.Equal(t, ErrParsingRelationshipCode, meshkiterrors.GetCode(err))
	})
}

func TestFilterMissingRelationships_VersionAndWildcardDeduplication(t *testing.T) {
	// Independent oracle: raw spreadsheet rows matching the external two-row
	// Relationships sheet contract (notes row + header row + data rows).
	// Tests exact version matching, Version == "*" wildcard matching,
	// case/whitespace normalization, missing-version non-match, and blank-filename
	// selector fallback with different JSON object key order and whitespace.
	rawSheetRows := [][]string{
		{"Notes row"},
		{"  MODEL ", "Version", "kind", "type", "subType", "selector", "filename"},
		{" AWS-EB ", "v1.4.0", "edge", "binding", "permission", `[{"allow":{"from":[{"kind":"Role"}],"to":[{"kind":"Bus"}]}}]`, " Shared.JSON "},
		{"cert-manager", "*", "edge", "non-binding", "reference", "", "wildcard.json"},
		{"Istio", "v1.22.0", "Edge", "Network", "Firewall", `[ { "deny": { "to": [], "from": [] }, "allow": { "to": [ { "model": { "name": "k8s" }, "kind": "Service" } ], "from": [ { "kind": "Pod" } ] } } ]`, ""},
		{"envoy", "*", "edge", "network", "firewall", `[{"deny":{"from":[]},"allow":{"from":[{"kind":"Proxy"}]}}]`, "   "},
		{"no-version", "", "edge", "binding", "mount", "", "nv.json"},
	}

	idx, err := buildRelationshipSheetIndex(rawSheetRows, "")
	require.NoError(t, err)

	scanned := []RelationshipSyncRecord{
		{Model: "aws-eb", Version: "v1.4.0", Kind: "edge", Type: "binding", SubType: "permission", Filename: "shared.json", Selector: `[{"allow":{"from":[{"kind":"Role"}],"to":[{"kind":"Bus"}]}}]`},
		{Model: "aws-eb", Version: "v1.5.0", Kind: "edge", Type: "binding", SubType: "permission", Filename: "shared.json", Selector: `[{"allow":{"from":[{"kind":"Role"}],"to":[{"kind":"Bus"}]}}]`},
		{Model: "cert-manager", Version: "v1.20.0", Kind: "edge", Type: "non-binding", SubType: "reference", Filename: "wildcard.json"},
		{Model: "cert-manager", Version: "v1.21.0", Kind: "edge", Type: "non-binding", SubType: "reference", Filename: "wildcard.json"},
		{Model: "istio", Version: "v1.22.0", Kind: "edge", Type: "network", SubType: "firewall", Filename: "unnamed-in-sheet.json", Selector: `[{"allow":{"from":[{"kind":"Pod"}],"to":[{"kind":"Service","model":{"name":"k8s"}}]},"deny":{"from":[],"to":[]}}]`},
		{Model: "envoy", Version: "v1.29.0", Kind: "edge", Type: "network", SubType: "firewall", Filename: "envoy-wildcard.json", Selector: `[{"allow":{"from":[{"kind":"Proxy"}]},"deny":{"from":[]}}]`},
		{Model: "no-version", Version: "v1.0.0", Kind: "edge", Type: "binding", SubType: "mount", Filename: "nv.json"},
	}

	beforeExactLen := len(idx.exactRows)
	missing, matched := FilterMissingRelationships(scanned, idx)
	assert.Equal(t, beforeExactLen, len(idx.exactRows), "FilterMissingRelationships must not mutate caller index")
	assert.Equal(t, 5, matched)
	require.Len(t, missing, 2)
	assert.Equal(t, "aws-eb", missing[0].Model)
	assert.Equal(t, "v1.5.0", missing[0].Version)
	assert.Equal(t, "shared.json", missing[0].Filename)
	assert.Equal(t, "no-version", missing[1].Model)
	assert.Equal(t, "v1.0.0", missing[1].Version)
	assert.Equal(t, "nv.json", missing[1].Filename)

	// Verify selector JSON key order is preserved verbatim on records written out.
	assert.Equal(t, `[{"allow":{"from":[{"kind":"Role"}],"to":[{"kind":"Bus"}]}}]`, missing[0].Selector)

	t.Run("prefers row 0 header over header-like row 1 data", func(t *testing.T) {
		row0HeaderRows := [][]string{
			{"Model", "Version", "kind", "type", "subType", "filename"},
			{"model", "version", "edge", "binding", "mount", "header-like.json"},
		}
		headerIdx, err := buildRelationshipSheetIndex(row0HeaderRows, "")
		require.NoError(t, err)
		assert.Equal(t, 0, headerIdx.headerRowIdx)

		missingRows, matchedCount := FilterMissingRelationships([]RelationshipSyncRecord{
			{Model: "model", Version: "version", Kind: "edge", Type: "binding", SubType: "mount", Filename: "header-like.json"},
			{Model: "model", Version: "v2.0.0", Kind: "edge", Type: "binding", SubType: "mount", Filename: "new.json"},
		}, headerIdx)
		assert.Equal(t, 1, matchedCount)
		require.Len(t, missingRows, 1)
		assert.Equal(t, "new.json", missingRows[0].Filename)
	})

	t.Run("distinguishes header row from a model named model", func(t *testing.T) {
		singleHeaderRows := [][]string{
			{"Model", "Version", "filename"},
			{"model", "v1.0.0", "existing.json"},
		}
		headerIdx, err := buildRelationshipSheetIndex(singleHeaderRows, "")
		require.NoError(t, err)
		assert.Equal(t, 0, headerIdx.headerRowIdx)

		missingRows, matchedCount := FilterMissingRelationships([]RelationshipSyncRecord{
			{Model: "model", Version: "v1.0.0", Filename: "existing.json"},
			{Model: "model", Version: "v2.0.0", Filename: "missing.json"},
		}, headerIdx)
		assert.Equal(t, 1, matchedCount)
		require.Len(t, missingRows, 1)
		assert.Equal(t, "missing.json", missingRows[0].Filename)
	})

	t.Run("includes populated evalPolicy in filename-less fallback matching", func(t *testing.T) {
		rows := [][]string{
			{"Notes"},
			{"Model", "Version", "kind", "type", "subType", "evalPolicy", "selector", "filename"},
			{"istio", "v1.22.0", "edge", "network", "firewall", "EvalPolicyAlpha", `[{"allow":{"from":[{"kind":"Pod"}]}}]`, ""},
			{"envoy", "v1.29.0", "edge", "network", "firewall", "", `[{"allow":{"from":[{"kind":"Proxy"}]}}]`, ""},
		}
		fbIdx, err := buildRelationshipSheetIndex(rows, "")
		require.NoError(t, err)

		missingRows, matchedCount := FilterMissingRelationships([]RelationshipSyncRecord{
			{Model: "istio", Version: "v1.22.0", Kind: "edge", Type: "network", SubType: "firewall", EvalPolicy: "EvalPolicyAlpha", Filename: "a.json", Selector: `[{"allow":{"from":[{"kind":"Pod"}]}}]`},
			{Model: "istio", Version: "v1.22.0", Kind: "edge", Type: "network", SubType: "firewall", EvalPolicy: "EvalPolicyBeta", Filename: "b.json", Selector: `[{"allow":{"from":[{"kind":"Pod"}]}}]`},
			{Model: "istio", Version: "v1.22.0", Kind: "edge", Type: "network", SubType: "firewall", EvalPolicy: "evalpolicyalpha", Filename: "c.json", Selector: `[{"allow":{"from":[{"kind":"Pod"}]}}]`},
			{Model: "envoy", Version: "v1.29.0", Kind: "edge", Type: "network", SubType: "firewall", EvalPolicy: "AnyPolicy", Filename: "d.json", Selector: `[{"allow":{"from":[{"kind":"Proxy"}]}}]`},
		}, fbIdx)
		assert.Equal(t, 2, matchedCount)
		require.Len(t, missingRows, 2)
		assert.Equal(t, "b.json", missingRows[0].Filename)
		assert.Equal(t, "c.json", missingRows[1].Filename)
	})
}

func TestExportRelationshipsCSV_CompatibleWithMeshkitParser(t *testing.T) {
	saveAndResetUpdateGlobals(t)

	root := t.TempDir()
	modelsDir := filepath.Join(root, "models")
	writeRelationshipJSONFixture(t, modelsDir, "kubernetes", "v1.31.0", "edge-binding-mount-pvc.json", `{
  "kind": "edge",
  "type": "binding",
  "subType": "mount",
  "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled",
  "evaluationQuery": "mount_eval",
  "metadata": {"description": "Pod mounts PVC", "isAnnotation": false, "styles": {"lineColor": "#00D3A9"}},
  "model": {"name": "kubernetes", "model": {"version": "v1.31.0"}},
  "selectors": [{"allow": {"from": [{"kind": "Pod"}], "to": [{"kind": "PersistentVolumeClaim"}]}}]
}`)
	writeRelationshipJSONFixture(t, modelsDir, "kubernetes", "v1.31.0", "edge-binding-existing.json", `{
  "kind": "edge",
  "type": "binding",
  "subType": "permission",
  "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled",
  "model": {"name": "kubernetes", "model": {"version": "v1.31.0"}},
  "selectors": [{"allow": {"from": [{"kind": "ServiceAccount"}], "to": [{"kind": "Role"}]}}]
}`)

	existingCSV := filepath.Join(root, "existing.csv")
	existingRow := "notes,,,,,,,,,\nModel,Version,kind,type,subType,selector,filename\nkubernetes,v1.31.0,edge,binding,permission,\"[{\"\"allow\"\":{\"\"from\"\":[{\"\"kind\"\":\"\"ServiceAccount\"\"}],\"\"to\"\":[{\"\"kind\"\":\"\"Role\"\"}]}}]\",edge-binding-existing.json\n"
	require.NoError(t, os.WriteFile(existingCSV, []byte(existingRow), 0o600))

	outCSV := filepath.Join(root, "out", "missing-relationships.csv")
	utils.SetupMeshkitLoggerTesting(t, false)
	t.Setenv("HOME", root)

	RegistryCmd.SetArgs([]string{
		"update",
		"--input", modelsDir,
		"--relationships-csv", existingCSV,
		"--export-relationships-csv", outCSV,
	})
	t.Cleanup(func() { RegistryCmd.SetArgs(nil) })

	require.NoError(t, RegistryCmd.Execute())

	// Verify exported CSV is parseable by meshkit's RelationshipCSVHelper.
	helper, err := meshkitRegistryUtils.NewRelationshipCSVHelper("", "Relationships", 0, outCSV)
	require.NoError(t, err)
	require.NoError(t, helper.ParseRelationshipsSheet(""))
	require.Len(t, helper.Relationships, 1)
	assert.Equal(t, "kubernetes", helper.Relationships[0].Model)
	assert.Equal(t, "v1.31.0", helper.Relationships[0].Version)
	assert.Equal(t, "edge", helper.Relationships[0].KIND)
	assert.Equal(t, "binding", helper.Relationships[0].Type)
	assert.Equal(t, "mount", helper.Relationships[0].SubType)
	assert.Equal(t, "edge-binding-mount-pvc.json", helper.Relationships[0].Filename)
	assert.Equal(t, "mount_eval", helper.Relationships[0].EvalPolicy)

	// Verify schemaVersion and allow.from.kind / allow.to.kind columns directly in CSV.
	f, err := os.Open(outCSV)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	rows, err := csv.NewReader(f).ReadAll()
	require.NoError(t, err)
	require.Len(t, rows, 3)

	colIdx := make(map[string]int, len(rows[1]))
	for i, name := range rows[1] {
		colIdx[name] = i
	}
	assert.Equal(t, "relationships.meshery.io/v1beta2", rows[2][colIdx["schemaVersion"]])
	assert.Equal(t, "Pod", rows[2][colIdx["allow.from.kind"]])
	assert.Equal(t, "PersistentVolumeClaim", rows[2][colIdx["allow.to.kind"]])
}

func TestAppendRelationshipsToSheet_HeaderMappingBatchingAndCellLimit(t *testing.T) {
	oldLog := utils.Log
	logBuf := utils.SetupMeshkitLoggerTesting(t, false)
	t.Cleanup(func() { utils.Log = oldLog })

	const tokenURL = "https://oauth.example/token"
	const appendURL = "https://sheets.googleapis.com/v4/spreadsheets/sheet-123/values/Relationships%21A3:append"

	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)
	httpmock.RegisterResponder(http.MethodPost, tokenURL, httpmock.NewJsonResponderOrPanic(200, map[string]string{
		"access_token": "test-token", "token_type": "Bearer",
	}))

	var capturedBatches [][][]interface{}
	httpmock.RegisterResponder(http.MethodPost, appendURL, func(req *http.Request) (*http.Response, error) {
		assert.Equal(t, "RAW", req.URL.Query().Get("valueInputOption"))
		assert.Equal(t, "INSERT_ROWS", req.URL.Query().Get("insertDataOption"))

		var vr sheets.ValueRange
		require.NoError(t, json.NewDecoder(req.Body).Decode(&vr))
		capturedBatches = append(capturedBatches, vr.Values)
		return httpmock.NewJsonResponse(200, &sheets.AppendValuesResponse{
			SpreadsheetId: "sheet-123",
			Updates:       &sheets.UpdateValuesResponse{UpdatedRows: int64(len(vr.Values))},
		})
	})

	cred := newTestSheetServiceCred(t, tokenURL)
	srv, err := mutils.NewSheetSRV(cred)
	require.NoError(t, err)

	// Reordered header layout with schemaVersion, allow.from.kind, and trailing
	// tracking columns that should remain untouched.
	headers := []string{
		"filename",
		"Model",
		"schemaVersion",
		"allow.from.kind",
		"allow.to.kind",
		"metadata.description",
		"Version",
		"",
		"Component",
		"Constraints",
		"from",
		"to",
		"description",
		"styles",
	}

	var records []RelationshipSyncRecord
	// 1 oversized record (>50,000 chars) that must be skipped without failing the batch.
	records = append(records, RelationshipSyncRecord{
		Model:        "azure-authorization",
		Version:      "v2.14.0",
		Filename:     "huge.json",
		Description:  strings.Repeat("x", maxSheetCellLength+1),
		RelativePath: "azure-authorization/v2.14.0/v1.0.0/relationships/huge.json",
	})
	// 105 valid records to verify 100-row batching and formula-prefix preservation.
	for i := 0; i < 105; i++ {
		records = append(records, RelationshipSyncRecord{
			Model:          "kubernetes",
			Version:        fmt.Sprintf("v1.%d.0", i),
			SchemaVersion:  "relationships.meshery.io/v1beta2",
			AllowFromKinds: "Pod",
			AllowToKinds:   "Service",
			Description:    "=SUM(A1)",
			Filename:       fmt.Sprintf("rel-%03d.json", i),
			RelativePath:   fmt.Sprintf("kubernetes/v1.%d.0/v1.0.0/relationships/rel-%03d.json", i, i),
		})
	}

	appended, oversized, err := AppendRelationshipsToSheet(context.Background(), srv, "sheet-123", headers, 3, records)
	require.NoError(t, err)
	assert.Equal(t, 105, appended)
	assert.Equal(t, []string{"azure-authorization/v2.14.0/v1.0.0/relationships/huge.json"}, oversized)
	assert.Contains(t, logBuf.String(), "exceeds Google Sheets 50000-character cell limit")

	require.Len(t, capturedBatches, 2)
	assert.Len(t, capturedBatches[0], 100)
	assert.Len(t, capturedBatches[1], 5)

	// Verify exact column alignment and that trailing tracking columns were omitted.
	firstRow := capturedBatches[0][0]
	assert.Equal(t, []interface{}{
		"rel-000.json",
		"kubernetes",
		"relationships.meshery.io/v1beta2",
		"Pod",
		"Service",
		"=SUM(A1)",
		"v1.0.0",
	}, firstRow)
}

func TestRegistryUpdate_SyncRelationshipsEndToEndAndDryRun(t *testing.T) {
	const tokenURL = "https://oauth.example/token"
	const sheetID = "sync-sheet-1"
	metadataURL := fmt.Sprintf("https://sheets.googleapis.com/v4/spreadsheets/%s", sheetID)
	relationshipsGetURL := fmt.Sprintf("https://sheets.googleapis.com/v4/spreadsheets/%s/values/Relationships", sheetID)
	relationshipsAppendURL := fmt.Sprintf("https://sheets.googleapis.com/v4/spreadsheets/%s/values/Relationships%%21A3:append", sheetID)

	cred := newTestSheetServiceCred(t, tokenURL)

	setupRepo := func(t *testing.T) (string, string) {
		t.Helper()
		root := t.TempDir()
		modelsDir := filepath.Join(root, "models")
		writeRelationshipJSONFixture(t, modelsDir, "alpha", "v1.0.0", "existing.json", `{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled", "model": {"name": "alpha", "model": {"version": "v1.0.0"}},
  "selectors": [{"allow": {"from": [{"kind": "Pod"}], "to": [{"kind": "ConfigMap"}]}}]
}`)
		writeRelationshipJSONFixture(t, modelsDir, "alpha", "v2.0.0", "existing.json", `{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled", "model": {"name": "alpha", "model": {"version": "v2.0.0"}},
  "selectors": [{"allow": {"from": [{"kind": "Pod"}], "to": [{"kind": "ConfigMap"}]}}]
}`)
		writeRelationshipJSONFixture(t, modelsDir, "beta", "v1.0.0", "wildcard.json", `{
  "kind": "hierarchical", "type": "parent", "subType": "inventory", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled", "model": {"name": "beta", "model": {"version": "v1.0.0"}},
  "selectors": [{"allow": {"from": [{"kind": "Container"}], "to": [{"kind": "Deployment"}]}}]
}`)
		return root, modelsDir
	}

	registerMockSheet := func(t *testing.T, root string, withRelationshipsTab bool) *[][][]interface{} {
		t.Helper()
		compCSV := filepath.Join(root, "components.csv")
		require.NoError(t, os.WriteFile(compCSV, []byte("notes,,\nregistrant,model,component\n"), 0o600))
		componentCSVFilePath = compCSV

		httpmock.Activate()
		t.Cleanup(httpmock.DeactivateAndReset)

		httpmock.RegisterResponder(http.MethodPost, tokenURL, httpmock.NewJsonResponderOrPanic(200, map[string]string{
			"access_token": "test-token", "token_type": "Bearer",
		}))

		sheetsList := []*sheets.Sheet{
			{Properties: &sheets.SheetProperties{Title: "Components", SheetId: 1}},
		}
		if withRelationshipsTab {
			sheetsList = append(sheetsList, &sheets.Sheet{
				Properties: &sheets.SheetProperties{Title: "Relationships", SheetId: 2},
			})
		}
		httpmock.RegisterResponder(http.MethodGet, metadataURL, httpmock.NewJsonResponderOrPanic(200, sheets.Spreadsheet{Sheets: sheetsList}))
		httpmock.RegisterResponder(http.MethodGet, relationshipsGetURL, httpmock.NewJsonResponderOrPanic(200, &sheets.ValueRange{
			Values: [][]interface{}{
				{"Notes row"},
				{"Model", "Version", "kind", "type", "subType", "schemaVersion", "allow.from.kind", "allow.to.kind", "selector", "filename", "PublishToRegistry"},
				{"alpha", "v1.0.0", "edge", "binding", "mount", "relationships.meshery.io/v1beta2", "Pod", "ConfigMap", `[{"allow":{"from":[{"kind":"Pod"}],"to":[{"kind":"ConfigMap"}]}}]`, "existing.json", "true"},
				{"beta", "*", "hierarchical", "parent", "inventory", "relationships.meshery.io/v1beta2", "Container", "Deployment", `[]`, "wildcard.json", "true"},
			},
		}))

		appended := new([][][]interface{})
		httpmock.RegisterResponder(http.MethodPost, relationshipsAppendURL, func(req *http.Request) (*http.Response, error) {
			var vr sheets.ValueRange
			require.NoError(t, json.NewDecoder(req.Body).Decode(&vr))
			*appended = append(*appended, vr.Values)
			return httpmock.NewJsonResponse(200, &sheets.AppendValuesResponse{
				SpreadsheetId: sheetID,
				Updates:       &sheets.UpdateValuesResponse{UpdatedRows: int64(len(vr.Values))},
			})
		})
		return appended
	}

	t.Run("sync appends only missing model version", func(t *testing.T) {
		saveAndResetUpdateGlobals(t)
		root, modelsDir := setupRepo(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		meshkitRegistryUtils.Log = utils.Log

		appended := registerMockSheet(t, root, true)
		RegistryCmd.SetArgs([]string{
			"update",
			"--input", modelsDir,
			"--spreadsheet-id", sheetID,
			"--spreadsheet-cred", cred,
			"--sync-relationships",
		})
		t.Cleanup(func() { RegistryCmd.SetArgs(nil) })

		require.NoError(t, RegistryCmd.Execute())
		require.Len(t, *appended, 1)
		require.Len(t, (*appended)[0], 1)
		row := (*appended)[0][0]
		assert.Equal(t, "alpha", row[0])
		assert.Equal(t, "v2.0.0", row[1])
		assert.Equal(t, "relationships.meshery.io/v1beta2", row[5])
		assert.Equal(t, "Pod", row[6])
		assert.Equal(t, "ConfigMap", row[7])
		assert.Equal(t, "existing.json", row[9])
	})

	t.Run("dry-run skips append and exports missing CSV", func(t *testing.T) {
		saveAndResetUpdateGlobals(t)
		root, modelsDir := setupRepo(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		meshkitRegistryUtils.Log = utils.Log

		appended := registerMockSheet(t, root, true)
		exportCSV := filepath.Join(root, "dry-run.csv")
		RegistryCmd.SetArgs([]string{
			"update",
			"--input", modelsDir,
			"--spreadsheet-id", sheetID,
			"--spreadsheet-cred", cred,
			"--sync-relationships",
			"--dry-run",
			"--export-relationships-csv", exportCSV,
		})
		t.Cleanup(func() { RegistryCmd.SetArgs(nil) })

		require.NoError(t, RegistryCmd.Execute())
		assert.Empty(t, *appended, "dry-run must not call Google Sheets Append")

		f, err := os.Open(exportCSV)
		require.NoError(t, err)
		defer func() { _ = f.Close() }()
		rows, err := csv.NewReader(f).ReadAll()
		require.NoError(t, err)
		require.Len(t, rows, 3)

		colIdx := make(map[string]int, len(rows[1]))
		for i, name := range rows[1] {
			colIdx[name] = i
		}
		assert.Equal(t, "alpha", rows[2][colIdx["Model"]])
		assert.Equal(t, "v2.0.0", rows[2][colIdx["Version"]])
		assert.Equal(t, "existing.json", rows[2][colIdx["filename"]])
	})

	t.Run("missing Relationships tab returns invalid argument error", func(t *testing.T) {
		saveAndResetUpdateGlobals(t)
		root, modelsDir := setupRepo(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		meshkitRegistryUtils.Log = utils.Log

		registerMockSheet(t, root, false)
		RegistryCmd.SetArgs([]string{
			"update",
			"--input", modelsDir,
			"--spreadsheet-id", sheetID,
			"--spreadsheet-cred", cred,
			"--sync-relationships",
		})
		t.Cleanup(func() { RegistryCmd.SetArgs(nil) })

		err := RegistryCmd.Execute()
		require.Error(t, err)
		assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "Relationships")
	})

	t.Run("sync-relationships without spreadsheet credentials fails", func(t *testing.T) {
		saveAndResetUpdateGlobals(t)
		_, modelsDir := setupRepo(t)
		utils.SetupMeshkitLoggerTesting(t, false)

		RegistryCmd.SetArgs([]string{
			"update",
			"--input", modelsDir,
			"--sync-relationships",
		})
		t.Cleanup(func() { RegistryCmd.SetArgs(nil) })

		err := RegistryCmd.Execute()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--spreadsheet-id")
	})

	t.Run("relationships-csv rejects spreadsheet flags", func(t *testing.T) {
		saveAndResetUpdateGlobals(t)
		root, modelsDir := setupRepo(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		relCSV := filepath.Join(root, "existing.csv")
		require.NoError(t, os.WriteFile(relCSV, []byte("notes\nModel,Version,filename\n"), 0o600))

		RegistryCmd.SetArgs([]string{
			"update",
			"--input", modelsDir,
			"--spreadsheet-id", sheetID,
			"--spreadsheet-cred", cred,
			"--sync-relationships",
			"--dry-run",
			"--relationships-csv", relCSV,
		})
		t.Cleanup(func() { RegistryCmd.SetArgs(nil) })

		err := RegistryCmd.Execute()
		require.Error(t, err)
		assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "--relationships-csv")
	})

	t.Run("relationships-csv alone returns invalid argument error", func(t *testing.T) {
		saveAndResetUpdateGlobals(t)
		root, modelsDir := setupRepo(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		relCSV := filepath.Join(root, "existing.csv")
		require.NoError(t, os.WriteFile(relCSV, []byte("notes\nModel,Version,filename\n"), 0o600))

		RegistryCmd.SetArgs([]string{
			"update",
			"--input", modelsDir,
			"--relationships-csv", relCSV,
		})
		t.Cleanup(func() { RegistryCmd.SetArgs(nil) })

		err := RegistryCmd.Execute()
		require.Error(t, err)
		assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "--relationships-csv")
	})

	t.Run("relationships-csv with dry-run sync works offline", func(t *testing.T) {
		saveAndResetUpdateGlobals(t)
		root, modelsDir := setupRepo(t)
		logBuf := utils.SetupMeshkitLoggerTesting(t, false)
		relCSV := filepath.Join(root, "existing.csv")
		require.NoError(t, os.WriteFile(relCSV, []byte("notes\nModel,Version,filename\nalpha,v1.0.0,existing.json\nbeta,*,wildcard.json\n"), 0o600))

		RegistryCmd.SetArgs([]string{
			"update",
			"--input", modelsDir,
			"--sync-relationships",
			"--dry-run",
			"--relationships-csv", relCSV,
		})
		t.Cleanup(func() { RegistryCmd.SetArgs(nil) })

		require.NoError(t, RegistryCmd.Execute())
		assert.Contains(t, logBuf.String(), "Dry-run: 3 committed relationships scanned, 2 already present, 1 missing would be synced")
	})

	t.Run("batch failure reports already appended and oversized counts", func(t *testing.T) {
		root := t.TempDir()
		modelsDir := filepath.Join(root, "models")
		for i := 0; i < relationshipAppendBatchSize+5; i++ {
			writeRelationshipJSONFixture(t, modelsDir, "batch-model", fmt.Sprintf("v1.%03d.0", i), fmt.Sprintf("rel-%03d.json", i), `{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled", "model": {"name": "batch-model", "model": {"version": "v1.0.0"}}
}`)
		}
		hugeDesc := strings.Repeat("x", maxSheetCellLength+1)
		writeRelationshipJSONFixture(t, modelsDir, "batch-model", "v9.9.9", "oversized.json", fmt.Sprintf(`{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled", "metadata": {"description": %q},
  "model": {"name": "batch-model", "model": {"version": "v9.9.9"}}
}`, hugeDesc))

		logBuf := utils.SetupMeshkitLoggerTesting(t, false)
		httpmock.Activate()
		t.Cleanup(httpmock.DeactivateAndReset)
		httpmock.RegisterResponder(http.MethodPost, tokenURL, httpmock.NewJsonResponderOrPanic(200, map[string]string{
			"access_token": "test-token", "token_type": "Bearer",
		}))
		httpmock.RegisterResponder(http.MethodGet, relationshipsGetURL, httpmock.NewJsonResponderOrPanic(200, &sheets.ValueRange{
			Values: [][]interface{}{
				{"Notes"},
				{"Model", "Version", "kind", "type", "subType", "schemaVersion", "allow.from.kind", "allow.to.kind", "metadata.description", "selector", "filename"},
			},
		}))
		callCount := 0
		httpmock.RegisterResponder(http.MethodPost, relationshipsAppendURL, func(req *http.Request) (*http.Response, error) {
			callCount++
			if callCount == 1 {
				var vr sheets.ValueRange
				require.NoError(t, json.NewDecoder(req.Body).Decode(&vr))
				return httpmock.NewJsonResponse(200, &sheets.AppendValuesResponse{
					SpreadsheetId: sheetID,
					Updates:       &sheets.UpdateValuesResponse{UpdatedRows: int64(len(vr.Values))},
				})
			}
			return httpmock.NewStringResponse(500, "append error"), nil
		})

		srv, err := mutils.NewSheetSRV(cred)
		require.NoError(t, err)

		summary, err := SyncCommittedRelationships(context.Background(), relationshipSyncOptions{
			ModelsDir:     modelsDir,
			SpreadsheetID: sheetID,
			SyncToSheet:   true,
			SheetsService: srv,
		})
		require.Error(t, err)
		require.NotNil(t, summary)
		assert.Equal(t, 100, summary.Appended)
		assert.Equal(t, 1, summary.SkippedOversized)
		assert.Contains(t, err.Error(), "appended 100 rows and skipped 1 oversized rows")
		assert.Contains(t, logBuf.String(), "appended=100, skipped_oversized=1")
	})

	t.Run("insufficient identity headers reject append without writing", func(t *testing.T) {
		root := t.TempDir()
		modelsDir := filepath.Join(root, "models")
		writeRelationshipJSONFixture(t, modelsDir, "alpha", "v1.0.0", "existing.json", `{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled", "model": {"name": "alpha", "model": {"version": "v1.0.0"}}
}`)

		cases := []struct {
			name        string
			headers     []interface{}
			expectTerms []string
		}{
			{
				name:        "missing filename and selector",
				headers:     []interface{}{"Model", "Version"},
				expectTerms: []string{"version", "filename", "selector"},
			},
			{
				name:        "missing version",
				headers:     []interface{}{"Model", "kind", "type", "subType", "schemaVersion", "allow.from.kind", "allow.to.kind", "filename", "selector"},
				expectTerms: []string{"version", "filename", "selector"},
			},
			{
				name:        "missing metadata columns",
				headers:     []interface{}{"Model", "Version", "filename", "selector"},
				expectTerms: []string{"kind", "type", "subtype", "schemaversion", "allow.from.kind", "allow.to.kind"},
			},
			{
				name:        "missing allow.to.kind",
				headers:     []interface{}{"Model", "Version", "kind", "type", "subType", "schemaVersion", "allow.from.kind", "filename", "selector"},
				expectTerms: []string{"allow.to.kind"},
			},
		}

		for _, tc := range cases {
			for _, dryRun := range []bool{false, true} {
				name := tc.name
				if dryRun {
					name += " (dry-run)"
				}
				t.Run(name, func(t *testing.T) {
					httpmock.Activate()
					t.Cleanup(httpmock.DeactivateAndReset)
					httpmock.RegisterResponder(http.MethodPost, tokenURL, httpmock.NewJsonResponderOrPanic(200, map[string]string{
						"access_token": "test-token", "token_type": "Bearer",
					}))
					httpmock.RegisterResponder(http.MethodGet, relationshipsGetURL, httpmock.NewJsonResponderOrPanic(200, &sheets.ValueRange{
						Values: [][]interface{}{
							{"Notes"},
							tc.headers,
						},
					}))
					appendCalled := false
					httpmock.RegisterResponder(http.MethodPost, relationshipsAppendURL, func(req *http.Request) (*http.Response, error) {
						appendCalled = true
						return httpmock.NewStringResponse(500, "should not append"), nil
					})
					batchUpdateURL := fmt.Sprintf("https://sheets.googleapis.com/v4/spreadsheets/%s/values:batchUpdate", sheetID)
					batchUpdateCalled := false
					httpmock.RegisterResponder(http.MethodPost, batchUpdateURL, func(req *http.Request) (*http.Response, error) {
						batchUpdateCalled = true
						return httpmock.NewStringResponse(500, "should not batchUpdate"), nil
					})

					srv, err := mutils.NewSheetSRV(cred)
					require.NoError(t, err)

					exportCSV := filepath.Join(t.TempDir(), "should-not-exist.csv")
					_, err = SyncCommittedRelationships(context.Background(), relationshipSyncOptions{
						ModelsDir:              modelsDir,
						SpreadsheetID:          sheetID,
						ExportRelationshipsCSV: exportCSV,
						SyncToSheet:            true,
						DryRun:                 dryRun,
						SheetsService:          srv,
					})
					require.Error(t, err)
					assert.False(t, appendCalled)
					assert.False(t, batchUpdateCalled)
					assert.NoFileExists(t, exportCSV)
					assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
					for _, term := range tc.expectTerms {
						assert.Contains(t, err.Error(), term)
					}
				})
			}
		}
	})

	t.Run("invalid Relationships headers abort update before component writes", func(t *testing.T) {
		saveAndResetUpdateGlobals(t)
		root, modelsDir := setupRepo(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		meshkitRegistryUtils.Log = utils.Log

		compDir := filepath.Join(modelsDir, "alpha", "v1.0.0", "v1.0.0", "components")
		require.NoError(t, os.MkdirAll(compDir, 0o755))
		compPath := filepath.Join(compDir, "Pod.json")
		originalComp := `{"metadata":{"description":"original"}}`
		require.NoError(t, os.WriteFile(compPath, []byte(originalComp), 0o600))

		compCSV := filepath.Join(root, "components.csv")
		require.NoError(t, os.WriteFile(compCSV, []byte("ignored,ignored,ignored,ignored\nregistrant,model,component,description\nmeshery,alpha,Pod,updated\n,,,\n"), 0o600))
		componentCSVFilePath = compCSV
		t.Chdir(root)

		cases := []struct {
			name        string
			headers     []interface{}
			expectError bool
		}{
			{
				name:        "missing version header",
				headers:     []interface{}{"Model", "filename", "selector"},
				expectError: true,
			},
			{
				name:        "valid headers reuse preloaded index",
				headers:     []interface{}{"Model", "Version", "kind", "type", "subType", "schemaVersion", "allow.from.kind", "allow.to.kind", "selector", "filename", "PublishToRegistry"},
				expectError: false,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				saveAndResetUpdateGlobals(t)
				componentCSVFilePath = compCSV

				httpmock.Activate()
				t.Cleanup(httpmock.DeactivateAndReset)
				httpmock.RegisterResponder(http.MethodPost, tokenURL, httpmock.NewJsonResponderOrPanic(200, map[string]string{
					"access_token": "test-token", "token_type": "Bearer",
				}))
				httpmock.RegisterResponder(http.MethodGet, metadataURL, httpmock.NewJsonResponderOrPanic(200, sheets.Spreadsheet{
					Sheets: []*sheets.Sheet{
						{Properties: &sheets.SheetProperties{Title: "Components", SheetId: 1}},
						{Properties: &sheets.SheetProperties{Title: "Relationships", SheetId: 2}},
					},
				}))

				getCalls := 0
				httpmock.RegisterResponder(http.MethodGet, relationshipsGetURL, func(req *http.Request) (*http.Response, error) {
					getCalls++
					return httpmock.NewJsonResponse(200, &sheets.ValueRange{
						Values: [][]interface{}{
							{"Notes"},
							tc.headers,
						},
					})
				})

				appendCalled := false
				httpmock.RegisterResponder(http.MethodPost, relationshipsAppendURL, func(req *http.Request) (*http.Response, error) {
					appendCalled = true
					var vr sheets.ValueRange
					require.NoError(t, json.NewDecoder(req.Body).Decode(&vr))
					return httpmock.NewJsonResponse(200, &sheets.AppendValuesResponse{
						SpreadsheetId: sheetID,
						Updates:       &sheets.UpdateValuesResponse{UpdatedRows: int64(len(vr.Values))},
					})
				})

				exportCSV := filepath.Join(t.TempDir(), "export.csv")
				RegistryCmd.SetArgs([]string{
					"update",
					"--input", "models",
					"--spreadsheet-id", sheetID,
					"--spreadsheet-cred", cred,
					"--sync-relationships",
					"--export-relationships-csv", exportCSV,
				})
				t.Cleanup(func() { RegistryCmd.SetArgs(nil) })

				err := RegistryCmd.Execute()
				assert.Equal(t, 1, getCalls)
				if tc.expectError {
					require.Error(t, err)
					assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
					assert.False(t, appendCalled)
					assert.NoFileExists(t, exportCSV)
					gotComp, readErr := os.ReadFile(compPath)
					require.NoError(t, readErr)
					assert.Equal(t, originalComp, string(gotComp))
				} else {
					require.NoError(t, err)
					assert.True(t, appendCalled)
					assert.FileExists(t, exportCSV)
				}
			})
		}
	})

	t.Run("rejects export-relationships-csv aliasing relationships-csv", func(t *testing.T) {
		saveAndResetUpdateGlobals(t)
		root, modelsDir := setupRepo(t)
		utils.SetupMeshkitLoggerTesting(t, false)
		relCSV := filepath.Join(root, "existing.csv")
		originalContent := "notes\nModel,Version,filename\nalpha,v1.0.0,existing.json\n"
		require.NoError(t, os.WriteFile(relCSV, []byte(originalContent), 0o600))

		symlinkCSV := filepath.Join(root, "alias.csv")
		require.NoError(t, os.Symlink(relCSV, symlinkCSV))

		RegistryCmd.SetArgs([]string{
			"update",
			"--input", modelsDir,
			"--relationships-csv", relCSV,
			"--export-relationships-csv", symlinkCSV,
		})
		t.Cleanup(func() { RegistryCmd.SetArgs(nil) })

		err := RegistryCmd.Execute()
		require.Error(t, err)
		assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))

		gotBytes, readErr := os.ReadFile(relCSV)
		require.NoError(t, readErr)
		assert.Equal(t, originalContent, string(gotBytes))
	})
}

func TestSyncCommittedRelationships_ReconcileExistingRows(t *testing.T) {
	const tokenURL = "https://oauth.example/token"
	const sheetID = "reconcile-sheet-1"
	relationshipsGetURL := fmt.Sprintf("https://sheets.googleapis.com/v4/spreadsheets/%s/values/Relationships", sheetID)
	relationshipsAppendURL := fmt.Sprintf("https://sheets.googleapis.com/v4/spreadsheets/%s/values/Relationships%%21A3:append", sheetID)
	relationshipsBatchUpdateURL := fmt.Sprintf("https://sheets.googleapis.com/v4/spreadsheets/%s/values:batchUpdate", sheetID)

	cred := newTestSheetServiceCred(t, tokenURL)

	// Header layout deliberately places an unmapped column ("OwnerNotes") in the
	// middle (column G) and trailing tracking columns ("Component", "Constraints")
	// at the end (columns N, O) to prove BatchUpdate only touches mapped columns.
	headers := []interface{}{
		"Model",                // A (0)
		"Version",              // B (1)
		"kind",                 // C (2)
		"type",                 // D (3)
		"subType",              // E (4)
		"schemaVersion",        // F (5)
		"OwnerNotes",           // G (6) - unmapped
		"allow.from.kind",      // H (7)
		"allow.to.kind",        // I (8)
		"metadata.description", // J (9)
		"metadata.styles",      // K (10)
		"selector",             // L (11)
		"filename",             // M (12)
		"status",               // N (13)
		"Component",            // O (14) - unmapped
		"Constraints",          // P (15) - unmapped
	}

	root := t.TempDir()
	modelsDir := filepath.Join(root, "models")
	// Identical to row 3 except selector/styles key order and whitespace differ.
	writeRelationshipJSONFixture(t, modelsDir, "alpha", "v1.0.0", "unchanged.json", `{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled",
  "metadata": {"description": "unchanged desc", "styles": {"lineColor": "#00B39F", "lineStyle": "solid"}},
  "model": {"name": "alpha", "model": {"version": "v1.0.0"}},
  "selectors": [{"allow": {"from": [{"kind": "Pod"}], "to": [{"kind": "ConfigMap"}]}, "deny": {"from": [], "to": []}}]
}`)
	// Changed selector (row 4).
	writeRelationshipJSONFixture(t, modelsDir, "alpha", "v1.0.0", "changed-selector.json", `{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled",
  "metadata": {"description": "sel desc", "styles": {"lineColor": "#111111"}},
  "model": {"name": "alpha", "model": {"version": "v1.0.0"}},
  "selectors": [{"allow": {"from": [{"kind": "Deployment"}], "to": [{"kind": "Secret"}]}}]
}`)
	// Changed description (row 5).
	writeRelationshipJSONFixture(t, modelsDir, "alpha", "v1.0.0", "changed-desc.json", `{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled",
  "metadata": {"description": "updated description"},
  "model": {"name": "alpha", "model": {"version": "v1.0.0"}},
  "selectors": [{"allow": {"from": [{"kind": "Pod"}], "to": [{"kind": "Service"}]}}]
}`)
	// Changed status (row 6).
	writeRelationshipJSONFixture(t, modelsDir, "alpha", "v1.0.0", "changed-status.json", `{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "disabled",
  "metadata": {"description": "status desc"},
  "model": {"name": "alpha", "model": {"version": "v1.0.0"}},
  "selectors": [{"allow": {"from": [{"kind": "Pod"}], "to": [{"kind": "Service"}]}}]
}`)
	// Oversized description on an existing row (row 7) -> skipped with warning.
	writeRelationshipJSONFixture(t, modelsDir, "alpha", "v1.0.0", "changed-oversized.json", fmt.Sprintf(`{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled",
  "metadata": {"description": %q},
  "model": {"name": "alpha", "model": {"version": "v1.0.0"}},
  "selectors": [{"allow": {"from": [{"kind": "Pod"}], "to": [{"kind": "Service"}]}}]
}`, strings.Repeat("z", maxSheetCellLength+1)))

	sheetValues := [][]interface{}{
		{"Notes row"},
		headers,
		// Row 3: identical (different key order/whitespace in styles and selector).
		{"Alpha", "v1.0.0", "edge", "binding", "mount", "relationships.meshery.io/v1beta2", "keep-note-3", "Pod", "ConfigMap", "unchanged desc", `{"lineStyle": "solid", "lineColor": "#00B39F"}`, `[ { "deny": { "to": [], "from": [] }, "allow": { "to": [ { "kind": "ConfigMap" } ], "from": [ { "kind": "Pod" } ] } } ]`, "unchanged.json", "enabled", "keep-comp-3", "keep-const-3"},
		// Row 4: stale selector & allow.from/to kinds.
		{"alpha", "v1.0.0", "edge", "binding", "mount", "relationships.meshery.io/v1beta2", "keep-note-4", "Pod", "ConfigMap", "sel desc", `{"lineColor":"#111111"}`, `[{"allow":{"from":[{"kind":"Pod"}],"to":[{"kind":"ConfigMap"}]}}]`, "changed-selector.json", "enabled", "keep-comp-4", "keep-const-4"},
		// Row 5: stale metadata.description.
		{"alpha", "v1.0.0", "edge", "binding", "mount", "relationships.meshery.io/v1beta2", "keep-note-5", "Pod", "Service", "old description", "", `[{"allow":{"from":[{"kind":"Pod"}],"to":[{"kind":"Service"}]}}]`, "changed-desc.json", "enabled", "keep-comp-5", "keep-const-5"},
		// Row 6: stale status.
		{"alpha", "v1.0.0", "edge", "binding", "mount", "relationships.meshery.io/v1beta2", "keep-note-6", "Pod", "Service", "status desc", "", `[{"allow":{"from":[{"kind":"Pod"}],"to":[{"kind":"Service"}]}}]`, "changed-status.json", "enabled", "keep-comp-6", "keep-const-6"},
		// Row 7: stale description, committed value exceeds 50k chars.
		{"alpha", "v1.0.0", "edge", "binding", "mount", "relationships.meshery.io/v1beta2", "keep-note-7", "Pod", "Service", "short", "", `[{"allow":{"from":[{"kind":"Pod"}],"to":[{"kind":"Service"}]}}]`, "changed-oversized.json", "enabled", "keep-comp-7", "keep-const-7"},
	}

	t.Run("updates only changed rows in place and preserves unmapped columns", func(t *testing.T) {
		oldLog := utils.Log
		logBuf := utils.SetupMeshkitLoggerTesting(t, false)
		t.Cleanup(func() { utils.Log = oldLog })

		httpmock.Activate()
		t.Cleanup(httpmock.DeactivateAndReset)
		httpmock.RegisterResponder(http.MethodPost, tokenURL, httpmock.NewJsonResponderOrPanic(200, map[string]string{
			"access_token": "test-token", "token_type": "Bearer",
		}))
		httpmock.RegisterResponder(http.MethodGet, relationshipsGetURL, httpmock.NewJsonResponderOrPanic(200, &sheets.ValueRange{
			Values: sheetValues,
		}))

		appendCalled := false
		httpmock.RegisterResponder(http.MethodPost, relationshipsAppendURL, func(req *http.Request) (*http.Response, error) {
			appendCalled = true
			return httpmock.NewStringResponse(500, "unexpected append"), nil
		})

		var batchReq *sheets.BatchUpdateValuesRequest
		httpmock.RegisterResponder(http.MethodPost, relationshipsBatchUpdateURL, func(req *http.Request) (*http.Response, error) {
			var decoded sheets.BatchUpdateValuesRequest
			require.NoError(t, json.NewDecoder(req.Body).Decode(&decoded))
			batchReq = &decoded
			return httpmock.NewJsonResponse(200, &sheets.BatchUpdateValuesResponse{
				SpreadsheetId: sheetID,
			})
		})

		srv, err := mutils.NewSheetSRV(cred)
		require.NoError(t, err)

		exportCSV := filepath.Join(t.TempDir(), "reconciled.csv")
		summary, err := SyncCommittedRelationships(context.Background(), relationshipSyncOptions{
			ModelsDir:              modelsDir,
			SpreadsheetID:          sheetID,
			ExportRelationshipsCSV: exportCSV,
			SyncToSheet:            true,
			SheetsService:          srv,
		})
		require.NoError(t, err)
		assert.False(t, appendCalled)
		assert.Equal(t, 5, summary.Scanned)
		assert.Equal(t, 1, summary.ExistingMatched)
		assert.Equal(t, 0, summary.Missing)
		assert.Equal(t, 3, summary.Updated)
		assert.Equal(t, 1, summary.SkippedOversized)
		assert.Contains(t, logBuf.String(), "exceeds Google Sheets 50000-character cell limit")

		require.NotNil(t, batchReq)
		assert.Equal(t, "RAW", batchReq.ValueInputOption)

		// Each of the 3 updated rows (4, 5, 6) produces exactly 2 contiguous mapped
		// column ranges: A..F and H..N, skipping unmapped G ("OwnerNotes") and O..P
		// ("Component", "Constraints").
		gotByRange := make(map[string][]interface{}, len(batchReq.Data))
		for _, vr := range batchReq.Data {
			require.Len(t, vr.Values, 1)
			gotByRange[vr.Range] = vr.Values[0]
		}
		assert.Len(t, gotByRange, 6)
		assert.Contains(t, gotByRange, "Relationships!A4:F4")
		assert.Contains(t, gotByRange, "Relationships!H4:N4")
		assert.Contains(t, gotByRange, "Relationships!A5:F5")
		assert.Contains(t, gotByRange, "Relationships!H5:N5")
		assert.Contains(t, gotByRange, "Relationships!A6:F6")
		assert.Contains(t, gotByRange, "Relationships!H6:N6")

		assert.Equal(t, "Deployment", gotByRange["Relationships!H4:N4"][0])
		assert.Equal(t, "Secret", gotByRange["Relationships!H4:N4"][1])
		assert.Equal(t, "updated description", gotByRange["Relationships!H5:N5"][2])
		assert.Equal(t, "disabled", gotByRange["Relationships!H6:N6"][6])

		// CSV export includes all 4 changed rows (not the unchanged row 3).
		f, err := os.Open(exportCSV)
		require.NoError(t, err)
		defer func() { _ = f.Close() }()
		rows, err := csv.NewReader(f).ReadAll()
		require.NoError(t, err)
		require.Len(t, rows, 6) // 2 header rows + 4 changed rows
		colIdx := make(map[string]int, len(rows[1]))
		for i, name := range rows[1] {
			colIdx[name] = i
		}
		var exportedFiles []string
		for _, r := range rows[2:] {
			exportedFiles = append(exportedFiles, r[colIdx["filename"]])
		}
		assert.Equal(t, []string{
			"changed-desc.json",
			"changed-oversized.json",
			"changed-selector.json",
			"changed-status.json",
		}, exportedFiles)
	})

	t.Run("dry-run skips batchUpdate while exporting changed rows", func(t *testing.T) {
		oldLog := utils.Log
		logBuf := utils.SetupMeshkitLoggerTesting(t, false)
		t.Cleanup(func() { utils.Log = oldLog })

		httpmock.Activate()
		t.Cleanup(httpmock.DeactivateAndReset)
		httpmock.RegisterResponder(http.MethodPost, tokenURL, httpmock.NewJsonResponderOrPanic(200, map[string]string{
			"access_token": "test-token", "token_type": "Bearer",
		}))
		httpmock.RegisterResponder(http.MethodGet, relationshipsGetURL, httpmock.NewJsonResponderOrPanic(200, &sheets.ValueRange{
			Values: sheetValues,
		}))

		batchUpdateCalled := false
		httpmock.RegisterResponder(http.MethodPost, relationshipsBatchUpdateURL, func(req *http.Request) (*http.Response, error) {
			batchUpdateCalled = true
			return httpmock.NewStringResponse(500, "should not batchUpdate"), nil
		})

		srv, err := mutils.NewSheetSRV(cred)
		require.NoError(t, err)

		exportCSV := filepath.Join(t.TempDir(), "reconciled-dry-run.csv")
		summary, err := SyncCommittedRelationships(context.Background(), relationshipSyncOptions{
			ModelsDir:              modelsDir,
			SpreadsheetID:          sheetID,
			ExportRelationshipsCSV: exportCSV,
			SyncToSheet:            true,
			DryRun:                 true,
			SheetsService:          srv,
		})
		require.NoError(t, err)
		assert.False(t, batchUpdateCalled)
		assert.Equal(t, 1, summary.ExistingMatched)
		assert.Equal(t, 0, summary.Missing)
		assert.Equal(t, 0, summary.Updated)
		assert.Contains(t, logBuf.String(), "4 existing would be updated")

		f, err := os.Open(exportCSV)
		require.NoError(t, err)
		defer func() { _ = f.Close() }()
		rows, err := csv.NewReader(f).ReadAll()
		require.NoError(t, err)
		require.Len(t, rows, 6)
		colIdx := make(map[string]int, len(rows[1]))
		for i, name := range rows[1] {
			colIdx[name] = i
		}
		var exportedFiles []string
		for _, r := range rows[2:] {
			exportedFiles = append(exportedFiles, r[colIdx["filename"]])
		}
		assert.Equal(t, []string{
			"changed-desc.json",
			"changed-oversized.json",
			"changed-selector.json",
			"changed-status.json",
		}, exportedFiles)
	})

	t.Run("preserves curated docs column and matches uppercase boolean cells", func(t *testing.T) {
		caseRoot := t.TempDir()
		caseModelsDir := filepath.Join(caseRoot, "models")
		writeRelationshipJSONFixture(t, caseModelsDir, "alpha", "v1.0.0", "unchanged-bools.json", `{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "enabled",
  "metadata": {"description": "same desc", "isAnnotation": true},
  "model": {"name": "alpha", "model": {"version": "v1.0.0"}},
  "selectors": [{"allow": {"from": [{"kind": "Pod"}], "to": [{"kind": "ConfigMap"}]}}]
}`)
		writeRelationshipJSONFixture(t, caseModelsDir, "alpha", "v1.0.0", "changed-with-docs.json", `{
  "kind": "edge", "type": "binding", "subType": "mount", "schemaVersion": "relationships.meshery.io/v1beta2",
  "status": "disabled",
  "metadata": {"description": "new desc", "isAnnotation": false},
  "model": {"name": "alpha", "model": {"version": "v1.0.0"}},
  "selectors": [{"allow": {"from": [{"kind": "Pod"}], "to": [{"kind": "Secret"}]}}]
}`)

		caseHeaders := []interface{}{
			"Model",                 // A
			"Version",               // B
			"kind",                  // C
			"type",                  // D
			"subType",               // E
			"schemaVersion",         // F
			"allow.from.kind",       // G
			"allow.to.kind",         // H
			"metadata.description",  // I
			"docs",                  // J - human-curated, not in relationship JSON
			"selector",              // K
			"filename",              // L
			"metadata.isAnnotation", // M
			"status",                // N
			"PublishToRegistry",     // O
		}
		caseValues := [][]interface{}{
			{"Notes row"},
			caseHeaders,
			{"alpha", "v1.0.0", "edge", "binding", "mount", "relationships.meshery.io/v1beta2", "Pod", "ConfigMap", "same desc", "https://docs.meshery.io/keep-unchanged", `[{"allow":{"from":[{"kind":"Pod"}],"to":[{"kind":"ConfigMap"}]}}]`, "unchanged-bools.json", "TRUE", "enabled", "TRUE"},
			{"alpha", "v1.0.0", "edge", "binding", "mount", "relationships.meshery.io/v1beta2", "Pod", "Secret", "old desc", "https://docs.meshery.io/keep-updated", `[{"allow":{"from":[{"kind":"Pod"}],"to":[{"kind":"Secret"}]}}]`, "changed-with-docs.json", "FALSE", "disabled", "FALSE"},
		}

		httpmock.Activate()
		t.Cleanup(httpmock.DeactivateAndReset)
		httpmock.RegisterResponder(http.MethodPost, tokenURL, httpmock.NewJsonResponderOrPanic(200, map[string]string{
			"access_token": "test-token", "token_type": "Bearer",
		}))
		httpmock.RegisterResponder(http.MethodGet, relationshipsGetURL, httpmock.NewJsonResponderOrPanic(200, &sheets.ValueRange{
			Values: caseValues,
		}))

		var batchReq *sheets.BatchUpdateValuesRequest
		httpmock.RegisterResponder(http.MethodPost, relationshipsBatchUpdateURL, func(req *http.Request) (*http.Response, error) {
			var decoded sheets.BatchUpdateValuesRequest
			require.NoError(t, json.NewDecoder(req.Body).Decode(&decoded))
			batchReq = &decoded
			return httpmock.NewJsonResponse(200, &sheets.BatchUpdateValuesResponse{
				SpreadsheetId: sheetID,
			})
		})

		srv, err := mutils.NewSheetSRV(cred)
		require.NoError(t, err)

		summary, err := SyncCommittedRelationships(context.Background(), relationshipSyncOptions{
			ModelsDir:     caseModelsDir,
			SpreadsheetID: sheetID,
			SyncToSheet:   true,
			SheetsService: srv,
		})
		require.NoError(t, err)
		assert.Equal(t, 2, summary.Scanned)
		assert.Equal(t, 1, summary.ExistingMatched)
		assert.Equal(t, 0, summary.Missing)
		assert.Equal(t, 1, summary.Updated)

		require.NotNil(t, batchReq)
		gotByRange := make(map[string][]interface{}, len(batchReq.Data))
		for _, vr := range batchReq.Data {
			require.Len(t, vr.Values, 1)
			gotByRange[vr.Range] = vr.Values[0]
		}
		assert.Len(t, gotByRange, 2)
		assert.Contains(t, gotByRange, "Relationships!A4:I4")
		assert.Contains(t, gotByRange, "Relationships!K4:O4")
		assert.Equal(t, "new desc", gotByRange["Relationships!A4:I4"][8])
	})
}
