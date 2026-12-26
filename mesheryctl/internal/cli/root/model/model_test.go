package model

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var update = flag.Bool("update", false, "Update the model")

func TestGenerateModelDataToDisplay_NilResponse(t *testing.T) {
	rows, total := generateModelDataToDisplay(nil)
	if len(rows) != 0 || total != 0 {
		t.Fatalf("expected 0 rows and 0 total on nil response, got %d rows and %d total", len(rows), total)
	}
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stdout = w
	defer func() {
		os.Stdout = oldStdout
		_ = r.Close()
		_ = w.Close()
	}()

	fn()

	require.NoError(t, w.Close())
	var buf bytes.Buffer
	_, err = io.Copy(&buf, r)
	require.NoError(t, err)
	return buf.String()
}

func TestModelCount(t *testing.T) {
	tests := []struct {
		name           string
		statusCode     int
		responseBody   string
		expectedOutput string
		expectErrCode  string
	}{
		{
			name:           "displays total model count from first page",
			statusCode:     http.StatusOK,
			responseBody:   `{"page":0,"page_size":1,"total_count":42,"models":[]}`,
			expectedOutput: "Total number of models: 42\n",
		},
		{
			name:           "displays zero when total_count is omitted",
			statusCode:     http.StatusOK,
			responseBody:   `{"page":0,"page_size":1,"models":[]}`,
			expectedOutput: "No models found\n",
		},
		{
			name:           "displays zero when total_count is null",
			statusCode:     http.StatusOK,
			responseBody:   `{"page":0,"page_size":1,"total_count":null,"models":[]}`,
			expectedOutput: "No models found\n",
		},
		{
			name:           "displays zero when response body is null",
			statusCode:     http.StatusOK,
			responseBody:   `null`,
			expectedOutput: "No models found\n",
		},
		{
			name:           "returns error and prints no count on server error",
			statusCode:     http.StatusInternalServerError,
			responseBody:   `internal server error`,
			expectedOutput: "",
			expectErrCode:  utils.ErrMesheryServerInternalErrorCode,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			t.Cleanup(func() { utils.StopMockery(t) })

			oldToken := utils.TokenFlag
			utils.TokenFlag = utils.GetToken(t)
			t.Cleanup(func() { utils.TokenFlag = oldToken })

			oldCount := modelFlags.Count
			modelFlags.Count = false
			t.Cleanup(func() {
				modelFlags.Count = oldCount
				utils.ResetCommandFlags(ModelCmd, t)
			})
			mesheryctlflags.InitValidators(ModelCmd)
			ModelCmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))

			var (
				gotPage     string
				gotPageSize string
				hasLegacy   bool
				callCount   int
			)
			endpoint := fmt.Sprintf("%s/%s", testContext.BaseURL, modelsApiPath)
			httpmock.RegisterResponder(http.MethodGet, endpoint, func(req *http.Request) (*http.Response, error) {
				callCount++
				q := req.URL.Query()
				gotPage = q.Get("page")
				gotPageSize = q.Get("pageSize")
				hasLegacy = q.Has("pagesize")
				return httpmock.NewStringResponse(tt.statusCode, tt.responseBody), nil
			})

			var execErr error
			output := captureStdout(t, func() {
				ModelCmd.SetArgs([]string{"--count"})
				execErr = ModelCmd.Execute()
			})

			assert.Equal(t, 1, callCount)
			assert.Equal(t, "0", gotPage)
			assert.Equal(t, "1", gotPageSize)
			assert.False(t, hasLegacy, "expected canonical camelCase pageSize, not legacy pagesize")
			if tt.expectErrCode != "" {
				require.Error(t, execErr)
				assert.Equal(t, tt.expectErrCode, meshkiterrors.GetCode(execErr))
				assert.Empty(t, output)
			} else {
				require.NoError(t, execErr)
				assert.Equal(t, tt.expectedOutput, output)
			}
		})
	}
}

func TestGenerateModelDataToDisplayUsesModelVersion(t *testing.T) {
	displayName := "Kubernetes"
	definitionVersion := "v1.0.0"
	modelVersion := "v1.38.0-beta.0"
	var models []model.ModelDefinition
	models = append(models, model.ModelDefinition{
		DisplayName: displayName,
		Version:     core.SemverString(definitionVersion),
		Model:       model.Model{Version: core.SemverString(modelVersion)},
	})
	models = append(models, model.ModelDefinition{DisplayName: "NoVersion"})
	total := 2
	rows, count := generateModelDataToDisplay(&model.MeshModelModelsPage{
		Models:     &models,
		TotalCount: &total,
	})
	if len(rows) != 2 || count != 2 {
		t.Fatalf("expected two rows and count 2, got %d rows and %d count", len(rows), count)
	}
	if rows[0][3] != modelVersion {
		t.Fatalf("expected model version %q in the version column, got %q", modelVersion, rows[0][3])
	}
	if rows[1][3] != "N/A" {
		t.Fatalf("expected N/A for an empty model version, got %q", rows[1][3])
	}
	labels := formatLabel(models)
	if labels[0] != displayName+", version: "+modelVersion {
		t.Fatalf("expected label to use model version, got %q", labels[0])
	}
	if labels[1] != "NoVersion, version: N/A" {
		t.Fatalf("expected N/A in the label for an empty model version, got %q", labels[1])
	}
}
