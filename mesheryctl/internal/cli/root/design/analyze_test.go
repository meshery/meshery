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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/ghodss/yaml"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/policies/security"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const wildcardDesignYAML = `id: 11111111-1111-4111-8111-111111111111
name: wildcard-rbac-demo
schemaVersion: designs.meshery.io/v1beta3
version: 0.0.1
components:
  - id: 22222222-2222-4222-8222-222222222222
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: admin-role
    component:
      kind: ClusterRole
      version: rbac.authorization.k8s.io/v1
    metadata: {}
    configuration:
      metadata:
        name: admin-role
      rules:
        - apiGroups: ["*"]
          resources: ["*"]
          verbs: ["*"]
  - id: 33333333-3333-4333-8333-333333333333
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: admin-binding
    component:
      kind: ClusterRoleBinding
      version: rbac.authorization.k8s.io/v1
    metadata: {}
    configuration:
      metadata:
        name: admin-binding
      roleRef:
        apiGroup: rbac.authorization.k8s.io
        kind: ClusterRole
        name: admin-role
      subjects:
        - kind: ServiceAccount
          name: app-sa
          namespace: default
  - id: 44444444-4444-4444-8444-444444444444
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: app-sa
    component:
      kind: ServiceAccount
      version: v1
    metadata: {}
    configuration:
      metadata:
        name: app-sa
        namespace: default
  - id: 55555555-5555-4555-8555-555555555555
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: app-deploy
    component:
      kind: Deployment
      version: apps/v1
    metadata: {}
    configuration:
      metadata:
        name: app-deploy
        namespace: default
      spec:
        template:
          spec:
            serviceAccountName: app-sa
relationships: []
`

const cleanDesignYAML = `id: 11111111-1111-4111-8111-111111111111
name: least-privilege
schemaVersion: designs.meshery.io/v1beta3
version: 0.0.1
components:
  - id: 22222222-2222-4222-8222-222222222222
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: pod-reader
    component:
      kind: Role
      version: rbac.authorization.k8s.io/v1
    metadata: {}
    configuration:
      metadata:
        name: pod-reader
        namespace: default
      rules:
        - apiGroups: [""]
          resources: ["pods"]
          verbs: ["get", "list"]
relationships: []
`

func writeTempDesign(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	return p
}

func runAnalyzeCmd(t *testing.T, filePath, format string) (string, error) {
	t.Helper()
	prev := designAnalyzeFlagsProvided
	t.Cleanup(func() {
		designAnalyzeFlagsProvided = prev
	})
	designAnalyzeFlagsProvided = cmdDesignAnalyzeFlags{
		File:         filePath,
		OutputFormat: format,
	}

	var buf bytes.Buffer
	if err := analyzeDesignCmd.PreRunE(analyzeDesignCmd, nil); err != nil {
		return buf.String(), err
	}
	err := executeAnalyze(&buf, filePath, format)
	return buf.String(), err
}

func TestDesignAnalyzeWildcardFindings(t *testing.T) {
	path := writeTempDesign(t, "wildcard.yaml", wildcardDesignYAML)

	t.Run("table format", func(t *testing.T) {
		out, err := runAnalyzeCmd(t, path, "table")
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrDesignAnalysisFindings(1))
		assert.Contains(t, out, "RULE")
		assert.Contains(t, out, "SEC-RBAC-001")
		assert.Contains(t, out, "critical")
		assert.Contains(t, out, "ClusterRole/admin-role")
		assert.NotContains(t, out, "PATH  REMEDIATION")
		assert.Contains(t, out, "Remediations:")
		assert.Contains(t, out, "- SEC-RBAC-001:")
	})

	t.Run("json format", func(t *testing.T) {
		out, err := runAnalyzeCmd(t, path, "json")
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrDesignAnalysisFindings(1))
		var report security.Report
		require.NoError(t, json.Unmarshal([]byte(out), &report))
		assert.Equal(t, "wildcard-rbac-demo", report.DesignName)
		require.Len(t, report.Findings, 1)
		assert.Equal(t, security.RuleRBACWildcard, report.Findings[0].RuleID)
		assert.Equal(t, security.SeverityCritical, report.Findings[0].Severity)
	})

	t.Run("uppercase and padded json format", func(t *testing.T) {
		out, err := runAnalyzeCmd(t, path, " JSON ")
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrDesignAnalysisFindings(1))
		var report security.Report
		require.NoError(t, json.Unmarshal([]byte(out), &report))
		assert.Equal(t, "wildcard-rbac-demo", report.DesignName)
		require.Len(t, report.Findings, 1)
	})

	t.Run("yaml format", func(t *testing.T) {
		out, err := runAnalyzeCmd(t, path, "yaml")
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrDesignAnalysisFindings(1))
		var report security.Report
		require.NoError(t, yaml.Unmarshal([]byte(out), &report))
		assert.Equal(t, "wildcard-rbac-demo", report.DesignName)
		require.Len(t, report.Findings, 1)
		assert.Equal(t, security.RuleRBACWildcard, report.Findings[0].RuleID)
	})
}

func TestDesignAnalyzeAcceptsValidJSONInvalidForYAML(t *testing.T) {
	const escapedJSONDesign = `{
  "id": "11111111-1111-4111-8111-111111111111",
  "name": "a\/b \ud83d\ude00",
  "schemaVersion": "designs.meshery.io/v1beta3",
  "version": "0.0.1",
  "components": [
    {
      "id": "22222222-2222-4222-8222-222222222222",
      "schemaVersion": "components.meshery.io/v1beta1",
      "version": "v1.0.0",
      "displayName": "pod-reader",
      "component": {
        "kind": "Role",
        "version": "rbac.authorization.k8s.io/v1"
      },
      "metadata": {},
      "configuration": {
        "metadata": {
          "name": "pod-reader",
          "namespace": "default"
        },
        "rules": [
          {
            "apiGroups": [""],
            "resources": ["pods"],
            "verbs": ["get", "list"]
          }
        ]
      }
    }
  ],
  "relationships": []
}`
	path := writeTempDesign(t, "escaped.json", escapedJSONDesign)

	out, err := runAnalyzeCmd(t, path, "json")
	require.NoError(t, err)
	var report security.Report
	require.NoError(t, json.Unmarshal([]byte(out), &report))
	assert.Equal(t, "a/b 😀", report.DesignName)
	assert.Empty(t, report.Findings)
}

func TestDesignAnalyzeCleanDesign(t *testing.T) {
	path := writeTempDesign(t, "clean.yaml", cleanDesignYAML)

	t.Run("table format", func(t *testing.T) {
		out, err := runAnalyzeCmd(t, path, "table")
		require.NoError(t, err)
		assert.Contains(t, out, "No security findings.")
	})

	t.Run("json format", func(t *testing.T) {
		out, err := runAnalyzeCmd(t, path, "json")
		require.NoError(t, err)
		var report security.Report
		require.NoError(t, json.Unmarshal([]byte(out), &report))
		assert.Empty(t, report.Findings)
	})

	t.Run("yaml format", func(t *testing.T) {
		out, err := runAnalyzeCmd(t, path, "yaml")
		require.NoError(t, err)
		var report security.Report
		require.NoError(t, yaml.Unmarshal([]byte(out), &report))
		assert.Empty(t, report.Findings)
	})
}

func TestDesignAnalyzeRejectsInvalidInputs(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		format   string
		wantCode string
		wantErr  error
	}{
		{
			name:    "empty file",
			content: "",
			format:  "table",
			wantErr: ErrInvalidDesignFile(errors.New("design file is empty")),
		},
		{
			name:    "whitespace-only file",
			content: "   \n\t\n",
			format:  "table",
			wantErr: ErrInvalidDesignFile(errors.New("design file is empty")),
		},
		{
			name:    "invalid yaml",
			content: "components: [unterminated",
			format:  "table",
			wantErr: ErrParseDesignFile(errors.New("yaml: line 1: did not find expected ',' or ']'")),
		},
		{
			name:    "zero components",
			content: "name: empty\nschemaVersion: designs.meshery.io/v1beta3\ncomponents: []\n",
			format:  "table",
			wantErr: ErrInvalidDesignFile(errors.New("design contains no components; expected a Meshery design file with at least one component")),
		},
		{
			name:    "nil-only components",
			content: "name: nil-only\nschemaVersion: designs.meshery.io/v1beta3\ncomponents:\n  - null\n",
			format:  "table",
			wantErr: ErrInvalidDesignFile(errors.New("design contains no components; expected a Meshery design file with at least one component")),
		},
		{
			name: "annotation-only components",
			content: `name: annotations-only
schemaVersion: designs.meshery.io/v1beta3
components:
  - id: 22222222-2222-4222-8222-222222222222
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: note
    component:
      kind: Annotation
      version: core.meshery.io/v1alpha1
    metadata:
      isAnnotation: true
    configuration: {}
`,
			format:  "table",
			wantErr: ErrInvalidDesignFile(errors.New("design contains no components; expected a Meshery design file with at least one component")),
		},
		{
			name:    "multiple yaml documents",
			content: cleanDesignYAML + "\n---\n" + wildcardDesignYAML,
			format:  "table",
			wantErr: ErrParseDesignFile(errors.New("multiple YAML documents are not supported; provide a single Meshery design document")),
		},
		{
			name:    "trailing invalid yaml after document separator",
			content: cleanDesignYAML + "\n---\ncomponents: [unterminated\n",
			format:  "table",
			wantErr: ErrParseDesignFile(errors.New("unexpected trailing YAML content: yaml: line 24: did not find expected ',' or ']'")),
		},
		{
			name: "raw kubernetes manifest",
			content: `apiVersion: v1
kind: Pod
metadata:
  name: nginx
spec:
  containers:
    - name: nginx
      image: nginx:latest
`,
			format:  "table",
			wantErr: ErrInvalidDesignFile(errors.New("design contains no components; expected a Meshery design file with at least one component")),
		},
		{
			name:     "unsupported output format",
			content:  cleanDesignYAML,
			format:   "sarif",
			wantCode: display.ErrUnsupportedFormatCode,
			wantErr:  errAnalyzeUnsupportedFormat("sarif"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTempDesign(t, "input.yaml", tc.content)
			_, err := runAnalyzeCmd(t, path, tc.format)
			require.Error(t, err)
			if tc.wantCode != "" {
				assert.Equal(t, tc.wantCode, meshkiterrors.GetCode(err))
			}
			if tc.wantErr != nil {
				utils.AssertMeshkitErrorsEqual(t, err, tc.wantErr)
				if tc.format == "sarif" {
					assert.Contains(t, err.Error(), "'table', 'json', or 'yaml'")
				}
			}
		})
	}

	t.Run("missing file flag", func(t *testing.T) {
		_, err := runAnalyzeCmd(t, "", "table")
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, errAnalyzeFileNotProvided())
		assert.Contains(t, err.Error(), "mesheryctl design analyze")
		assert.NotContains(t, err.Error(), "design import")
	})

	t.Run("unexpected positional argument", func(t *testing.T) {
		args := []string{"extra"}
		err := analyzeDesignCmd.Args(analyzeDesignCmd, args)
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s): %q\n\nUsage: mesheryctl design analyze -f [file] [-o table|json|yaml]", args)))
	})
}

type failingWriter struct {
	err error
}

func (w failingWriter) Write(_ []byte) (int, error) {
	return 0, w.err
}

func TestRenderAnalysisReportWrapsTableWriteError(t *testing.T) {
	writeErr := errors.New("broken pipe")
	err := renderAnalysisReport(failingWriter{err: writeErr}, "table", security.Report{})
	require.Error(t, err)
	utils.AssertMeshkitErrorsEqual(t, err, utils.ErrTableRender(writeErr))
}

func TestExitCodeForAnalyzeError(t *testing.T) {
	assert.Equal(t, 0, exitCodeForAnalyzeError(nil))
	assert.Equal(t, 2, exitCodeForAnalyzeError(ErrDesignAnalysisFindings(1)))
	assert.Equal(t, 1, exitCodeForAnalyzeError(ErrInvalidDesignFile(errors.New("bad"))))
	assert.Equal(t, 1, exitCodeForAnalyzeError(errors.New("plain error")))
}

func TestDesignCmdExecuteAnalyzeJSON(t *testing.T) {
	if os.Getenv("MESHERYCTL_ANALYZE_SUBPROCESS") == "1" {
		DesignCmd.SetArgs([]string{"analyze", "-f", os.Getenv("MESHERYCTL_ANALYZE_FILE"), "-o", "json"})
		if err := DesignCmd.Execute(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}

	t.Run("clean design exits 0", func(t *testing.T) {
		path := writeTempDesign(t, "clean.yaml", cleanDesignYAML)
		cmd := exec.Command(os.Args[0], "-test.run=^TestDesignCmdExecuteAnalyzeJSON$")
		cmd.Env = append(os.Environ(),
			"MESHERYCTL_ANALYZE_SUBPROCESS=1",
			"MESHERYCTL_ANALYZE_FILE="+path,
		)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr

		require.NoError(t, cmd.Run(), "stderr: %s", stderr.String())

		var report security.Report
		require.NoError(t, json.Unmarshal(stdout.Bytes(), &report))
		assert.Equal(t, "least-privilege", report.DesignName)
		assert.Empty(t, report.Findings)
	})

	t.Run("findings exit 2", func(t *testing.T) {
		path := writeTempDesign(t, "wildcard.yaml", wildcardDesignYAML)
		cmd := exec.Command(os.Args[0], "-test.run=^TestDesignCmdExecuteAnalyzeJSON$")
		cmd.Env = append(os.Environ(),
			"MESHERYCTL_ANALYZE_SUBPROCESS=1",
			"MESHERYCTL_ANALYZE_FILE="+path,
		)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr

		err := cmd.Run()
		require.Error(t, err)
		var exitErr *exec.ExitError
		require.ErrorAs(t, err, &exitErr)
		assert.Equal(t, 2, exitErr.ExitCode())
		assert.Contains(t, stderr.String(), ErrDesignAnalysisFindingsCode)

		var report security.Report
		require.NoError(t, json.Unmarshal(stdout.Bytes(), &report))
		assert.Equal(t, "wildcard-rbac-demo", report.DesignName)
		require.Len(t, report.Findings, 1)
		assert.Equal(t, security.RuleRBACWildcard, report.Findings[0].RuleID)
	})

	t.Run("invalid design exits 1", func(t *testing.T) {
		path := writeTempDesign(t, "empty.yaml", "")
		cmd := exec.Command(os.Args[0], "-test.run=^TestDesignCmdExecuteAnalyzeJSON$")
		cmd.Env = append(os.Environ(),
			"MESHERYCTL_ANALYZE_SUBPROCESS=1",
			"MESHERYCTL_ANALYZE_FILE="+path,
		)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr

		err := cmd.Run()
		require.Error(t, err)
		var exitErr *exec.ExitError
		require.ErrorAs(t, err, &exitErr)
		assert.Equal(t, 1, exitErr.ExitCode())
		assert.Contains(t, stderr.String(), ErrInvalidDesignFileCode)
	})
}
