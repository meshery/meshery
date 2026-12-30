// Copyright Meshery Authors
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

package design

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/require"
)

const (
	lintServiceID    = "0f6c3a8e-2b1d-4c3e-9a5f-1d2e3f4a5b6c"
	lintDeploymentID = "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d"
	lintMissingID    = "9e8d7c6b-5a49-4382-a716-f5e4d3c2b1a0"
	lintRelationID   = "7b6a5948-3726-4150-8f9e-8d7c6b5a4938"
	lintSchema       = `'{"type":"object","properties":{"spec":{"type":"object","properties":{"replicas":{"type":"integer"}}}}}'`
)

// lintTestDesign builds a design with a Service and a Deployment joined by a
// relationship. Each replacement swaps one placeholder, so a test changes
// only the part it checks.
func lintTestDesign(replacements ...string) string {
	design := `name: lint-test
schemaVersion: designs.meshery.io/v1beta3
version: 0.0.1
components:
  - id: SERVICE_ID
    displayName: web
    component:
      kind: Service
      version: v1
    model:
      name: kubernetes
    configuration: {}
  - id: DEPLOYMENT_ID
    displayName: DEPLOYMENT_NAME
    component:
      kind: DEPLOYMENT_KIND
      version: apps/v1
      schema: SCHEMA
    model:
      name: MODEL_NAME
    configuration:
      spec:
        replicas: REPLICAS
relationships:
  - id: RELATIONSHIP_ID
    kind: edge
    type: non-binding
    subType: network
    schemaVersion: relationships.meshery.io/v1beta3
    version: v1.0.0
    model:
      name: kubernetes
    selectors:
      - allow:
          from:
            - id: SERVICE_ID
              kind: Service
          to:
            - id: TARGET_ID
              kind: Deployment
`
	defaults := map[string]string{
		"SERVICE_ID":      lintServiceID,
		"DEPLOYMENT_ID":   lintDeploymentID,
		"DEPLOYMENT_NAME": "web",
		"DEPLOYMENT_KIND": "Deployment",
		"SCHEMA":          lintSchema,
		"MODEL_NAME":      "kubernetes",
		"REPLICAS":        "2",
		"RELATIONSHIP_ID": lintRelationID,
		"TARGET_ID":       lintDeploymentID,
	}
	for i := 0; i+1 < len(replacements); i += 2 {
		defaults[replacements[i]] = replacements[i+1]
	}
	// No placeholder contains another and no value contains a placeholder,
	// so the order of replacement does not matter.
	for placeholder, value := range defaults {
		design = strings.ReplaceAll(design, placeholder, value)
	}
	return design
}

// runLint writes design to a file and runs the real PreRunE and RunE of
// design lint with the flag validator in the command context.
func runLint(t *testing.T, design, format string, strict bool) (string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "design.yaml")
	require.NoError(t, os.WriteFile(path, []byte(design), 0o600))
	return runLintFile(t, path, format, strict)
}

func runLintFile(t *testing.T, path, format string, strict bool) (string, error) {
	t.Helper()
	return runLintFlags(t, path, lintDesignFlags{OutputFormat: format, Strict: strict})
}

func runLintFlags(t *testing.T, path string, flags lintDesignFlags) (string, error) {
	t.Helper()
	prevFlags, prevCtx := lintFlags, lintCmd.Context()
	t.Cleanup(func() {
		lintFlags = prevFlags
		lintCmd.SetContext(prevCtx)
		lintCmd.SetOut(nil)
	})
	lintCmd.SetContext(context.WithValue(context.Background(), mesheryctlflags.FlagValidatorKey, mesheryctlflags.GetFlagValidator()))
	lintFlags = flags
	var out bytes.Buffer
	lintCmd.SetOut(&out)
	args := []string{path}
	if err := lintCmd.PreRunE(lintCmd, args); err != nil {
		return "", err
	}
	err := lintCmd.RunE(lintCmd, args)
	return out.String(), err
}

func TestDesignLintCleanDesign(t *testing.T) {
	out, err := runLint(t, lintTestDesign(), "text", true)
	require.NoError(t, err)
	require.Contains(t, out, ": no issues found")
	require.Contains(t, out, "1 component(s) have no schema")
}

func TestDesignLintDanglingRelationship(t *testing.T) {
	out, err := runLint(t, lintTestDesign("TARGET_ID", lintMissingID), "text", false)
	require.ErrorIs(t, err, errLintFailed)
	require.Contains(t, out, "1 error(s), 0 warning(s)")
	require.Contains(t, out, "dangling-relationship: relationship "+lintRelationID+" (edge/non-binding/network) references component "+lintMissingID+", which is not in the design")
	require.Contains(t, out, "at /relationships/0/selectors/0/allow/to/0/id")
}

func TestDesignLintDanglingDenySelector(t *testing.T) {
	design := strings.Replace(lintTestDesign(), "              kind: Deployment\n", `              kind: Deployment
        deny:
          from:
            - id: `+lintMissingID+`
              kind: Service
          to:
            - id: `+lintDeploymentID+`
              kind: Deployment
`, 1)
	out, err := runLint(t, design, "text", false)
	require.ErrorIs(t, err, errLintFailed)
	require.Contains(t, out, "1 error(s), 0 warning(s)")
	require.Contains(t, out, "references component "+lintMissingID+", which is not in the design")
	require.Contains(t, out, "at /relationships/0/selectors/0/deny/from/0/id")
}

func TestDesignLintNullComponent(t *testing.T) {
	// The parser rejects a null entry before any check runs, so lint
	// reports it as a parse error instead of reaching a nil component.
	design := strings.Replace(lintTestDesign(), "components:\n", "components:\n  - null\n", 1)
	_, err := runLint(t, design, "text", false)
	require.Equal(t, ErrParseDesignFileCode, meshkiterrors.GetCode(err))
	require.Contains(t, err.Error(), "component at index 0 of the design is empty")
}

func TestDesignLintSchemaViolation(t *testing.T) {
	out, err := runLint(t, lintTestDesign("REPLICAS", `"two"`), "text", false)
	require.ErrorIs(t, err, errLintFailed)
	require.Contains(t, out, `schema: component "web": /spec/replicas: `)
	require.Contains(t, out, "at /components/1/configuration")
}

func TestDesignLintUnloadableSchemaIsAWarning(t *testing.T) {
	design := lintTestDesign("SCHEMA", `'{"type": 5}'`)
	out, err := runLint(t, design, "text", false)
	require.NoError(t, err)
	require.Contains(t, out, "0 error(s), 1 warning(s)")
	require.Contains(t, out, "the embedded schema cannot be loaded")

	_, err = runLint(t, design, "text", true)
	require.ErrorIs(t, err, errLintFailed, "--strict fails on warnings")
}

func TestDesignLintComponentChecks(t *testing.T) {
	for _, tc := range []struct {
		name         string
		replacements []string
		severity     string
		rule         string
		path         string
	}{
		{"duplicate id", []string{"DEPLOYMENT_ID", lintServiceID, "TARGET_ID", lintServiceID}, lintSeverityError, "duplicate-id", "/components/1/id"},
		{"missing id", []string{"DEPLOYMENT_ID", "00000000-0000-0000-0000-000000000000", "TARGET_ID", lintServiceID}, lintSeverityError, "missing-field", "/components/1/id"},
		{"missing kind", []string{"DEPLOYMENT_KIND", `""`}, lintSeverityError, "missing-field", "/components/1/component/kind"},
		{"missing model", []string{"MODEL_NAME", `""`}, lintSeverityError, "missing-field", "/components/1/model"},
		{"duplicate name", []string{"DEPLOYMENT_KIND", "Service"}, lintSeverityWarning, "duplicate-name", "/components/1/displayName"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runLint(t, lintTestDesign(tc.replacements...), "json", false)
			if tc.severity == lintSeverityError {
				require.ErrorIs(t, err, errLintFailed)
			} else {
				require.NoError(t, err)
			}
			var report lintReport
			require.NoError(t, json.Unmarshal([]byte(out), &report), out)
			require.Len(t, report.Findings, 1, out)
			got := report.Findings[0]
			require.Equal(t, tc.severity, got.Severity)
			require.Equal(t, tc.rule, got.Rule)
			require.Equal(t, tc.path, got.Path)
		})
	}
}

func TestDesignLintDuplicateNameNeedsTheSameKindAndName(t *testing.T) {
	// Joined with "/", kind "A/B" with name "C" and kind "A" with name "B/C"
	// would look the same. They are different components, so no warning.
	design := `components:
  - id: ` + lintServiceID + `
    displayName: C
    component:
      kind: A/B
    model:
      name: kubernetes
  - id: ` + lintDeploymentID + `
    displayName: B/C
    component:
      kind: A
    model:
      name: kubernetes
`
	out, err := runLint(t, design, "json", true)
	require.NoError(t, err, out)
	require.Contains(t, out, `"findings": []`)
}

func TestDesignLintResolvesReferencesBeforeTheSchemaCheck(t *testing.T) {
	const enumSchema = `'{"type":"object","properties":{"spec":{"type":"object","properties":{"type":{"type":"string","enum":["ClusterIP","NodePort"]}}}}}'`
	design := func(serviceType string) string {
		return `components:
  - id: ` + lintServiceID + `
    displayName: source
    component:
      kind: ConfigMap
    model:
      name: kubernetes
    configuration:
      data:
        type: ClusterIP
  - id: ` + lintDeploymentID + `
    displayName: web
    component:
      kind: Service
      schema: ` + enumSchema + `
    model:
      name: kubernetes
    configuration:
      spec:
        type: "` + serviceType + `"
`
	}

	// The raw reference text is not in the enum; the value it resolves to is.
	out, err := runLint(t, design("$(#ref.components.0.configuration.data.type)"), "text", true)
	require.NoError(t, err, out)
	require.Contains(t, out, ": no issues found")

	// A reference that names nothing is an error, as it is when deploying.
	out, err = runLint(t, design("$(#ref.components.9.configuration.data.type)"), "json", false)
	require.ErrorIs(t, err, errLintFailed)
	var report lintReport
	require.NoError(t, json.Unmarshal([]byte(out), &report), out)
	rules := []string{}
	for _, f := range report.Findings {
		rules = append(rules, f.Rule)
	}
	require.Contains(t, rules, "reference", out)
}

func TestDesignLintJSONOutput(t *testing.T) {
	out, err := runLint(t, lintTestDesign("TARGET_ID", lintMissingID), "JSON", false)
	require.ErrorIs(t, err, errLintFailed)

	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(out), &got), out)
	require.ElementsMatch(t, []string{"file", "errors", "warnings", "componentsWithoutSchema", "findings"}, keys(got))
	require.Equal(t, float64(1), got["errors"])
	require.Equal(t, float64(0), got["warnings"])
	require.Equal(t, float64(1), got["componentsWithoutSchema"])
	findings := got["findings"].([]any)
	require.Len(t, findings, 1)
	require.ElementsMatch(t, []string{"severity", "rule", "path", "message"}, keys(findings[0].(map[string]any)))

	// A clean design still prints an empty list, not null.
	out, err = runLint(t, lintTestDesign(), "json", false)
	require.NoError(t, err)
	require.Contains(t, out, `"findings": []`)
}

func TestDesignLintInputErrors(t *testing.T) {
	_, err := runLintFile(t, filepath.Join(t.TempDir(), "missing.yaml"), "text", false)
	require.Equal(t, utils.ErrFileReadCode, meshkiterrors.GetCode(err))

	_, err = runLint(t, "components: [", "text", false)
	require.Equal(t, ErrParseDesignFileCode, meshkiterrors.GetCode(err))

	_, err = runLint(t, lintTestDesign(), "xml", false)
	require.True(t, isOutputFormatError(err), "got %v", err)
	require.False(t, errors.Is(err, errLintFailed))
}

// writeLintModels writes component definitions the way models/ lays them out.
// Each key is <model>/<model version>/<Kind>.
func writeLintModels(t *testing.T, definitions map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for key, definition := range definitions {
		parts := strings.Split(key, "/")
		folder := filepath.Join(dir, parts[0], parts[1], "v1.0.0", "components")
		require.NoError(t, os.MkdirAll(folder, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(folder, parts[2]+".json"), []byte(definition), 0o600))
	}
	return dir
}

// lintDefinitionJSON is a component definition as models/ stores it, with the
// schema as a JSON string.
func lintDefinitionJSON(status, modelStatus, modelVersion, apiVersion, schema string) string {
	quoted, _ := json.Marshal(schema)
	return `{"status":"` + status + `","model":{"status":"` + modelStatus + `","model":{"version":"` + modelVersion +
		`"}},"component":{"version":"` + apiVersion + `","schema":` + string(quoted) + `}}`
}

func runLintWithModels(t *testing.T, design, modelsDir string) (lintReport, error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "design.yaml")
	require.NoError(t, os.WriteFile(file, []byte(design), 0o600))
	out, err := runLintFlags(t, file, lintDesignFlags{OutputFormat: "json", ModelsDir: modelsDir})
	var report lintReport
	if out != "" {
		require.NoError(t, json.Unmarshal([]byte(out), &report), out)
	}
	return report, err
}

func TestDesignLintModelsDir(t *testing.T) {
	const anySchema = `{"type":"object"}`
	modelsDir := writeLintModels(t, map[string]string{
		"kubernetes/v1.35.0/Service":    lintDefinitionJSON("enabled", "enabled", "v1.35.0", "v1", anySchema),
		"kubernetes/v1.35.0/Deployment": lintDefinitionJSON("enabled", "enabled", "v1.35.0", "apps/v1", anySchema),
		"kubernetes/v1.35.0/Hidden":     lintDefinitionJSON("ignored", "enabled", "v1.35.0", "apps/v1", anySchema),
		"kubernetes/v1.35.0/Broken":     "{",
		"retired/v1.0.0/Deployment":     lintDefinitionJSON("enabled", "ignored", "v1.0.0", "apps/v1", anySchema),
	})

	report, err := runLintWithModels(t, lintTestDesign(), modelsDir)
	require.NoError(t, err)
	require.Empty(t, report.Findings)
	require.Zero(t, report.ComponentsWithoutSchema, "the Service gets its schema from the models directory")

	for _, tc := range []struct {
		name, from, to string
		want           lintFinding
	}{
		{"unknown model", "MODEL_NAME", "kubernetse", lintFinding{lintSeverityError, "unknown-model", "/components/1/model",
			`component "web": model "kubernetse" is not in ` + modelsDir}},
		{"unknown kind", "DEPLOYMENT_KIND", "Deploymentt", lintFinding{lintSeverityError, "unknown-component", "/components/1/component/kind",
			`component "web": model kubernetes has no enabled component of kind "Deploymentt" in ` + modelsDir}},
		{"kind in the wrong case", "DEPLOYMENT_KIND", "deployment", lintFinding{lintSeverityError, "unknown-component", "/components/1/component/kind",
			`component "web": model kubernetes has no enabled component of kind "deployment" in ` + modelsDir}},
		{"unknown apiVersion", "apps/v1", "apps/v1beta1", lintFinding{lintSeverityError, "unknown-component", "/components/1/component/version",
			`component "web": kind Deployment of model kubernetes has no apiVersion "apps/v1beta1" in ` + modelsDir + `, only apps/v1`}},
		{"ignored component", "DEPLOYMENT_KIND", "Hidden", lintFinding{lintSeverityError, "unknown-component", "/components/1/component/kind",
			`component "web": model kubernetes has no enabled component of kind "Hidden" in ` + modelsDir}},
		{"ignored model", "MODEL_NAME", "retired", lintFinding{lintSeverityError, "unknown-component", "/components/1/component/kind",
			`component "web": model retired has no enabled component of kind "Deployment" in ` + modelsDir}},
		{"unreadable definition", "DEPLOYMENT_KIND", "Broken", lintFinding{lintSeverityWarning, "unknown-component", "/components/1/component",
			`component "web": its definition cannot be read, so it was not checked: kubernetes/v1.35.0/v1.0.0/components/Broken.json: unexpected end of JSON input`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := runLintWithModels(t, lintTestDesign(tc.from, tc.to), modelsDir)
			if tc.want.Severity == lintSeverityError {
				require.ErrorIs(t, err, errLintFailed)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, []lintFinding{tc.want}, report.Findings)
		})
	}

	// The server looks a kind up by the part before its first dot.
	report, err = runLintWithModels(t, lintTestDesign("DEPLOYMENT_KIND", "Deployment.apps"), modelsDir)
	require.NoError(t, err)
	require.Empty(t, report.Findings)
}

func TestDesignLintModelsDirSchema(t *testing.T) {
	replicas := func(kind string) string {
		return `{"type":"object","properties":{"spec":{"type":"object","properties":{"replicas":{"type":"` + kind + `"}}}}}`
	}
	modelsDir := writeLintModels(t, map[string]string{
		"kubernetes/v1.35.0/Service":    lintDefinitionJSON("enabled", "enabled", "v1.35.0", "v1", ""),
		"kubernetes/v1.35.0/Deployment": lintDefinitionJSON("enabled", "enabled", "v1.35.0", "apps/v1", replicas("string")),
		"kubernetes/v1.36.0/Deployment": lintDefinitionJSON("enabled", "enabled", "v1.36.0", "apps/v1", replicas("integer")),
		"kubernetes/v1.35.0/Annotation": lintDefinitionJSON("enabled", "enabled", "v1.35.0", "apps/v1", ""),
	})
	design := func(modelVersion, schema string) string {
		// REPLICAS stays 2, so only the integer schema accepts it.
		return lintTestDesign("SCHEMA", schema, "MODEL_NAME", "kubernetes\n      model:\n        version: "+modelVersion)
	}

	// No embedded schema: the definition of the design's model version decides.
	report, err := runLintWithModels(t, design("v1.35.0", `""`), modelsDir)
	require.ErrorIs(t, err, errLintFailed)
	require.Len(t, report.Findings, 1)
	require.Equal(t, "schema", report.Findings[0].Rule)
	require.Contains(t, report.Findings[0].Message, "/spec/replicas: ")
	require.Equal(t, 1, report.ComponentsWithoutSchema, "the Service has no schema in the models directory either")

	report, err = runLintWithModels(t, design("v1.36.0", `""`), modelsDir)
	require.NoError(t, err)
	require.Empty(t, report.Findings)

	// A model version that is not there is no error: the server falls back to another one too.
	report, err = runLintWithModels(t, design("v1.99.0", `""`), modelsDir)
	require.NoError(t, err)
	require.Empty(t, report.Findings)

	// The registered schema wins over an embedded one that would accept the value.
	report, err = runLintWithModels(t, design("v1.35.0", lintSchema), modelsDir)
	require.ErrorIs(t, err, errLintFailed)
	require.Len(t, report.Findings, 1)
	require.Equal(t, "schema", report.Findings[0].Rule)

	// It wins when it is empty too: the server does not check the configuration
	// of an annotation, so an embedded schema that rejects it is not used.
	report, err = runLintWithModels(t, lintTestDesign("DEPLOYMENT_KIND", "Annotation", "REPLICAS", `"two"`), modelsDir)
	require.NoError(t, err)
	require.Empty(t, report.Findings)
	require.Equal(t, 2, report.ComponentsWithoutSchema)
}

func TestDesignLintModelsDirWithoutDefinitions(t *testing.T) {
	for _, dir := range []string{t.TempDir(), filepath.Join(t.TempDir(), "missing")} {
		_, err := runLintWithModels(t, lintTestDesign(), dir)
		require.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
		require.False(t, errors.Is(err, errLintFailed))
	}
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
