package model

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitErrors "github.com/meshery/meshkit/errors"
	meshkitOCI "github.com/meshery/meshkit/models/oci"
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
		{"multiple releases", `{"entityTypeSummary":{"successfulModels":[` + model + `,{"Model":"demo","Version":"3"}]}}`,
			`{"name":"","version":"","models":[{"name":"demo","version":"2.3.4"},{"name":"demo","version":"3"}],"componentCount":0,"components":[],"totalErrCount":0,"failures":[],"help":["mesheryctl model view demo","mesheryctl component list"]}`, false},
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
				args = append(args, "--output-format", " JSON ")
			}
			ModelCmd.SetArgs(args)
			err := ModelCmd.Execute()
			if tc.wantErr {
				require.Error(t, err)
				require.Equal(t, utils.ErrModelRegistrationCode, meshkitErrors.GetCode(err))
				require.NotEqual(t, utils.ErrInvalidModelCode, meshkitErrors.GetCode(err))
				require.ErrorContains(t, err, "Model import reported 1 registration error")
				require.NotContains(t, err.Error(), "1 registration errors")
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

func TestImportModelJSONRejection(t *testing.T) {
	ctx, out := setupModelImportTest(t)
	httpmock.RegisterResponder("POST", ctx.BaseURL+"/api/registry/register",
		httpmock.NewStringResponder(http.StatusBadRequest, "unsupported URL scheme"))
	ModelCmd.SetArgs([]string{"import", "--file", "oci://example.com/model:v1", "--output-format", "json"})
	err := ModelCmd.Execute()
	require.ErrorContains(t, err, "unsupported URL scheme")
	require.NotContains(t, out.String(), "totalErrCount")
}

func TestImportModelJSONSources(t *testing.T) {
	dir, csv := t.TempDir(), t.TempDir()
	file := filepath.Join(dir, "model.json")
	archive := filepath.Join(t.TempDir(), "model.tar.gz")
	ociArchive := filepath.Join(t.TempDir(), "model-oci.tar")
	for path, data := range map[string]string{
		file: `{"name":"demo","version":"1.0.0","schemaVersion":"models.meshery.io/v1beta1","model":{"version":"1.0.0"}}`, archive: "archive",
		filepath.Join(csv, "models.csv"):        "modelDisplayName\nDemo\n",
		filepath.Join(csv, "components.csv"):    "component\nPod\n",
		filepath.Join(csv, "relationships.csv"): "kind\nEdge\n",
	} {
		require.NoError(t, os.WriteFile(path, []byte(data), 0600))
	}
	image, err := meshkitOCI.BuildImage(dir)
	require.NoError(t, err)
	require.NoError(t, meshkitOCI.SaveOCIArtifact(image, ociArchive, "demo"))

	for _, tc := range []struct{ name, path, upload string }{
		{"directory", dir, "file"}, {"file", file, "file"}, {"archive", archive, "file"}, {"csv", csv, "csv"},
		{"http", "https://example.com/model", "urlImport"}, {"oci", ociArchive, "file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, out := setupModelImportTest(t)
			var payload struct {
				UploadType string `json:"uploadType"`
				ImportBody struct {
					URL       string `json:"url"`
					ModelFile []byte `json:"model_file"`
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
			if tc.name == "oci" {
				require.True(t, meshkitOCI.IsOCIArtifact(payload.ImportBody.ModelFile))
			}
			var result importSummary
			require.NoError(t, json.Unmarshal(out.Bytes(), &result))
			require.Equal(t, "demo", result.Name)
		})
	}
}
