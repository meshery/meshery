package model

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/stretchr/testify/require"
)

func TestImportModelSummary(t *testing.T) {
	// Match RootCmd.Execute, which suppresses Cobra usage on command errors.
	oldSilenceUsage := ModelCmd.SilenceUsage
	ModelCmd.SilenceUsage = true
	t.Cleanup(func() { ModelCmd.SilenceUsage = oldSilenceUsage })
	const model = `{"Model":"demo","Version":"2.3.4"}`
	const component = `{"Model":"demo","DisplayName":"Demo Pod","Metadata":"Pod","Version":"2.3.4","apiVersion":"v1"}`
	const failure = `{"name":["bad"],"entityType":["component"],"error":{"LongDescription":["invalid component"]}}`
	const successes = `"successfulModels":[` + model + `],"successfulComponents":[` + component + `]`
	const mixed = `{"errMsg":"one failure","entityCount":{"modelCount":1,"totalErrCount":1},"entityTypeSummary":{` + successes + `,"unsuccessfulComponentNames":[` + failure + `]}}`
	const identity = `"name":"demo","version":"2.3.4","help":["mesheryctl model view demo","mesheryctl component list"]`
	const components = `"componentCount":1,"components":[{"name":"Demo Pod","kind":"Pod","version":"v1"}]`
	const noModel = `"name":"","version":"","help":["mesheryctl model view [model-name]","mesheryctl component list"]`
	for _, tc := range []struct {
		name, response, want string
		wantErr              bool
	}{
		{"clean", `{"entityTypeSummary":{` + successes + `}}`, `{` + identity + `,` + components + `,"totalErrCount":0,"failures":[]}`, false},
		{"multiple", `{"entityTypeSummary":{"successfulModels":[` + model + `,{"Model":"other","Version":"3"}],"successfulComponents":[` + component + `]}}`,
			`{"name":"","version":"","models":[{"name":"demo","version":"2.3.4"},{"name":"other","version":"3"}],` + components + `,"totalErrCount":0,"failures":[],"help":["mesheryctl model view demo","mesheryctl model view other","mesheryctl component list"]}`, false},
		{"legacy", `{"entityTypeSummary":{"successfulModels":[` + model + `],"successfulComponents":[{"Model":"demo","DisplayName":"Demo Pod","Metadata":"Pod","Version":"2.3.4"}]}}`,
			`{` + identity + `,"componentCount":1,"components":[{"name":"Demo Pod","kind":"Pod","version":""}],"totalErrCount":0,"failures":[]}`, false},
		{"mixed", mixed, `{` + identity + `,` + components + `,"totalErrCount":1,"failures":[` + failure + `]}`, true},
		{"failed model with registered component", `{"entityCount":{"totalErrCount":1},"entityTypeSummary":{"successfulComponents":[` + component + `]}}`,
			`{` + noModel + `,` + components + `,"totalErrCount":1,"failures":[]}`, true},
		{"failed", `{"entityCount":{"totalErrCount":1},"entityTypeSummary":{"unsuccessfulComponentNames":[` + failure + `]}}`,
			`{` + noModel + `,"componentCount":0,"components":[],"totalErrCount":1,"failures":[` + failure + `]}`, true},
		{"default partial success", mixed, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, out := setupModelImportTest(t)
			httpmock.RegisterResponder("POST", ctx.BaseURL+"/api/registry/register", httpmock.NewStringResponder(200, tc.response))
			args := []string{"import", "https://example.com/model"}
			if tc.want != "" {
				args = append(args, "--output-format", "json")
			}
			ModelCmd.SetArgs(args)
			err := ModelCmd.Execute()
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			if tc.want == "" {
				require.Contains(t, out.String(), "SUMMARY")
				require.Contains(t, out.String(), "one failure")
			} else {
				require.JSONEq(t, tc.want, out.String())
			}
			require.Equal(t, 1, httpmock.GetTotalCallCount())
		})
	}
}

func TestImportModelJSONSources(t *testing.T) {
	dir, csv := t.TempDir(), t.TempDir()
	file := filepath.Join(dir, "model.json")
	archive := filepath.Join(t.TempDir(), "model.tar.gz")
	for path, data := range map[string]string{
		file: "{}", archive: "archive",
		filepath.Join(csv, "models.csv"):        "modelDisplayName\nDemo\n",
		filepath.Join(csv, "components.csv"):    "component\nPod\n",
		filepath.Join(csv, "relationships.csv"): "kind\nEdge\n",
	} {
		require.NoError(t, os.WriteFile(path, []byte(data), 0600))
	}
	for _, tc := range []struct{ name, path, upload string }{
		{"directory", dir, "file"}, {"file", file, "file"}, {"archive", archive, "file"}, {"csv", csv, "csv"},
		{"http", "https://example.com/model", "urlImport"}, {"oci", "oci://example.com/model:v1", "urlImport"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, out := setupModelImportTest(t)
			var payload struct {
				UploadType string `json:"uploadType"`
				ImportBody struct {
					URL string `json:"url"`
				} `json:"importBody"`
			}
			httpmock.RegisterResponder("POST", ctx.BaseURL+"/api/registry/register", func(req *http.Request) (*http.Response, error) {
				if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
					return nil, err
				}
				return httpmock.NewStringResponse(200, `{"entityTypeSummary":{"successfulModels":[{"Model":"demo","Version":"1"}]}}`), nil
			})
			ModelCmd.SetArgs([]string{"import", "--file", tc.path, "--output-format", "json"})
			require.NoError(t, ModelCmd.Execute())
			require.Equal(t, 1, httpmock.GetTotalCallCount())
			require.Equal(t, tc.upload, payload.UploadType)
			if tc.upload == "urlImport" {
				require.Equal(t, tc.path, payload.ImportBody.URL)
			}
			var result importSummary
			require.NoError(t, json.Unmarshal(out.Bytes(), &result))
			require.Equal(t, "demo", result.Name)
		})
	}
}
