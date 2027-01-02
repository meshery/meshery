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
	savePublishGlobals(t)

	root := t.TempDir()
	outDir := filepath.Join(root, "meshery.io", "integrations")
	require.NoError(t, os.MkdirAll(filepath.Join(outDir, "data.js"), 0o755))

	outputFormat = "js"
	modelsOutputPath = outDir
	models = nil
	publishDryRun = false
	publishPrune = false

	err := websiteSystem()
	require.Error(t, err, "websiteSystem must return an error when data.js cannot be written")
	assert.Contains(t, err.Error(), "data.js")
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

func TestRemoteProviderSystem_ModelsOutputPath(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	origModels := models
	origComponents := components
	origModelsOutputPath := modelsOutputPath
	origImgsOutputPath := imgsOutputPath
	t.Cleanup(func() {
		models = origModels
		components = origComponents
		modelsOutputPath = origModelsOutputPath
		imgsOutputPath = origImgsOutputPath
	})

	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	repoDir := filepath.Join(root, "repo")
	workDir := filepath.Join(repoDir, "mesheryctl")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	chdir(t, workDir)

	models = []meshkitRegistryUtils.ModelCSV{
		{
			Registrant:       "test",
			Model:            "sample-model",
			ModelDisplayName: "Sample Model",
			SVGColor:         "<svg/>",
			SVGWhite:         "<svg/>",
		},
	}
	components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	imgsOutputPath = "imgs"

	tests := []struct {
		name              string
		outputPath        string
		wantModelJSONPath string
		corruptedPath     string
	}{
		{
			name:              "absolute path is used directly without parent prefix",
			outputPath:        filepath.Join(root, "out", "models"),
			wantModelJSONPath: filepath.Join(root, "out", "models", "sample-model", "model.json"),
			corruptedPath:     filepath.Join(repoDir, root, "out", "models", "sample-model", "model.json"),
		},
		{
			name:              "absolute path with trailing separator is cleaned",
			outputPath:        filepath.Join(root, "out-clean", "models") + string(filepath.Separator),
			wantModelJSONPath: filepath.Join(root, "out-clean", "models", "sample-model", "model.json"),
			corruptedPath:     filepath.Join(repoDir, root, "out-clean", "models", "sample-model", "model.json"),
		},
		{
			name:              "relative path resolves against parent directory",
			outputPath:        filepath.Join("rel-out", "models"),
			wantModelJSONPath: filepath.Join(repoDir, "rel-out", "models", "sample-model", "model.json"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			modelsOutputPath = tt.outputPath

			err := remoteProviderSystem()
			require.NoError(t, err)

			assert.FileExists(t, tt.wantModelJSONPath)
			if tt.corruptedPath != "" {
				assert.NoFileExists(t, tt.corruptedPath)
			}
		})
	}
}

func TestLoadPublishRelationships_ReadsLatestVersionFromRepo(t *testing.T) {
	modelsDir := t.TempDir()

	writeFile := func(relPath, content string) {
		t.Helper()
		full := filepath.Join(modelsDir, relPath)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}

	// Older version should not duplicate entries in publish output.
	writeFile(
		filepath.Join("kubernetes", "v1.29.0", "v1.0.0", "relationships", "old.json"),
		`{"kind":"edge","type":"binding","subType":"mount","status":"approved","model":{"name":"kubernetes","model":{"version":"v1.29.0"}},"metadata":{"description":"old mount"}}`,
	)
	// Newest version: one approved, one disabled (should be skipped).
	writeFile(
		filepath.Join("kubernetes", "v1.31.0", "v1.0.0", "relationships", "active.json"),
		`{"kind":"edge","type":"binding","subType":"mount","status":"approved","model":{"name":"kubernetes","model":{"version":"v1.31.0"}},"metadata":{"description":"latest mount"}}`,
	)
	writeFile(
		filepath.Join("kubernetes", "v1.31.0", "v1.0.0", "relationships", "disabled.json"),
		`{"kind":"edge","type":"binding","subType":"network","status":"disabled","model":{"name":"kubernetes","model":{"version":"v1.31.0"}},"metadata":{"description":"disabled rel"}}`,
	)

	rels, err := loadPublishRelationships(modelsDir, "")
	require.NoError(t, err)
	require.Len(t, rels, 1)
	assert.Equal(t, "kubernetes", rels[0].Model)
	assert.Equal(t, "v1.31.0", rels[0].Version)
	assert.Equal(t, "edge", rels[0].KIND)
	assert.Equal(t, "binding", rels[0].Type)
	assert.Equal(t, "latest mount", rels[0].Description)

	// Missing models directory must return an error directing the user to --models-dir
	// so website publishing never silently overwrites pages with empty relationships.
	missingDir := filepath.Join(t.TempDir(), "missing")
	_, err = loadPublishRelationships(missingDir, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--models-dir")
}

func TestPublishUsesRelationships(t *testing.T) {
	assert.True(t, publishUsesRelationships("website", "md"))
	assert.True(t, publishUsesRelationships("website", "js"))
	assert.False(t, publishUsesRelationships("website", "mdx"))
	assert.False(t, publishUsesRelationships("remote-provider", ""))
	assert.False(t, publishUsesRelationships("meshery", ""))
}

func TestRemoteProviderSystem_ReturnsErrorOnIconFailure(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	origModels := models
	origComponents := components
	origModelsOutputPath := modelsOutputPath
	origImgsOutputPath := imgsOutputPath
	t.Cleanup(func() {
		models = origModels
		components = origComponents
		modelsOutputPath = origModelsOutputPath
		imgsOutputPath = origImgsOutputPath
	})

	tmpRoot := t.TempDir()
	workDir := filepath.Join(tmpRoot, "mesheryctl")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	chdir(t, workDir)

	// Block icon directory creation with a regular file.
	blockedImgs := filepath.Join(tmpRoot, "blocked-imgs")
	require.NoError(t, os.WriteFile(blockedImgs, []byte("not-a-dir"), 0o644))

	models = []meshkitRegistryUtils.ModelCSV{
		{
			Registrant:       "test",
			Model:            "failing-model",
			ModelDisplayName: "Failing Model",
		},
	}
	components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	modelsOutputPath = filepath.Join(tmpRoot, "models")
	imgsOutputPath = "blocked-imgs"

	err := remoteProviderSystem()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failing-model")
}

func TestWebsiteSystem_ReturnsErrorInsteadOfFatalExit(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	origModels := models
	origComponents := components
	origRelationships := relationships
	origOutputFormat := outputFormat
	origModelsOutputPath := modelsOutputPath
	origImgsOutputPath := imgsOutputPath
	t.Cleanup(func() {
		models = origModels
		components = origComponents
		relationships = origRelationships
		outputFormat = origOutputFormat
		modelsOutputPath = origModelsOutputPath
		imgsOutputPath = origImgsOutputPath
	})

	tmpRoot := t.TempDir()
	workDir := filepath.Join(tmpRoot, "mesheryctl")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	chdir(t, workDir)

	blockedPath := filepath.Join(tmpRoot, "blocked")
	require.NoError(t, os.WriteFile(blockedPath, []byte("not-a-dir"), 0o644))

	models = []meshkitRegistryUtils.ModelCSV{
		{
			Registrant:       "test",
			Model:            "failing-model",
			ModelDisplayName: "Failing Model",
		},
	}
	components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	relationships = nil
	imgsOutputPath = "blocked"

	for _, format := range []string{"mdx", "md", "js"} {
		t.Run(format, func(t *testing.T) {
			outputFormat = format
			modelsOutputPath = "models"
			if format == "js" {
				modelsOutputPath = filepath.Join("meshery.io", "integrations")
			}
			err := websiteSystem()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "failing-model")
		})
	}
}
