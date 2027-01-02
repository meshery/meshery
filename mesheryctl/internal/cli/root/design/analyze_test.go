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
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/ghodss/yaml"
	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	patternutils "github.com/meshery/meshery/server/models/pattern/utils"
	"github.com/meshery/meshery/server/policies/security"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/spf13/viper"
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

const unevaluatedNetworkDesignYAML = `id: 11111111-1111-4111-8111-111111111111
name: net-rel-only
schemaVersion: designs.meshery.io/v1beta3
version: 0.0.1
components:
  - id: 00000000-0000-4000-8000-000000000121
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: web-ing
    component:
      kind: Ingress
      version: networking.k8s.io/v1
    metadata: {}
    configuration:
      metadata:
        name: web-ing
        namespace: prod
      spec: {}
  - id: 00000000-0000-4000-8000-000000000122
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: web-svc
    component:
      kind: Service
      version: v1
    metadata: {}
    configuration:
      metadata:
        name: web-svc
        namespace: prod
      spec:
        type: ClusterIP
        selector:
          app: web
        ports:
          - port: 80
            targetPort: 8080
            protocol: TCP
  - id: 00000000-0000-4000-8000-000000000123
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: web
    component:
      kind: Deployment
      version: apps/v1
    metadata: {}
    configuration:
      metadata:
        name: web
        namespace: prod
      spec:
        selector:
          matchLabels:
            app: web
        template:
          metadata:
            labels:
              app: web
          spec:
            containers:
              - name: web
                ports:
                  - containerPort: 8080
                    protocol: TCP
relationships: []
`

func setupAnalyzeEvalServer(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	authPath := filepath.Join(dir, "auth.json")
	require.NoError(t, os.WriteFile(authPath, []byte(`{"token":"test-token"}`), 0o600))
	cfgPath := filepath.Join(dir, "meshconfig.yaml")
	cfg := fmt.Sprintf(`contexts:
  local:
    endpoint: %s
    token: default
    platform: docker
current-context: local
tokens:
  - name: default
    location: %s
`, srv.URL, authPath)
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfg), 0o600))

	prevCfg := utils.CfgFile
	prevDefault := utils.DefaultConfigPath
	prevToken := utils.TokenFlag
	utils.TokenFlag = authPath
	t.Cleanup(func() {
		viper.Reset()
		utils.CfgFile = prevCfg
		utils.DefaultConfigPath = prevDefault
		utils.TokenFlag = prevToken
	})
	utils.SetupCustomContextEnv(t, cfgPath)
}

const missingComponentIDsDesignYAML = `name: missing-id-roles
schemaVersion: designs.meshery.io/v1beta3
version: 0.0.1
components:
  - schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: role-a
    component:
      kind: Role
      version: rbac.authorization.k8s.io/v1
    metadata: {}
    configuration:
      metadata:
        name: role-a
        namespace: prod
      rules:
        - apiGroups: [""]
          resources: ["secrets"]
          verbs: ["*"]
  - schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: role-b
    component:
      kind: Role
      version: rbac.authorization.k8s.io/v1
    metadata: {}
    configuration:
      metadata:
        name: role-b
        namespace: prod
      rules:
        - apiGroups: [""]
          resources: ["configmaps"]
          verbs: ["*"]
relationships: []
`

func TestFindingDedupKey_ZeroTargetIDFallsBackToPath(t *testing.T) {
	roleA := security.Finding{RuleID: security.RuleRBACWildcard, TargetID: uuid.Nil.String(), Path: []string{"Role/role-a"}}
	roleB := security.Finding{RuleID: security.RuleRBACWildcard, TargetID: uuid.Nil.String(), Path: []string{"Role/role-b"}}
	assert.NotEqual(t, findingDedupKey(roleA), findingDedupKey(roleB))
	assert.Equal(t, findingDedupKey(roleA), findingDedupKey(security.Finding{
		RuleID: security.RuleRBACWildcard, Path: []string{"Role/role-a"},
	}))
}

func TestDesignAnalyzeEvaluate(t *testing.T) {
	t.Run("detects finding introduced by evaluation without modifying file", func(t *testing.T) {
		var calls atomic.Int32
		setupAnalyzeEvalServer(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, "/api/registry/relationships/evaluate", r.URL.Path)

			var req pattern.EvaluationRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			require.Len(t, req.Design.Components, 3)

			// Simulate relationship evaluation patching Ingress.spec.rules.
			req.Design.Components[0].Configuration["spec"] = map[string]interface{}{
				"rules": []interface{}{
					map[string]interface{}{
						"http": map[string]interface{}{
							"paths": []interface{}{
								map[string]interface{}{
									"backend": map[string]interface{}{
										"service": map[string]interface{}{
											"name": "web-svc",
											"port": map[string]interface{}{"number": 80},
										},
									},
								},
							},
						},
					},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			require.NoError(t, json.NewEncoder(w).Encode(pattern.EvaluationResponse{Design: req.Design}))
		})

		path := writeTempDesign(t, "net-rel-only.yaml", unevaluatedNetworkDesignYAML)

		// Offline analyze reports clean.
		var offlineBuf bytes.Buffer
		require.NoError(t, executeAnalyzeWithOptions(&offlineBuf, path, "table", false))
		assert.Contains(t, offlineBuf.String(), "No security findings.")
		assert.Zero(t, calls.Load())

		// --evaluate catches SEC-NET-001 and renders a valid JSON report.
		var evalBuf bytes.Buffer
		err := executeAnalyzeWithOptions(&evalBuf, path, "json", true)
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrDesignAnalysisFindings(1))
		assert.Equal(t, int32(1), calls.Load())

		var report security.Report
		require.NoError(t, json.Unmarshal(evalBuf.Bytes(), &report), "report must be valid JSON: %q", evalBuf.String())
		require.Len(t, report.Findings, 1)
		assert.Equal(t, security.RuleNetUnrestrictedIngress, report.Findings[0].RuleID)
		assert.Equal(t, []string{"Ingress/web-ing", "Service/web-svc", "Deployment/web"}, report.Findings[0].Path)

		// Original file on disk must remain byte-for-byte untouched.
		afterBytes, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, unevaluatedNetworkDesignYAML, string(afterBytes))
	})

	t.Run("clean evaluated design returns nil", func(t *testing.T) {
		setupAnalyzeEvalServer(t, func(w http.ResponseWriter, r *http.Request) {
			var req pattern.EvaluationRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			w.Header().Set("Content-Type", "application/json")
			require.NoError(t, json.NewEncoder(w).Encode(pattern.EvaluationResponse{Design: req.Design}))
		})

		path := writeTempDesign(t, "clean.yaml", cleanDesignYAML)
		var buf bytes.Buffer
		require.NoError(t, executeAnalyzeWithOptions(&buf, path, "table", true))
		assert.Contains(t, buf.String(), "No security findings.")
	})

	t.Run("server error returns exit code 1 error", func(t *testing.T) {
		setupAnalyzeEvalServer(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"message":"boom"}`)
		})

		path := writeTempDesign(t, "clean.yaml", cleanDesignYAML)
		var buf bytes.Buffer
		err := executeAnalyzeWithOptions(&buf, path, "table", true)
		require.Error(t, err)
		assert.Equal(t, utils.ErrMesheryServerInternalErrorCode, meshkiterrors.GetCode(err))
		assert.Equal(t, analyzeExitError, exitCodeForAnalyzeError(err))
	})

	t.Run("invalid local design fails before calling server", func(t *testing.T) {
		var calls atomic.Int32
		setupAnalyzeEvalServer(t, func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusOK)
		})

		path := writeTempDesign(t, "empty.yaml", "")
		var buf bytes.Buffer
		err := executeAnalyzeWithOptions(&buf, path, "table", true)
		require.Error(t, err)
		assert.Equal(t, ErrInvalidDesignFileCode, meshkiterrors.GetCode(err))
		assert.Zero(t, calls.Load())
	})

	t.Run("missing config returns actionable error", func(t *testing.T) {
		prevCfg := utils.CfgFile
		prevDefault := utils.DefaultConfigPath
		prevToken := utils.TokenFlag
		viper.Reset()
		t.Cleanup(func() {
			viper.Reset()
			utils.CfgFile = prevCfg
			utils.DefaultConfigPath = prevDefault
			utils.TokenFlag = prevToken
		})

		path := writeTempDesign(t, "clean.yaml", cleanDesignYAML)
		var buf bytes.Buffer
		err := executeAnalyzeWithOptions(&buf, path, "table", true)
		require.Error(t, err)
		assert.Equal(t, utils.ErrLoadConfigCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "design analyze --evaluate")
		assert.Contains(t, err.Error(), "mesheryctl system context create")
		assert.Empty(t, buf.String())
	})

	t.Run("round-trip bridge preserves analyze input", func(t *testing.T) {
		pf, err := parsePatternForDeploy(unevaluatedNetworkDesignYAML)
		require.NoError(t, err)
		v1, err := patternutils.PatternV1beta3ToV1beta1(pf)
		require.NoError(t, err)
		v3, err := patternutils.PatternV1beta1ToV1beta3(v1)
		require.NoError(t, err)
		require.Len(t, v3.Components, 3)
	})

	t.Run("preserves offline finding lost by duixv cleanup during evaluation", func(t *testing.T) {
		const duixvLossYAML = `name: duixv-deploy-loss
schemaVersion: designs.meshery.io/v1beta1
components:
  - id: 00000000-0000-4000-8000-000000000301
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: pub-svc
    component:
      kind: Service
      version: v1
    metadata: {}
    configuration:
      metadata:
        name: pub-svc
        namespace: prod
      spec:
        type: LoadBalancer
        selector:
          app: web
        ports:
          - port: 80
            targetPort: 9090
            protocol: TCP
  - id: 00000000-0000-4000-8000-000000000303
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: web
    component:
      kind: Deployment
      version: apps/v1
    metadata: {}
    configuration:
      metadata:
        name: web
        namespace: prod
      spec:
        selector:
          matchLabels:
            app: web
        template:
          spec:
            containers:
              - name: web
                ports:
                  - containerPort: 8080
                    protocol: TCP
relationships: []
`
		setupAnalyzeEvalServer(t, func(w http.ResponseWriter, r *http.Request) {
			var req pattern.EvaluationRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			require.Len(t, req.Design.Components, 2)

			// Simulate edge-non-binding-network-duixv.json reverse-cleanup on port mismatch:
			// remove Deployment.spec.selector.matchLabels and containers[0].ports[0].protocol.
			depSpec := req.Design.Components[1].Configuration["spec"].(map[string]interface{})
			depSpec["selector"] = map[string]interface{}{}
			w.Header().Set("Content-Type", "application/json")
			require.NoError(t, json.NewEncoder(w).Encode(pattern.EvaluationResponse{Design: req.Design}))
		})

		path := writeTempDesign(t, "duixv-loss.yaml", duixvLossYAML)

		var evalBuf bytes.Buffer
		err := executeAnalyzeWithOptions(&evalBuf, path, "json", true)
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrDesignAnalysisFindings(1))

		var report security.Report
		require.NoError(t, json.Unmarshal(evalBuf.Bytes(), &report))
		require.Len(t, report.Findings, 1)
		assert.Equal(t, security.RuleNetUnrestrictedIngress, report.Findings[0].RuleID)
		assert.Equal(t, []string{"Service/pub-svc", "Deployment/web"}, report.Findings[0].Path)

		afterBytes, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, duixvLossYAML, string(afterBytes))
	})

	t.Run("deduplicates findings reported by both original and evaluated designs", func(t *testing.T) {
		orig := security.Report{
			DesignID:   "d-1",
			DesignName: "demo",
			Findings: []security.Finding{
				{
					RuleID:       security.RuleNetUnrestrictedIngress,
					Severity:     security.SeverityHigh,
					Scope:        "namespace:prod",
					ComponentIDs: []string{"svc-1", "dep-1"},
					Path:         []string{"Service/web-svc", "Deployment/web"},
					BlastRadius:  1,
					TargetID:     "dep-1",
				},
				{
					RuleID:       security.RuleRBACWildcard,
					Severity:     security.SeverityCritical,
					Scope:        "cluster",
					ComponentIDs: []string{"role-1"},
					Path:         []string{"ClusterRole/admin"},
					BlastRadius:  1,
					TargetID:     "role-1",
				},
				{
					RuleID:       security.RuleSecretShared,
					Severity:     security.SeverityHigh,
					Scope:        "namespace:prod",
					ComponentIDs: []string{"sec-1", "a", "b"},
					Path:         []string{"Secret/db", "Deployment/a", "Deployment/b"},
					BlastRadius:  2,
					TargetID:     "sec-1",
				},
			},
		}
		eval := security.Report{
			DesignID:   "d-1",
			DesignName: "demo",
			Findings: []security.Finding{
				// Richer witness path for the same exposed Deployment: should replace shorter offline path.
				{
					RuleID:       security.RuleNetUnrestrictedIngress,
					Severity:     security.SeverityHigh,
					Scope:        "namespace:prod",
					ComponentIDs: []string{"dep-1", "ing-1", "svc-1"},
					Path:         []string{"Ingress/web-ing", "Service/web-svc", "Deployment/web"},
					BlastRadius:  1,
					TargetID:     "dep-1",
				},
				// Identical RBAC finding: must not be duplicated.
				{
					RuleID:       security.RuleRBACWildcard,
					Severity:     security.SeverityCritical,
					Scope:        "cluster",
					ComponentIDs: []string{"role-1"},
					Path:         []string{"ClusterRole/admin"},
					BlastRadius:  1,
					TargetID:     "role-1",
				},
			},
		}

		got := mergeAnalysisReports(orig, eval)
		assert.Equal(t, "d-1", got.DesignID)
		assert.Equal(t, "demo", got.DesignName)
		require.Len(t, got.Findings, 3)

		// Critical RBAC finding sorted first, deduplicated.
		assert.Equal(t, security.RuleRBACWildcard, got.Findings[0].RuleID)
		// Richer evaluated network path kept over shorter offline path.
		assert.Equal(t, security.RuleNetUnrestrictedIngress, got.Findings[1].RuleID)
		assert.Equal(t, []string{"Ingress/web-ing", "Service/web-svc", "Deployment/web"}, got.Findings[1].Path)
		// Offline-only secret finding preserved.
		assert.Equal(t, security.RuleSecretShared, got.Findings[2].RuleID)
	})

	t.Run("security producers keep same-named components with different IDs distinct through evaluation", func(t *testing.T) {
		const sameNamedDesignYAML = `name: same-named-web
schemaVersion: designs.meshery.io/v1beta3
version: 0.0.1
components:
  - id: 00000000-0000-4000-8000-000000000401
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: web-svc
    component:
      kind: Service
      version: v1
    metadata: {}
    configuration:
      metadata:
        name: web-svc
        namespace: prod
      spec:
        type: LoadBalancer
        selector:
          app: web
        ports:
          - port: 80
            targetPort: 8080
            protocol: TCP
  - id: 00000000-0000-4000-8000-000000000402
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: web
    component:
      kind: Deployment
      version: apps/v1
    metadata: {}
    configuration:
      metadata:
        name: web
        namespace: prod
      spec:
        template:
          metadata:
            labels:
              app: web
          spec:
            containers:
              - name: web-a
                ports:
                  - containerPort: 8080
                    protocol: TCP
  - id: 00000000-0000-4000-8000-000000000403
    schemaVersion: components.meshery.io/v1beta1
    version: v1.0.0
    displayName: web
    component:
      kind: Deployment
      version: apps/v1
    metadata: {}
    configuration:
      metadata:
        name: web
        namespace: prod
      spec:
        template:
          metadata:
            labels:
              app: web
          spec:
            containers:
              - name: web-b
                ports:
                  - containerPort: 8080
                    protocol: TCP
relationships: []
`
		setupAnalyzeEvalServer(t, func(w http.ResponseWriter, r *http.Request) {
			var req pattern.EvaluationRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			w.Header().Set("Content-Type", "application/json")
			require.NoError(t, json.NewEncoder(w).Encode(pattern.EvaluationResponse{Design: req.Design}))
		})

		path := writeTempDesign(t, "same-named.yaml", sameNamedDesignYAML)
		var evalBuf bytes.Buffer
		err := executeAnalyzeWithOptions(&evalBuf, path, "json", true)
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrDesignAnalysisFindings(2))

		var report security.Report
		require.NoError(t, json.Unmarshal(evalBuf.Bytes(), &report))
		require.Len(t, report.Findings, 2, "same-named targets with different UUIDs must not be merged")
		assert.Equal(t, report.Findings[0].Path, report.Findings[1].Path)
		assert.NotEqual(t, report.Findings[0].ComponentIDs, report.Findings[1].ComponentIDs)
	})

	t.Run("same-named components with different target IDs stay distinct", func(t *testing.T) {
		orig := security.Report{
			Findings: []security.Finding{
				{
					RuleID:       security.RuleNetUnrestrictedIngress,
					Severity:     security.SeverityHigh,
					Scope:        "namespace:prod",
					ComponentIDs: []string{"svc-1", "dep-1"},
					Path:         []string{"Service/web-svc", "Deployment/web"},
					BlastRadius:  1,
					TargetID:     "dep-1",
				},
				{
					RuleID:       security.RuleNetUnrestrictedIngress,
					Severity:     security.SeverityHigh,
					Scope:        "namespace:prod",
					ComponentIDs: []string{"svc-1", "dep-2"},
					Path:         []string{"Service/web-svc", "Deployment/web"},
					BlastRadius:  1,
					TargetID:     "dep-2",
				},
			},
		}

		got := mergeAnalysisReports(orig, security.Report{})
		require.Len(t, got.Findings, 2)
		targets := []string{got.Findings[0].TargetID, got.Findings[1].TargetID}
		assert.ElementsMatch(t, []string{"dep-1", "dep-2"}, targets)
	})

	t.Run("scope change during evaluation deduplicates the same target", func(t *testing.T) {
		orig := security.Report{
			Findings: []security.Finding{
				{
					RuleID:       security.RuleNetUnrestrictedIngress,
					Severity:     security.SeverityHigh,
					Scope:        "namespace:default",
					ComponentIDs: []string{"svc-1", "dep-1"},
					Path:         []string{"Service/web-svc", "Deployment/web"},
					BlastRadius:  1,
					TargetID:     "dep-1",
				},
			},
		}
		eval := security.Report{
			Findings: []security.Finding{
				{
					RuleID:       security.RuleNetUnrestrictedIngress,
					Severity:     security.SeverityHigh,
					Scope:        "namespace:prod",
					ComponentIDs: []string{"dep-1", "ing-1", "svc-1"},
					Path:         []string{"Service/web-svc", "Deployment/web"},
					BlastRadius:  1,
					TargetID:     "dep-1",
				},
			},
		}

		got := mergeAnalysisReports(orig, eval)
		require.Len(t, got.Findings, 1)
		assert.Equal(t, "namespace:prod", got.Findings[0].Scope)
	})

	t.Run("components without IDs stay distinct through evaluation", func(t *testing.T) {
		setupAnalyzeEvalServer(t, func(w http.ResponseWriter, r *http.Request) {
			var req pattern.EvaluationRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			require.Len(t, req.Design.Components, 2)
			w.Header().Set("Content-Type", "application/json")
			require.NoError(t, json.NewEncoder(w).Encode(pattern.EvaluationResponse{Design: req.Design}))
		})

		path := writeTempDesign(t, "missing-ids.yaml", missingComponentIDsDesignYAML)
		var evalBuf bytes.Buffer
		err := executeAnalyzeWithOptions(&evalBuf, path, "json", true)
		require.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrDesignAnalysisFindings(2))

		var report security.Report
		require.NoError(t, json.Unmarshal(evalBuf.Bytes(), &report))
		require.Len(t, report.Findings, 2)
		assert.ElementsMatch(t, []string{"Role/role-a", "Role/role-b"}, []string{
			report.Findings[0].Path[0],
			report.Findings[1].Path[0],
		})
	})

	t.Run("offline output for components without IDs is unchanged", func(t *testing.T) {
		path := writeTempDesign(t, "missing-ids.yaml", missingComponentIDsDesignYAML)

		var first, second bytes.Buffer
		require.Error(t, executeAnalyzeWithOptions(&first, path, "json", false))
		require.Error(t, executeAnalyzeWithOptions(&second, path, "json", false))
		assert.Equal(t, first.String(), second.String(), "offline report must be deterministic")

		var report security.Report
		require.NoError(t, json.Unmarshal(first.Bytes(), &report))
		require.Len(t, report.Findings, 2)
		for _, f := range report.Findings {
			assert.Equal(t, []string{"00000000-0000-0000-0000-000000000000"}, f.ComponentIDs,
				"offline analysis must not invent component IDs")
		}
	})
}
