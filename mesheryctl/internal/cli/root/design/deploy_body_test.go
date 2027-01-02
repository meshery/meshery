package design

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// The page-two lookup tests compare printed output only. This one captures the
// deploy body and checks that design deploy sends the exact-name design from
// page 1, not the first design returned by the search.
func TestDeployDeploysTheExactNameDesignFromThePageTwo(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok, "not able to get current working directory")
	fixtures := filepath.Join(filepath.Dir(filename), "fixtures")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(fixtures, name))
		require.NoError(t, err)
		return string(b)
	}

	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)
	base := testContext.BaseURL

	httpmock.RegisterResponder("GET", base+"/api/pattern?populate=pattern_file&search=nginx", httpmock.NewStringResponder(http.StatusOK, read("design.search.page0.response.golden")))
	httpmock.RegisterResponder("GET", base+"/api/pattern?page=1&populate=pattern_file&search=nginx", httpmock.NewStringResponder(http.StatusOK, read("design.search.page1.response.golden")))

	var deployBody []byte
	httpmock.RegisterResponder("POST", base+"/api/pattern/deploy?verify=true", func(req *http.Request) (*http.Response, error) {
		payload, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		deployBody = payload
		return httpmock.NewStringResponse(http.StatusOK, read("deploy.designdeploy.response.golden")), nil
	})

	require.NoError(t, deployDesignCmd.RunE(deployDesignCmd, []string{"nginx"}))

	var deployed struct {
		PatternFile string `json:"patternFile"`
	}
	require.NoError(t, json.Unmarshal(deployBody, &deployed))
	assert.Contains(t, deployed.PatternFile, "NginxExact")
	assert.NotContains(t, deployed.PatternFile, "MesheryGeneratedPatternFile")
}

func TestDeployPreservesAdditionalProperties(t *testing.T) {
	const (
		customNote  = "🚀 café 日本語"
		customStyle = "red"
		plainDate   = "2026-12-28"
		midnightTS  = "2026-12-28T00:00:00Z"
		fracTS      = "2026-12-28T10:00:00.123Z"
		bigIntStr   = "9007199254740993"
	)

	designDoc := map[string]any{
		"id":            "11111111-1111-4111-8111-111111111111",
		"name":          "dep-test",
		"schemaVersion": "designs.meshery.io/v1beta3",
		"version":       "0.0.1",
		"components": []map[string]any{
			{
				"id":            "22222222-2222-4222-8222-222222222222",
				"schemaVersion": "components.meshery.io/v1beta1",
				"version":       "v1.0.0",
				"displayName":   "db",
				"component":     map[string]any{"kind": "Deployment", "version": "apps/v1"},
				"metadata":      map[string]any{},
				"configuration": map[string]any{},
			},
			{
				"id":            "33333333-3333-4333-8333-333333333333",
				"schemaVersion": "components.meshery.io/v1beta1",
				"version":       "v1.0.0",
				"displayName":   "app",
				"component":     map[string]any{"kind": "Deployment", "version": "apps/v1"},
				"metadata": map[string]any{
					"dependsOn":  []string{"db"},
					"customKey":  customNote,
					"yes":        "yes",
					"no":         "no",
					"on":         "on",
					"off":        "off",
					"dateStr":    plainDate,
					"plainDate":  plainDate,
					"midnightTS": midnightTS,
					"fracTS":     fracTS,
					"42":         "numeric-key",
				},
				"styles": map[string]any{
					"position":    map[string]any{"x": 10, "y": 20},
					"customStyle": customStyle,
				},
				"configuration": map[string]any{
					"bigInt": json.Number(bigIntStr),
				},
			},
		},
		"relationships": []any{},
	}
	designJSON, err := json.Marshal(designDoc)
	require.NoError(t, err)

	designYAML := `id: 11111111-1111-4111-8111-111111111111
name: dep-test
schemaVersion: designs.meshery.io/v1beta3
version: 0.0.1
components:
  - id: 22222222-2222-4222-8222-222222222222
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: db
    component:
      kind: Deployment
      version: apps/v1
    metadata: {}
    configuration: {}
  - id: 33333333-3333-4333-8333-333333333333
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: app
    component:
      kind: Deployment
      version: apps/v1
    metadata:
      dependsOn:
        - db
      customKey: "🚀 café 日本語"
      yes: yes
      no: no
      on: on
      off: off
      dateStr: "2026-12-28"
      plainDate: 2026-12-28
      midnightTS: 2026-12-28T00:00:00Z
      fracTS: 2026-12-28T10:00:00.123Z
      42: numeric-key
    styles:
      position:
        x: 10
        y: 20
      customStyle: red
    configuration:
      bigInt: 9007199254740993
relationships: []
`

	importRespJSON, err := json.Marshal([]map[string]any{
		{
			"id":          "11111111-1111-4111-8111-111111111111",
			"name":        "dep-test",
			"patternFile": string(designJSON),
		},
	})
	require.NoError(t, err)

	importRespYAML, err := json.Marshal([]map[string]any{
		{
			"id":          "11111111-1111-4111-8111-111111111111",
			"name":        "dep-test",
			"patternFile": designYAML,
		},
	})
	require.NoError(t, err)

	searchRespYAML, err := json.Marshal(map[string]any{
		"page":       0,
		"pageSize":   10,
		"totalCount": 1,
		"patterns": []map[string]any{
			{
				"id":          "11111111-1111-4111-8111-111111111111",
				"name":        "dep-test",
				"patternFile": designYAML,
			},
		},
	})
	require.NoError(t, err)

	tests := []struct {
		name       string
		fileExt    string
		fileBody   string
		skipSave   bool
		byName     bool
		importResp string
	}{
		{name: "skip-save json", fileExt: ".json", fileBody: string(designJSON), skipSave: true},
		{name: "skip-save yaml", fileExt: ".yaml", fileBody: designYAML, skipSave: true},
		{name: "default import and deploy json", fileExt: ".json", fileBody: string(designJSON), importResp: string(importRespJSON)},
		{name: "default import and deploy yaml", fileExt: ".yaml", fileBody: designYAML, importResp: string(importRespYAML)},
		{name: "by design name yaml", byName: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			utils.TokenFlag = utils.GetToken(t)
			base := testContext.BaseURL

			origFlags := designDeployFlags
			t.Cleanup(func() { designDeployFlags = origFlags })

			var args []string
			if tc.byName {
				designDeployFlags = cmdDesignDeployFlags{}
				args = []string{"dep-test"}
				httpmock.RegisterResponder("GET", base+"/api/pattern?populate=pattern_file&search=dep-test", httpmock.NewStringResponder(http.StatusOK, string(searchRespYAML)))
			} else {
				designPath := filepath.Join(t.TempDir(), "design"+tc.fileExt)
				require.NoError(t, os.WriteFile(designPath, []byte(tc.fileBody), 0o600))
				designDeployFlags = cmdDesignDeployFlags{
					File:     designPath,
					SkipSave: tc.skipSave,
				}
				if !tc.skipSave {
					httpmock.RegisterResponder("POST", base+"/api/pattern/import", httpmock.NewStringResponder(http.StatusOK, tc.importResp))
				}
			}

			var deployBody []byte
			httpmock.RegisterResponder("POST", base+"/api/pattern/deploy?verify=true", func(req *http.Request) (*http.Response, error) {
				payload, err := io.ReadAll(req.Body)
				if err != nil {
					return nil, err
				}
				deployBody = payload
				return httpmock.NewStringResponse(http.StatusOK, `{"message":"deployed"}`), nil
			})

			require.NoError(t, deployDesignCmd.RunE(deployDesignCmd, args))

			var deployed struct {
				PatternFile string `json:"patternFile"`
			}
			require.NoError(t, json.Unmarshal(deployBody, &deployed))

			// Verify the wire payload is YAML, not JSON.
			assert.False(t, json.Valid([]byte(deployed.PatternFile)), "deploy patternFile must stay YAML, not JSON")

			// Parse raw YAML with yaml.v3 and check every field and value survives on the wire.
			var doc map[string]any
			require.NoError(t, yaml.Unmarshal([]byte(deployed.PatternFile), &doc))
			comps, ok := doc["components"].([]any)
			require.True(t, ok)
			require.Len(t, comps, 2)
			appDoc, ok := comps[1].(map[string]any)
			require.True(t, ok)

			meta, ok := appDoc["metadata"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, []any{"db"}, meta["dependsOn"])
			assert.Equal(t, customNote, meta["customKey"])
			assert.Equal(t, "yes", meta["yes"])
			assert.Equal(t, "no", meta["no"])
			assert.Equal(t, "on", meta["on"])
			assert.Equal(t, "off", meta["off"])
			assert.Equal(t, plainDate, meta["dateStr"])
			assert.Equal(t, plainDate, meta["plainDate"])
			assert.Equal(t, midnightTS, meta["midnightTS"])
			assert.Equal(t, fracTS, meta["fracTS"])
			assert.Equal(t, "numeric-key", meta["42"])

			styles, ok := appDoc["styles"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, customStyle, styles["customStyle"])
			pos, ok := styles["position"].(map[string]any)
			require.True(t, ok)
			assert.EqualValues(t, 10, pos["x"])
			assert.EqualValues(t, 20, pos["y"])

			assert.Contains(t, deployed.PatternFile, "bigInt: 9007199254740993")
		})
	}
}

func TestParsePatternForDeployRejectsDuplicateKeys(t *testing.T) {
	raw := `name: dup-keys
schemaVersion: designs.meshery.io/v1beta3
components:
  - id: 11111111-1111-4111-8111-111111111111
    displayName: app
    component:
      kind: Deployment
      version: apps/v1
    metadata:
      42: first
      "42": second
`
	_, err := parsePatternForDeploy(raw)
	require.Error(t, err)
	assert.Equal(t, ErrParseDesignFileCode, meshkiterrors.GetCode(err))
	assert.Contains(t, err.Error(), "duplicate YAML key")
}

func TestParsePatternForDeployHandlesMergeKeysAndAliases(t *testing.T) {
	t.Run("single merge key with explicit override", func(t *testing.T) {
		raw := `name: merge-single
schemaVersion: designs.meshery.io/v1beta3
components:
  - id: 11111111-1111-4111-8111-111111111111
    displayName: app
    component:
      kind: Deployment
      version: apps/v1
    configuration:
      base: &base
        a: 1
        b: 2
      merged:
        <<: *base
        b: 20
        c: 3
      literalKey:
        "<<": literal
`
		pf, err := parsePatternForDeploy(raw)
		require.NoError(t, err)
		merged, ok := pf.Components[0].Configuration["merged"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, json.Number("1"), merged["a"])
		assert.Equal(t, json.Number("20"), merged["b"])
		assert.Equal(t, json.Number("3"), merged["c"])
		_, hasMergeKey := merged["<<"]
		assert.False(t, hasMergeKey)
		literalKey, ok := pf.Components[0].Configuration["literalKey"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "literal", literalKey["<<"])
	})

	t.Run("sequence merge key prefers earlier mapping", func(t *testing.T) {
		raw := `name: merge-seq
schemaVersion: designs.meshery.io/v1beta3
components:
  - id: 11111111-1111-4111-8111-111111111111
    displayName: app
    component:
      kind: Deployment
      version: apps/v1
    configuration:
      d1: &d1
        a: 1
        b: 2
      d2: &d2
        b: 22
        c: 3
      merged:
        <<: [*d1, *d2]
        d: 4
`
		pf, err := parsePatternForDeploy(raw)
		require.NoError(t, err)
		merged, ok := pf.Components[0].Configuration["merged"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, json.Number("1"), merged["a"])
		assert.Equal(t, json.Number("2"), merged["b"])
		assert.Equal(t, json.Number("3"), merged["c"])
		assert.Equal(t, json.Number("4"), merged["d"])
	})

	t.Run("self-referencing alias returns error", func(t *testing.T) {
		raw := `name: self-ref
schemaVersion: designs.meshery.io/v1beta3
components:
  - id: 11111111-1111-4111-8111-111111111111
    displayName: app
    component:
      kind: Deployment
      version: apps/v1
    configuration:
      loop: &loop
        self: *loop
`
		_, err := parsePatternForDeploy(raw)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "contains itself")
	})

	t.Run("excessive aliasing returns error", func(t *testing.T) {
		raw := `name: deep-alias
schemaVersion: designs.meshery.io/v1beta3
components:
  - id: 11111111-1111-4111-8111-111111111111
    displayName: app
    component:
      kind: Deployment
      version: apps/v1
    configuration:
      a0: &a0 ["x"]
      a1: &a1 [*a0, *a0]
      a2: &a2 [*a1, *a1]
      a3: &a3 [*a2, *a2]
      a4: &a4 [*a3, *a3]
      a5: &a5 [*a4, *a4]
      a6: &a6 [*a5, *a5]
      a7: &a7 [*a6, *a6]
      a8: &a8 [*a7, *a7]
      a9: &a9 [*a8, *a8]
      a10: &a10 [*a9, *a9]
      a11: &a11 [*a10, *a10]
      a12: &a12 [*a11, *a11]
`
		_, err := parsePatternForDeploy(raw)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "excessive aliasing")
	})
}

func TestParsePatternForDeployEdgeCasesTagRewrite(t *testing.T) {
	t.Run("component.version 1.20 stays 1.20", func(t *testing.T) {
		raw := `name: ver-test
version: 1.20
schemaVersion: designs.meshery.io/v1beta3
components:
  - id: 11111111-1111-4111-8111-111111111111
    displayName: app
    version: 2.10
    component:
      kind: Deployment
      version: 1.20
`
		pf, err := parsePatternForDeploy(raw)
		require.NoError(t, err)
		assert.Equal(t, "1.20", pf.Version)
		assert.Equal(t, "2.10", pf.Components[0].Version)
		assert.Equal(t, "1.20", pf.Components[0].Component.Version)
	})

	t.Run("binary scalar decodes to string", func(t *testing.T) {
		raw := `name: bin-test
schemaVersion: designs.meshery.io/v1beta3
components:
  - id: 11111111-1111-4111-8111-111111111111
    displayName: app
    component:
      kind: Deployment
      version: apps/v1
    configuration:
      message: !!binary aGVsbG8=
`
		pf, err := parsePatternForDeploy(raw)
		require.NoError(t, err)
		assert.Equal(t, "hello", pf.Components[0].Configuration["message"])
	})

	t.Run("overridden self-referencing merge entry succeeds", func(t *testing.T) {
		raw := `name: overridden-merge
schemaVersion: designs.meshery.io/v1beta3
components:
  - id: 11111111-1111-4111-8111-111111111111
    displayName: app
    component:
      kind: Deployment
      version: apps/v1
    configuration:
      value: kept
      <<:
        value: &loop [*loop]
`
		pf, err := parsePatternForDeploy(raw)
		require.NoError(t, err)
		assert.Equal(t, "kept", pf.Components[0].Configuration["value"])
	})

	t.Run("metadata and styles keep 64-bit integer precision", func(t *testing.T) {
		raw := `name: big-int-meta
schemaVersion: designs.meshery.io/v1beta3
components:
  - id: 11111111-1111-4111-8111-111111111111
    displayName: app
    component:
      kind: Deployment
      version: apps/v1
    metadata:
      customId: 9007199254740993
    styles:
      customStyleId: 9007199254740993
`
		pf, err := parsePatternForDeploy(raw)
		require.NoError(t, err)
		assert.Equal(t, json.Number("9007199254740993"), pf.Components[0].Metadata.AdditionalProperties["customId"])
		assert.Equal(t, json.Number("9007199254740993"), pf.Components[0].Styles.AdditionalProperties["customStyleId"])
	})

	t.Run("non-finite floats rejected", func(t *testing.T) {
		for _, tok := range []string{".inf", "-.inf", ".nan"} {
			raw := "name: nf\nschemaVersion: designs.meshery.io/v1beta3\ncomponents:\n  - id: 11111111-1111-4111-8111-111111111111\n    displayName: app\n    component:\n      kind: Deployment\n      version: apps/v1\n    configuration:\n      v: " + tok + "\n"
			_, err := parsePatternForDeploy(raw)
			require.Error(t, err, tok)
			assert.Equal(t, ErrParseDesignFileCode, meshkiterrors.GetCode(err), tok)
		}
	})
}

func TestParsePatternForDeployUnquotedStringFields(t *testing.T) {
	raw := `name: 123
schemaVersion: designs.meshery.io/v1beta3
components:
  - id: 11111111-1111-4111-8111-111111111111
    displayName: 1.20
    component:
      kind: Deployment
      version: apps/v1
    metadata:
      dependsOn:
        - db
`
	pf, err := parsePatternForDeploy(raw)
	require.NoError(t, err)
	assert.Equal(t, "123", pf.Name)
	assert.Equal(t, "1.20", pf.Components[0].DisplayName)
	assert.Equal(t, []any{"db"}, pf.Components[0].Metadata.AdditionalProperties["dependsOn"])
}
