package registry

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/sheets/v4"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
)

func TestPublishCmd_PreRunEArgCount(t *testing.T) {
	err := publishCmd.PreRunE(publishCmd, []string{"only-one-arg"})
	assert.Error(t, err, "PreRunE should return error if fewer than 5 arguments are passed")
}

func TestPublishCmd_InvalidCredentials(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	err := publishCmd.RunE(publishCmd, []string{"website", "invalid-token", "some-id", "models", "imgs"})
	assert.Error(t, err, "RunE should return error when credentials are invalid")
}

func TestWebsiteSystem_WriteFailure(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	origOutputFormat := outputFormat
	origModelsOutputPath := modelsOutputPath
	defer func() {
		outputFormat = origOutputFormat
		modelsOutputPath = origModelsOutputPath
	}()

	outputFormat = "js"
	// An invalid path that cannot be written to
	modelsOutputPath = "/nonexistent/invalid/dir/that/cannot/exist"

	err := websiteSystem()
	assert.Error(t, err, "websiteSystem must return an error when data.js cannot be written")
}

func TestSpreadsheetRequestError_Non200Status(t *testing.T) {
	resp := &sheets.Spreadsheet{}
	resp.HTTPStatusCode = 403

	errMsg := spreadsheetRequestError(resp, nil)
	assert.Contains(t, errMsg, "did not succeed")
	assert.Contains(t, errMsg, "403")
}

func TestSpreadsheetRequestError_EmptyResponse(t *testing.T) {
	errMsg := spreadsheetRequestError(nil, nil)
	assert.Contains(t, errMsg, "did not succeed")
	assert.Contains(t, errMsg, "empty response")
}

func TestMesherySystem_Unsupported(t *testing.T) {
	err := mesherySystem()
	assert.Error(t, err, "mesherySystem should return an error as publishing to meshery is unsupported")
	assert.Contains(t, err.Error(), "not supported")
}

func TestErrPublish_MesherySystem(t *testing.T) {
	err := mesherySystem()
	pubErr := ErrPublish(err, "meshery")
	assert.Error(t, pubErr)
	assert.Contains(t, pubErr.Error(), "publishing directly to system 'meshery' is not supported")
}

func TestResolveRemoteProviderModelsDir(t *testing.T) {
	cwd := filepath.Join(t.TempDir(), "work", "mesheryctl")
	absOut := filepath.Join(t.TempDir(), "out", "models")

	resolvedAbs, err := resolveRemoteProviderModelsDir(cwd, absOut+string(os.PathSeparator)+"sub"+string(os.PathSeparator)+"..")
	require.NoError(t, err)
	assert.Equal(t, filepath.Clean(absOut), resolvedAbs)

	resolvedRel, err := resolveRemoteProviderModelsDir(cwd, filepath.Join("out", "models"))
	require.NoError(t, err)
	expectedRel, err := filepath.Abs(filepath.Join(cwd, "..", "out", "models"))
	require.NoError(t, err)
	assert.Equal(t, expectedRel, resolvedRel)
}

func TestRemoteProviderSystem_AbsoluteModelsOutputPath(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	origModels := models
	origComponents := components
	origModelsOutputPath := modelsOutputPath
	origImgsOutputPath := imgsOutputPath
	origDefVersion := defVersion
	t.Cleanup(func() {
		models = origModels
		components = origComponents
		modelsOutputPath = origModelsOutputPath
		imgsOutputPath = origImgsOutputPath
		defVersion = origDefVersion
	})

	workDir := t.TempDir()
	outDir := filepath.Join(t.TempDir(), "models-out")
	imgsDir := "imgs-out"
	require.NoError(t, os.MkdirAll(outDir, 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(workDir, imgsDir), 0o755))
	t.Chdir(workDir)

	models = []meshkitRegistryUtils.ModelCSV{
		{
			Model:            "test-abs-model",
			ModelDisplayName: "Test Abs Model",
			Registrant:       "test",
			Category:         "Tools",
		},
	}
	components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	modelsOutputPath = outDir
	imgsOutputPath = imgsDir
	defVersion = "models.meshery.io/v1beta1"

	err := remoteProviderSystem()
	require.NoError(t, err)

	modelJSON := filepath.Join(outDir, "test-abs-model", "model.json")
	_, statErr := os.Stat(modelJSON)
	assert.NoError(t, statErr, "expected model.json to be written to the absolute modelsOutputPath")
}

func TestPublish(t *testing.T) {
	publishCmd.SetArgs([]string{"--help"})
	err := publishCmd.Execute()
	assert.NoError(t, err)
}
