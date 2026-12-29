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
	"os"
	"path/filepath"
	"testing"

	"github.com/ghodss/yaml"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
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
		analyzeDesignCmd.SetOut(nil)
		analyzeDesignCmd.SetErr(nil)
	})
	designAnalyzeFlagsProvided = cmdDesignAnalyzeFlags{
		File:         filePath,
		OutputFormat: format,
	}

	var buf bytes.Buffer
	analyzeDesignCmd.SetOut(&buf)
	analyzeDesignCmd.SetErr(&buf)
	if err := analyzeDesignCmd.PreRunE(analyzeDesignCmd, nil); err != nil {
		return buf.String(), err
	}
	err := analyzeDesignCmd.RunE(analyzeDesignCmd, nil)
	return buf.String(), err
}

func TestDesignAnalyzeWildcardFindings(t *testing.T) {
	path := writeTempDesign(t, "wildcard.yaml", wildcardDesignYAML)

	t.Run("table format", func(t *testing.T) {
		out, err := runAnalyzeCmd(t, path, "table")
		require.Error(t, err)
		assert.Equal(t, ErrDesignAnalysisFindingsCode, meshkiterrors.GetCode(err))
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
		assert.Equal(t, ErrDesignAnalysisFindingsCode, meshkiterrors.GetCode(err))
		var report security.Report
		require.NoError(t, json.Unmarshal([]byte(out), &report))
		assert.Equal(t, "wildcard-rbac-demo", report.DesignName)
		require.Len(t, report.Findings, 1)
		assert.Equal(t, security.RuleRBACWildcard, report.Findings[0].RuleID)
		assert.Equal(t, security.SeverityCritical, report.Findings[0].Severity)
	})

	t.Run("yaml format", func(t *testing.T) {
		out, err := runAnalyzeCmd(t, path, "yaml")
		require.Error(t, err)
		assert.Equal(t, ErrDesignAnalysisFindingsCode, meshkiterrors.GetCode(err))
		var report security.Report
		require.NoError(t, yaml.Unmarshal([]byte(out), &report))
		assert.Equal(t, "wildcard-rbac-demo", report.DesignName)
		require.Len(t, report.Findings, 1)
		assert.Equal(t, security.RuleRBACWildcard, report.Findings[0].RuleID)
	})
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
	}{
		{
			name:     "empty file",
			content:  "",
			format:   "table",
			wantCode: ErrInvalidDesignFileCode,
		},
		{
			name:     "whitespace-only file",
			content:  "   \n\t\n",
			format:   "table",
			wantCode: ErrInvalidDesignFileCode,
		},
		{
			name:     "invalid yaml",
			content:  "components: [unterminated",
			format:   "table",
			wantCode: ErrParseDesignFileCode,
		},
		{
			name:     "zero components",
			content:  "name: empty\nschemaVersion: designs.meshery.io/v1beta3\ncomponents: []\n",
			format:   "table",
			wantCode: ErrInvalidDesignFileCode,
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
			format:   "table",
			wantCode: ErrInvalidDesignFileCode,
		},
		{
			name:     "unsupported output format",
			content:  cleanDesignYAML,
			format:   "sarif",
			wantCode: display.ErrUnsupportedFormatCode,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTempDesign(t, "input.yaml", tc.content)
			_, err := runAnalyzeCmd(t, path, tc.format)
			require.Error(t, err)
			assert.Equal(t, tc.wantCode, meshkiterrors.GetCode(err))
		})
	}

	t.Run("missing file flag", func(t *testing.T) {
		_, err := runAnalyzeCmd(t, "", "table")
		require.Error(t, err)
		assert.Equal(t, ErrDesignFileNotProvidedCode, meshkiterrors.GetCode(err))
	})

	t.Run("unexpected positional argument", func(t *testing.T) {
		err := analyzeDesignCmd.Args(analyzeDesignCmd, []string{"extra"})
		require.Error(t, err)
	})
}

func TestDesignCmdExecuteAnalyzeJSON(t *testing.T) {
	path := writeTempDesign(t, "wildcard.yaml", wildcardDesignYAML)
	prev := designAnalyzeFlagsProvided
	prevSilence := analyzeDesignCmd.SilenceUsage
	t.Cleanup(func() {
		designAnalyzeFlagsProvided = prev
		analyzeDesignCmd.SilenceUsage = prevSilence
		DesignCmd.SetArgs(nil)
		DesignCmd.SetOut(nil)
		DesignCmd.SetErr(nil)
	})

	var stdout, stderr bytes.Buffer
	DesignCmd.SetOut(&stdout)
	DesignCmd.SetErr(&stderr)
	DesignCmd.SetArgs([]string{"analyze", "-f", path, "-o", "json"})

	err := DesignCmd.Execute()
	require.Error(t, err)
	assert.Equal(t, ErrDesignAnalysisFindingsCode, meshkiterrors.GetCode(err))

	var report security.Report
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &report))
	assert.Equal(t, "wildcard-rbac-demo", report.DesignName)
	require.Len(t, report.Findings, 1)
	assert.Equal(t, security.RuleRBACWildcard, report.Findings[0].RuleID)
}
