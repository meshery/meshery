package design

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/component"
	"github.com/meshery/schemas/models/v1beta1/pattern"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// TestSaveEvaluatedDesignKeepsAdditionalProperties ensures the YAML output keeps the
// open-ended keys schema types hold in AdditionalProperties (yaml:"-"), so it carries
// the same data as the JSON output.
func TestSaveEvaluatedDesignKeepsAdditionalProperties(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	design := pattern.PatternFile{
		Name: "eval-test",
		Metadata: &pattern.PatternFile_Metadata{
			AdditionalProperties: map[string]interface{}{"designKey": "kept"},
		},
		Components: []*component.ComponentDefinition{{
			DisplayName: "redis",
			Metadata: component.ComponentDefinition_Metadata{
				AdditionalProperties: map[string]interface{}{
					"whiteboardData": map[string]interface{}{"style": map[string]interface{}{"z-index": 1000}},
					"dependsOn":      []interface{}{"default"},
				},
			},
			Styles: &core.ComponentStyles{
				AdditionalProperties: map[string]interface{}{"x": 8.5, "y": 7.5, "label": "a\u0085b\u007fc\u0080d"},
			},
		}},
	}

	dir := t.TempDir()
	jsonFile := filepath.Join(dir, "out.json")
	if err := saveEvaluatedDesign(design, jsonFile, "json"); err != nil {
		t.Fatalf("json: %v", err)
	}
	want := decodeGeneric(t, jsonFile, json.Unmarshal)

	for _, format := range []string{"yaml", ""} {
		out := filepath.Join(dir, "out-"+format+".yaml")
		if err := saveEvaluatedDesign(design, out, format); err != nil {
			t.Fatalf("format %q: %v", format, err)
		}
		got := decodeGeneric(t, out, yaml.Unmarshal)
		comp := got["components"].([]interface{})[0].(map[string]interface{})
		for _, k := range []string{"whiteboardData", "dependsOn"} {
			if _, ok := comp["metadata"].(map[string]interface{})[k]; !ok {
				t.Errorf("format %q: metadata.%s missing", format, k)
			}
		}
		for _, k := range []string{"x", "y"} {
			if _, ok := comp["styles"].(map[string]interface{})[k]; !ok {
				t.Errorf("format %q: styles.%s missing", format, k)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("format %q: yaml output differs from json output\nyaml: %v\njson: %v", format, got, want)
		}
	}
}

// TestPrintDeleteActionsShowWhatWasRemoved checks that the removed component or
// relationship is named in the summary. The server sends value.component and
// value.relationship as objects (policies.PolicyAction.toPatternAction), and only
// "id" when the item can no longer be found in the design.
func TestPrintDeleteActionsShowWhatWasRemoved(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	tests := []struct {
		name  string
		print func(pattern.Action)
		value string
		want  string
	}{
		{
			name:  "component with kind and name",
			print: printDeleteComponentAction,
			value: `{"id":"7c2d4e11-2b3a-4c5d-8e9f-a0b1c2d3e4f5","component":{"id":"7c2d4e11-2b3a-4c5d-8e9f-a0b1c2d3e4f5","displayName":"nginx-container","component":{"kind":"Container","version":"core/v1"}}}`,
			want:  "  - Container \"nginx-container\" (id: 7c2d4e11-2b3a-4c5d-8e9f-a0b1c2d3e4f5)\n",
		},
		{
			name:  "component with kind and no name",
			print: printDeleteComponentAction,
			value: `{"id":"7c2d4e11-2b3a-4c5d-8e9f-a0b1c2d3e4f5","component":{"component":{"kind":"Container"}}}`,
			want:  "  - Container (id: 7c2d4e11-2b3a-4c5d-8e9f-a0b1c2d3e4f5)\n",
		},
		{
			name:  "component not found in design",
			print: printDeleteComponentAction,
			value: `{"id":"7c2d4e11-2b3a-4c5d-8e9f-a0b1c2d3e4f5"}`,
			want:  "  - component (id: 7c2d4e11-2b3a-4c5d-8e9f-a0b1c2d3e4f5)\n",
		},
		{
			name:  "relationship with kind, subType and selectors",
			print: printDeleteRelationshipAction,
			value: `{"id":"5b1a5c56-1111-4a2b-9c3d-222233334444","relationship":{"id":"5b1a5c56-1111-4a2b-9c3d-222233334444","kind":"hierarchical","type":"parent","subType":"alias","selectors":[{"allow":{"from":[{"kind":"Container"}],"to":[{"kind":"Deployment"}]}}]}}`,
			want:  "  - hierarchical-alias relationship from Container to Deployment (id: 5b1a5c56-1111-4a2b-9c3d-222233334444)\n",
		},
		{
			name:  "relationship with kind and no subType",
			print: printDeleteRelationshipAction,
			value: `{"id":"5b1a5c56-1111-4a2b-9c3d-222233334444","relationship":{"kind":"edge","selectors":[{"allow":{"from":[{"kind":"Service"}],"to":[{"kind":"Deployment"}]}}]}}`,
			want:  "  - edge relationship from Service to Deployment (id: 5b1a5c56-1111-4a2b-9c3d-222233334444)\n",
		},
		{
			name:  "relationship without details",
			print: printDeleteRelationshipAction,
			value: `{"id":"5b1a5c56-1111-4a2b-9c3d-222233334444"}`,
			want:  "  - relationship (id: 5b1a5c56-1111-4a2b-9c3d-222233334444)\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var value map[string]interface{}
			if err := json.Unmarshal([]byte(tt.value), &value); err != nil {
				t.Fatal(err)
			}
			got := captureStdout(t, func() { tt.print(pattern.Action{Value: value}) })
			if got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestPrintAddActionsLeaveOutMissingFields(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	tests := []struct {
		name  string
		print func(pattern.Action)
		value string
		want  string
	}{
		{
			name:  "component with kind and name",
			print: printAddComponentAction,
			value: `{"id":"7c2d4e11-2b3a-4c5d-8e9f-a0b1c2d3e4f5","item":{"displayName":"nginx-container","component":{"kind":"Container"}}}`,
			want:  "  + Container \"nginx-container\"\n",
		},
		{
			name:  "component with kind and no name",
			print: printAddComponentAction,
			value: `{"id":"7c2d4e11-2b3a-4c5d-8e9f-a0b1c2d3e4f5","item":{"component":{"kind":"Container"}}}`,
			want:  "  + Container\n",
		},
		{
			name:  "component without details",
			print: printAddComponentAction,
			value: `{"id":"7c2d4e11-2b3a-4c5d-8e9f-a0b1c2d3e4f5"}`,
			want:  "  + component (id: 7c2d4e11-2b3a-4c5d-8e9f-a0b1c2d3e4f5)\n",
		},
		{
			name:  "relationship with kind and subType",
			print: printAddRelationshipAction,
			value: `{"item":{"kind":"hierarchical","subType":"alias","selectors":[{"allow":{"from":[{"kind":"Container"}],"to":[{"kind":"Deployment"}]}}]}}`,
			want:  "  + hierarchical-alias relationship from Container to Deployment\n",
		},
		{
			name:  "relationship with kind and no subType",
			print: printAddRelationshipAction,
			value: `{"item":{"kind":"edge","selectors":[{"allow":{"from":[{"kind":"Service"}],"to":[{"kind":"Deployment"}]}}]}}`,
			want:  "  + edge relationship from Service to Deployment\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var value map[string]interface{}
			if err := json.Unmarshal([]byte(tt.value), &value); err != nil {
				t.Fatal(err)
			}
			got := captureStdout(t, func() { tt.print(pattern.Action{Value: value}) })
			if got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

// TestPrintActionsOverviewShowsRemovedConfiguration ensures a setting the evaluation
// removed is listed with its component and path, not as an unknown action.
func TestPrintActionsOverviewShowsRemovedConfiguration(t *testing.T) {
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	const response = `{"actions":[{"op":"remove_component_configuration","value":{"id":"7c2d4e11-2b3a-4c5d-8e9f-a0b1c2d3e4f5","path":["configuration","spec","serviceAccountName"]}}]}`
	want := "Component Configurations Removed (1)\n" +
		"----------------------------------------\n" +
		"  - component 7c2d4e11-2b3a-4c5d-8e9f-a0b1c2d3e4f5: configuration.spec.serviceAccountName\n\n"

	var evalResponse pattern.EvaluationResponse
	if err := json.Unmarshal([]byte(response), &evalResponse); err != nil {
		t.Fatal(err)
	}
	got := captureStdout(t, func() { printActionsOverview(&evalResponse) })
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// TestEvaluateExplain verifies that --explain asks the server for the
// relationship reasons and prints them, and that nothing changes without it.
func TestEvaluateExplain(t *testing.T) {
	const reason = "not matched edge/binding/permission from Role/reader to RoleBinding/read-pods: they are not in the same namespace"
	const heading = "Relationship Reasons (1)\n" +
		"----------------------------------------\n" +
		"  " + reason + "\n\n"

	tests := []struct {
		name        string
		args        []string
		reasons     []string
		wantOptions any
		wantOutput  string
	}{
		{name: "without --explain", reasons: []string{reason}},
		{
			name:        "with --explain",
			args:        []string{"--explain"},
			reasons:     []string{reason},
			wantOptions: map[string]any{"enableTrace": true},
			wantOutput:  heading,
		},
		{
			name:        "with --explain and nothing to report",
			args:        []string{"--explain"},
			wantOptions: map[string]any{"enableTrace": true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			logs := utils.SetupMeshkitLoggerTesting(t, false)
			utils.TokenFlag = utils.GetToken(t)

			var sent map[string]any
			response, err := json.Marshal(pattern.EvaluationResponse{Trace: pattern.Trace{PolicyActions: tt.reasons}})
			require.NoError(t, err)
			httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/registry/relationships/evaluate",
				func(req *http.Request) (*http.Response, error) {
					if err := json.NewDecoder(req.Body).Decode(&sent); err != nil {
						return nil, err
					}
					return httpmock.NewBytesResponse(http.StatusOK, response), nil
				})

			previous := *evaluateFlags
			t.Cleanup(func() { *evaluateFlags = previous })
			dir := t.TempDir()
			designFile := filepath.Join(dir, "design.yaml")
			require.NoError(t, os.WriteFile(designFile, sampleDesign(t), 0o600))
			args := append([]string{"-f", designFile, "-o", filepath.Join(dir, "evaluated.yaml")}, tt.args...)
			require.NoError(t, evaluateCmd.ParseFlags(args))

			got := captureStdout(t, func() { err = evaluateCmd.RunE(evaluateCmd, nil) })
			require.NoError(t, err)

			assert.Equal(t, tt.wantOptions, sent["options"])
			// The spinner writes to stdout too, so match the end of the output.
			if tt.wantOutput != "" {
				assert.True(t, strings.HasSuffix(got, tt.wantOutput), "got %q", got)
			} else {
				assert.NotContains(t, got, "Relationship Reasons")
			}
			nothing := "The server reported no removed or unmatched relationships."
			assert.Equal(t, len(tt.args) > 0 && len(tt.reasons) == 0, strings.Contains(logs.String(), nothing))
		})
	}
}

// captureStdout returns what fn writes to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = orig }()

	fn()

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// decodeGeneric reads a file into a generic map, normalised through JSON so YAML and
// JSON decodes compare equal (yaml.v3 yields int where encoding/json yields float64).
func decodeGeneric(t *testing.T, path string, unmarshal func([]byte, interface{}) error) map[string]interface{} {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v interface{}
	if err := unmarshal(raw, &v); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestReadDesignFromFileRejectsAFileWithNoDesign(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"empty":           "",
		"whitespace only": " \n\t\n",
		"comments only":   "# nothing here\n",
		"null":            "null\n",
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, strings.ReplaceAll(name, " ", "-")+".yaml")
			require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
			_, err := readDesignFromFile(path)
			require.Error(t, err)
			require.Equal(t, ErrInvalidDesignFileCode, meshkiterrors.GetCode(err))
			require.Contains(t, meshkiterrors.GetSDescription(err), "design file is empty")
		})
	}

	t.Run("a design with no components is still read", func(t *testing.T) {
		path := filepath.Join(dir, "blank.yaml")
		require.NoError(t, os.WriteFile(path, []byte("name: blank design\n"), 0o600))
		pf, err := readDesignFromFile(path)
		require.NoError(t, err)
		require.Equal(t, "blank design", pf.Name)
	})
}

func setupEvaluateEndpoint(t *testing.T, baseURL string) {
	t.Helper()
	origTransport := http.DefaultTransport
	httpmock.Deactivate()
	t.Cleanup(func() { http.DefaultTransport = origTransport })

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	cfg := fmt.Sprintf(`contexts:
  local:
    endpoint: %s
    token: default
    platform: docker
current-context: local
tokens:
- name: default
  location: auth.json
`, baseURL)
	require.NoError(t, os.WriteFile(configPath, []byte(cfg), 0o600))
	utils.SetupCustomContextEnv(t, configPath)
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = "Not Set" })
	_ = utils.SetupMeshkitLoggerTesting(t, false)
}

func TestEvaluateDesign_TimeoutOnStalledServer(t *testing.T) {
	require.Equal(t, 60*time.Second, defaultEvaluateTimeout, "default evaluation timeout should be 60s")
	const testTimeout = 120 * time.Millisecond

	t.Run("stalled before response headers", func(t *testing.T) {
		unblock := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-unblock:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(func() {
			close(unblock)
			server.Close()
		})

		setupEvaluateEndpoint(t, server.URL)

		start := time.Now()
		_, err := postEvaluationRequestWithContext(context.Background(), pattern.PatternFile{Name: "timeout-test"}, false, true, testTimeout)
		elapsed := time.Since(start)

		require.Error(t, err)
		require.Less(t, elapsed, 3*time.Second, "expected evaluation to time out promptly")
		require.Contains(t, strings.ToLower(err.Error()), "timed out")
	})

	t.Run("stalled while streaming response body", func(t *testing.T) {
		unblock := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"design":`))
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			select {
			case <-unblock:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(func() {
			close(unblock)
			server.Close()
		})

		setupEvaluateEndpoint(t, server.URL)

		start := time.Now()
		_, err := postEvaluationRequestWithContext(context.Background(), pattern.PatternFile{Name: "body-timeout-test"}, false, true, testTimeout)
		elapsed := time.Since(start)

		require.Error(t, err)
		require.Less(t, elapsed, 3*time.Second, "expected evaluation body read to time out promptly")
		require.Contains(t, strings.ToLower(err.Error()), "timed out")
	})

	t.Run("postEvaluationRequest without spinner (analyze --evaluate path) times out", func(t *testing.T) {
		unblock := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-unblock:
			case <-r.Context().Done():
			}
		}))
		t.Cleanup(func() {
			close(unblock)
			server.Close()
		})

		setupEvaluateEndpoint(t, server.URL)

		start := time.Now()
		_, err := postEvaluationRequestWithContext(context.Background(), pattern.PatternFile{Name: "analyze-timeout-test"}, false, false, testTimeout)
		elapsed := time.Since(start)

		require.Error(t, err)
		require.Less(t, elapsed, 3*time.Second, "expected postEvaluationRequest to time out promptly")
		require.Contains(t, strings.ToLower(err.Error()), "timed out")
	})
}
