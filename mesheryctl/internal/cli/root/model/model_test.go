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
		responseBody   string
		expectedOutput string
	}{
		{
			name:           "displays total model count from first page",
			responseBody:   `{"page":0,"page_size":1,"total_count":42,"models":[]}`,
			expectedOutput: "Total number of models: 42\n",
		},
		{
			name:           "displays zero when total_count is omitted",
			responseBody:   `{"page":0,"page_size":1,"models":[]}`,
			expectedOutput: "No models found\n",
		},
		{
			name:           "displays zero when total_count is null",
			responseBody:   `{"page":0,"page_size":1,"total_count":null,"models":[]}`,
			expectedOutput: "No models found\n",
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
				return httpmock.NewStringResponse(http.StatusOK, tt.responseBody), nil
			})

			var execErr error
			output := captureStdout(t, func() {
				ModelCmd.SetArgs([]string{"--count"})
				execErr = ModelCmd.Execute()
			})

			require.NoError(t, execErr)
			assert.Equal(t, 1, callCount)
			assert.Equal(t, "0", gotPage)
			assert.Equal(t, "1", gotPageSize)
			assert.False(t, hasLegacy, "expected canonical camelCase pageSize, not legacy pagesize")
			assert.Equal(t, tt.expectedOutput, output)
		})
	}
}
