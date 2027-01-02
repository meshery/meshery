package registry

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func minimalPublishModels(names ...string) []meshkitRegistryUtils.ModelCSV {
	out := make([]meshkitRegistryUtils.ModelCSV, 0, len(names))
	for _, n := range names {
		out = append(out, meshkitRegistryUtils.ModelCSV{
			Registrant:       "github",
			Model:            n,
			ModelDisplayName: n,
			Category:         "Cloud Native Network",
			SubCategory:      "Uncategorized",
			SVGColor:         `<svg xmlns="http://www.w3.org/2000/svg"></svg>`,
			SVGWhite:         `<svg xmlns="http://www.w3.org/2000/svg"></svg>`,
		})
	}
	return out
}

func savePublishGlobals(t *testing.T) {
	t.Helper()
	origModels := models
	origComps := components
	origRels := relationships
	origFormat := outputFormat
	origModelsOut := modelsOutputPath
	origImgsOut := imgsOutputPath
	origDryRun := publishDryRun
	origPrune := publishPrune
	t.Cleanup(func() {
		models = origModels
		components = origComps
		relationships = origRels
		outputFormat = origFormat
		modelsOutputPath = origModelsOut
		imgsOutputPath = origImgsOut
		publishDryRun = origDryRun
		publishPrune = origPrune
	})
}

func TestWebsiteSystem_DryRunDoesNotWriteOrDeleteFiles(t *testing.T) {
	var logBuf bytes.Buffer
	utils.SetupMeshkitLoggerTesting(t, false)
	utils.Log.UpdateLogOutput(&logBuf)
	savePublishGlobals(t)

	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	modelsDir := filepath.Join(root, "pages")
	imgsDir := filepath.Join(root, "imgs")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	require.NoError(t, os.MkdirAll(modelsDir, 0o755))
	require.NoError(t, os.MkdirAll(imgsDir, 0o755))
	t.Chdir(workDir)

	// Seed previous manifest and generated artifacts for an existing + removed model.
	require.NoError(t, os.MkdirAll(filepath.Join(modelsDir, "existing-model"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(modelsDir, "existing-model", "index.md"), []byte("old"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(modelsDir, "azure-app"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(modelsDir, "azure-app", "index.md"), []byte("orphan"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(imgsDir, "azure-app"), 0o755))
	manifestBytes, err := json.Marshal([]string{"existing-model", "azure-app"})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(modelsDir, publishedModelsManifestFile), manifestBytes, 0o644))

	outputFormat = "md"
	modelsOutputPath = "pages"
	imgsOutputPath = "imgs"
	models = minimalPublishModels("existing-model", "new-model-a")
	components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	relationships = nil
	publishDryRun = true
	publishPrune = true

	require.NoError(t, websiteSystem())

	// Orphaned directories must remain untouched during --dry-run.
	assert.FileExists(t, filepath.Join(modelsDir, "azure-app", "index.md"))
	assert.DirExists(t, filepath.Join(imgsDir, "azure-app"))
	// New model must not be created during --dry-run.
	_, statErr := os.Stat(filepath.Join(modelsDir, "new-model-a"))
	assert.True(t, os.IsNotExist(statErr), "new-model-a directory should not exist in dry-run")

	// Manifest must still contain the previous set untouched.
	gotManifest, err := os.ReadFile(filepath.Join(modelsDir, publishedModelsManifestFile))
	require.NoError(t, err)
	var slugs []string
	require.NoError(t, json.Unmarshal(gotManifest, &slugs))
	assert.Equal(t, []string{"existing-model", "azure-app"}, slugs)

	out := logBuf.String()
	assert.Contains(t, out, "Models to add:")
	assert.Contains(t, out, "new-model-a")
	assert.Contains(t, out, "Models to update:")
	assert.Contains(t, out, "Models to remove:")
	assert.Contains(t, out, "azure-app")
}

func TestWebsiteSystem_PruneRemovesOrphansAndPreservesHandAddedPages(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	savePublishGlobals(t)

	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	modelsDir := filepath.Join(root, "pages")
	imgsDir := filepath.Join(root, "imgs")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	require.NoError(t, os.MkdirAll(modelsDir, 0o755))
	require.NoError(t, os.MkdirAll(imgsDir, 0o755))
	t.Chdir(workDir)

	// Hand-added page (e.g. meshery-arrows) not tracked in .published-models.json.
	require.NoError(t, os.MkdirAll(filepath.Join(modelsDir, "meshery-arrows"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(modelsDir, "meshery-arrows", "index.md"), []byte("hand-written"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(imgsDir, "meshery-arrows"), 0o755))

	// First run: no manifest exists yet, publish two models with --prune enabled.
	// Nothing may be deleted (including meshery-arrows), and the manifest is created.
	outputFormat = "md"
	modelsOutputPath = "pages"
	imgsOutputPath = "imgs"
	models = minimalPublishModels("azure-app", "kept-model")
	components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	relationships = nil
	publishDryRun = false
	publishPrune = true

	require.NoError(t, websiteSystem())

	assert.FileExists(t, filepath.Join(modelsDir, "azure-app", "index.md"))
	assert.DirExists(t, filepath.Join(imgsDir, "azure-app"))
	assert.FileExists(t, filepath.Join(modelsDir, "kept-model", "index.md"))
	assert.FileExists(t, filepath.Join(modelsDir, "meshery-arrows", "index.md"))
	assert.DirExists(t, filepath.Join(imgsDir, "meshery-arrows"))
	assert.FileExists(t, filepath.Join(modelsDir, publishedModelsManifestFile))

	// Second run: azure-app is renamed to azure-app-service.
	// --prune must delete azure-app's page and icons, create azure-app-service,
	// keep kept-model, and never touch hand-added meshery-arrows.
	models = minimalPublishModels("azure-app-service", "kept-model")
	require.NoError(t, websiteSystem())

	_, err := os.Stat(filepath.Join(modelsDir, "azure-app"))
	assert.True(t, os.IsNotExist(err), "azure-app page directory should be pruned")
	_, err = os.Stat(filepath.Join(imgsDir, "azure-app"))
	assert.True(t, os.IsNotExist(err), "azure-app icons directory should be pruned")

	assert.FileExists(t, filepath.Join(modelsDir, "azure-app-service", "index.md"))
	assert.FileExists(t, filepath.Join(modelsDir, "kept-model", "index.md"))
	assert.FileExists(t, filepath.Join(modelsDir, "meshery-arrows", "index.md"))
	assert.DirExists(t, filepath.Join(imgsDir, "meshery-arrows"))

	gotManifest, err := os.ReadFile(filepath.Join(modelsDir, publishedModelsManifestFile))
	require.NoError(t, err)
	var slugs []string
	require.NoError(t, json.Unmarshal(gotManifest, &slugs))
	assert.Equal(t, []string{"azure-app-service", "kept-model"}, slugs)
}

func TestWebsiteSystem_WithoutPruneKeepsOldModels(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	savePublishGlobals(t)

	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	modelsDir := filepath.Join(root, "pages")
	imgsDir := filepath.Join(root, "imgs")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	require.NoError(t, os.MkdirAll(modelsDir, 0o755))
	require.NoError(t, os.MkdirAll(imgsDir, 0o755))
	t.Chdir(workDir)

	outputFormat = "md"
	modelsOutputPath = "pages"
	imgsOutputPath = "imgs"
	components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	relationships = nil
	publishDryRun = false
	publishPrune = false

	models = minimalPublishModels("model-one", "model-two")
	require.NoError(t, websiteSystem())

	// Second run without --prune drops model-two from source, but leaves its files intact.
	models = minimalPublishModels("model-one")
	require.NoError(t, websiteSystem())

	assert.FileExists(t, filepath.Join(modelsDir, "model-one", "index.md"))
	assert.FileExists(t, filepath.Join(modelsDir, "model-two", "index.md"))
	assert.DirExists(t, filepath.Join(imgsDir, "model-two"))

	gotManifest, err := os.ReadFile(filepath.Join(modelsDir, publishedModelsManifestFile))
	require.NoError(t, err)
	var slugs []string
	require.NoError(t, json.Unmarshal(gotManifest, &slugs))
	assert.Equal(t, []string{"model-one", "model-two"}, slugs)

	publishPrune = true
	require.NoError(t, websiteSystem())
	_, err = os.Stat(filepath.Join(modelsDir, "model-two"))
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(imgsDir, "model-two"))
	assert.True(t, os.IsNotExist(err))
	gotManifest, err = os.ReadFile(filepath.Join(modelsDir, publishedModelsManifestFile))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(gotManifest, &slugs))
	assert.Equal(t, []string{"model-one"}, slugs)
}

func TestPublishCmd_FlagsRegistered(t *testing.T) {
	dryRunFlag := publishCmd.Flags().Lookup("dry-run")
	require.NotNil(t, dryRunFlag)
	assert.Equal(t, "false", dryRunFlag.DefValue)

	pruneFlag := publishCmd.Flags().Lookup("prune")
	require.NotNil(t, pruneFlag)
	assert.Equal(t, "false", pruneFlag.DefValue)
}

func TestWebsiteSystem_JSFormatPruneAndDryRun(t *testing.T) {
	var logBuf bytes.Buffer
	utils.SetupMeshkitLoggerTesting(t, false)
	utils.Log.UpdateLogOutput(&logBuf)
	savePublishGlobals(t)

	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	siteRoot := filepath.Join(root, "meshery.io")
	integrationsDir := filepath.Join(siteRoot, "integrations")
	collectionsModelsDir := filepath.Join(siteRoot, "collections", "_models")
	imgsDir := filepath.Join(siteRoot, "assets", "images", "integration")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	require.NoError(t, os.MkdirAll(integrationsDir, 0o755))
	require.NoError(t, os.MkdirAll(collectionsModelsDir, 0o755))
	require.NoError(t, os.MkdirAll(imgsDir, 0o755))
	t.Chdir(workDir)

	// Hand-added collection entry must never be deleted by --prune.
	require.NoError(t, os.MkdirAll(filepath.Join(collectionsModelsDir, "meshery-arrows"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(collectionsModelsDir, "meshery-arrows", "meshery-arrows.md"), []byte("hand"), 0o644))

	outputFormat = "js"
	modelsOutputPath = filepath.Join(siteRoot, "integrations")
	imgsOutputPath = filepath.Join("meshery.io", "assets", "images", "integration")
	components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	relationships = nil
	publishDryRun = false
	publishPrune = true

	models = minimalPublishModels("model-alpha", "model-beta")
	require.NoError(t, websiteSystem())
	assert.FileExists(t, filepath.Join(collectionsModelsDir, "model-alpha", "model-alpha.md"))
	assert.FileExists(t, filepath.Join(collectionsModelsDir, "model-beta", "model-beta.md"))
	assert.FileExists(t, filepath.Join(integrationsDir, "data.js"))
	assert.FileExists(t, filepath.Join(integrationsDir, publishedModelsManifestFile))

	// Dry-run dropping model-beta must report the planned removal without deleting files.
	models = minimalPublishModels("model-alpha")
	publishDryRun = true
	require.NoError(t, websiteSystem())
	out := logBuf.String()
	assert.Contains(t, out, "Models to remove:")
	assert.Contains(t, out, "model-beta")
	assert.FileExists(t, filepath.Join(collectionsModelsDir, "model-beta", "model-beta.md"))
	assert.DirExists(t, filepath.Join(imgsDir, "model-beta"))

	// Drop model-beta and prune.
	publishDryRun = false
	require.NoError(t, websiteSystem())

	_, err := os.Stat(filepath.Join(collectionsModelsDir, "model-beta"))
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(imgsDir, "model-beta"))
	assert.True(t, os.IsNotExist(err))
	assert.FileExists(t, filepath.Join(collectionsModelsDir, "model-alpha", "model-alpha.md"))
	assert.FileExists(t, filepath.Join(collectionsModelsDir, "meshery-arrows", "meshery-arrows.md"))
}

func TestWebsiteSystem_JSFormatSubstringParentMatchesSegment(t *testing.T) {
	var logBuf bytes.Buffer
	utils.SetupMeshkitLoggerTesting(t, false)
	utils.Log.UpdateLogOutput(&logBuf)
	savePublishGlobals(t)

	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	parentWithSubstring := filepath.Join(root, "my-meshery.io")
	siteRoot := filepath.Join(parentWithSubstring, "meshery.io")
	integrationsDir := filepath.Join(siteRoot, "integrations")
	collectionsModelsDir := filepath.Join(siteRoot, "collections", "_models")
	imgsDir := filepath.Join(siteRoot, "assets", "images", "integration")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	require.NoError(t, os.MkdirAll(integrationsDir, 0o755))
	require.NoError(t, os.MkdirAll(collectionsModelsDir, 0o755))
	require.NoError(t, os.MkdirAll(imgsDir, 0o755))
	t.Chdir(workDir)

	outputFormat = "js"
	modelsOutputPath = integrationsDir
	imgsOutputPath = filepath.Join("my-meshery.io", "meshery.io", "assets", "images", "integration")
	components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	relationships = nil
	publishDryRun = false
	publishPrune = true

	models = minimalPublishModels("model-one", "model-two")
	require.NoError(t, websiteSystem())
	assert.FileExists(t, filepath.Join(collectionsModelsDir, "model-one", "model-one.md"))
	assert.FileExists(t, filepath.Join(collectionsModelsDir, "model-two", "model-two.md"))
	assert.NoDirExists(t, filepath.Join(root, "my-", "meshery.io"))

	logBuf.Reset()
	publishDryRun = true
	models = minimalPublishModels("model-one")
	require.NoError(t, websiteSystem())
	assert.Contains(t, logBuf.String(), "Models to update:  1")
	assert.Contains(t, logBuf.String(), "model-two")

	publishDryRun = false
	require.NoError(t, websiteSystem())
	assert.NoDirExists(t, filepath.Join(collectionsModelsDir, "model-two"))
	assert.FileExists(t, filepath.Join(collectionsModelsDir, "model-one", "model-one.md"))
}

func TestRemoteProviderSystem_PruneAndRejectUnsafeSlug(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	savePublishGlobals(t)

	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	modelsDir := filepath.Join(root, "rp-models")
	imgsDir := filepath.Join(root, "rp-imgs")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	require.NoError(t, os.MkdirAll(modelsDir, 0o755))
	require.NoError(t, os.MkdirAll(imgsDir, 0o755))
	t.Chdir(workDir)

	outputFormat = ""
	modelsOutputPath = "rp-models"
	imgsOutputPath = "rp-imgs"
	components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	relationships = nil
	publishDryRun = false
	publishPrune = true

	models = minimalPublishModels("rp-old", "rp-keep")
	require.NoError(t, remoteProviderSystem())
	assert.FileExists(t, filepath.Join(modelsDir, "rp-old", "model.json"))
	assert.FileExists(t, filepath.Join(modelsDir, "rp-keep", "model.json"))

	models = minimalPublishModels("rp-keep")
	require.NoError(t, remoteProviderSystem())
	_, err := os.Stat(filepath.Join(modelsDir, "rp-old"))
	assert.True(t, os.IsNotExist(err))
	assert.FileExists(t, filepath.Join(modelsDir, "rp-keep", "model.json"))

	// Reject malformed manifest instead of silently ignoring it.
	require.NoError(t, os.WriteFile(filepath.Join(modelsDir, publishedModelsManifestFile), []byte("{not-json"), 0o644))
	err = remoteProviderSystem()
	require.Error(t, err)
	assert.Contains(t, err.Error(), publishedModelsManifestFile)

	// Reject path-traversal slugs before touching disk.
	_, err = safeSubdir(modelsDir, "../escape")
	require.Error(t, err)
}

func TestDryRun_WithoutPruneReportsZeroRemovals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		run    func() error
		format string
		page   string
	}{
		{name: "website", run: websiteSystem, format: "md", page: "index.md"},
		{name: "remote-provider", run: remoteProviderSystem, format: "", page: "model.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logBuf bytes.Buffer
			utils.SetupMeshkitLoggerTesting(t, false)
			utils.Log.UpdateLogOutput(&logBuf)
			savePublishGlobals(t)

			root := t.TempDir()
			workDir := filepath.Join(root, "work")
			modelsDir := filepath.Join(root, "models")
			imgsDir := filepath.Join(root, "imgs")
			require.NoError(t, os.MkdirAll(workDir, 0o755))
			require.NoError(t, os.MkdirAll(modelsDir, 0o755))
			require.NoError(t, os.MkdirAll(imgsDir, 0o755))
			t.Chdir(workDir)

			require.NoError(t, os.MkdirAll(filepath.Join(modelsDir, "kept"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(modelsDir, "kept", tc.page), []byte("old"), 0o644))
			require.NoError(t, os.MkdirAll(filepath.Join(modelsDir, "orphan"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(modelsDir, "orphan", tc.page), []byte("orphan"), 0o644))
			manifestBytes, err := json.Marshal([]string{"kept", "orphan"})
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(modelsDir, publishedModelsManifestFile), manifestBytes, 0o644))

			outputFormat = tc.format
			modelsOutputPath = "models"
			imgsOutputPath = "imgs"
			models = minimalPublishModels("kept")
			components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
			relationships = nil
			publishDryRun = true
			publishPrune = false

			require.NoError(t, tc.run())
			out := logBuf.String()
			assert.Contains(t, out, "Models to remove:  0")
			assert.NotContains(t, out, "orphan")
		})
	}
}

func TestRemoteProviderSystem_MixedCaseAndSpacesIconPrune(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	savePublishGlobals(t)

	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	modelsDir := filepath.Join(root, "rp-models")
	imgsDir := filepath.Join(root, "rp-imgs")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	require.NoError(t, os.MkdirAll(modelsDir, 0o755))
	require.NoError(t, os.MkdirAll(imgsDir, 0o755))
	t.Chdir(workDir)

	outputFormat = ""
	modelsOutputPath = "rp-models"
	imgsOutputPath = "rp-imgs"
	components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	relationships = nil
	publishDryRun = false
	publishPrune = true

	models = minimalPublishModels("AWS EC2", "Kept Model")
	require.NoError(t, remoteProviderSystem())
	assert.FileExists(t, filepath.Join(modelsDir, "AWS EC2", "model.json"))
	assert.DirExists(t, filepath.Join(imgsDir, "aws-ec2"))

	// Dry-run must not invoke UpdateModelDefinition side effects (e.g. capabilities parsing).
	models[0].Capabilities = "{not-json"
	publishDryRun = true
	var meshkitLogBuf bytes.Buffer
	prevMeshkitLog := meshkitRegistryUtils.Log
	meshkitRegistryUtils.Log = meshkitRegistryUtils.SetupLogger("registry-publish-test", false, &meshkitLogBuf)
	t.Cleanup(func() { meshkitRegistryUtils.Log = prevMeshkitLog })
	require.NoError(t, remoteProviderSystem())
	assert.NotContains(t, meshkitLogBuf.String(), "error")
	assert.NotContains(t, meshkitLogBuf.String(), "invalid character")
	assert.Empty(t, meshkitLogBuf.String())

	// Renaming "AWS EC2" to "aws-ec2" removes the old model dir while preserving active icons.
	publishDryRun = false
	models = minimalPublishModels("aws-ec2", "Kept Model")
	require.NoError(t, remoteProviderSystem())
	_, err := os.Stat(filepath.Join(modelsDir, "AWS EC2"))
	assert.True(t, os.IsNotExist(err))
	assert.FileExists(t, filepath.Join(modelsDir, "aws-ec2", "model.json"))
	assert.DirExists(t, filepath.Join(imgsDir, "aws-ec2"))

	// Dropping "aws-ec2" removes both its model dir and its icon dir.
	models = minimalPublishModels("Kept Model")
	require.NoError(t, remoteProviderSystem())
	_, err = os.Stat(filepath.Join(modelsDir, "aws-ec2"))
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(imgsDir, "aws-ec2"))
	assert.True(t, os.IsNotExist(err))
	assert.FileExists(t, filepath.Join(modelsDir, "Kept Model", "model.json"))
}

func TestManifestNullAndAtomicPruneValidation(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	savePublishGlobals(t)

	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	modelsDir := filepath.Join(root, "models")
	imgsDir := filepath.Join(root, "imgs")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(modelsDir, "alpha"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(modelsDir, "alpha", "model.json"), []byte("{}"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(imgsDir, "alpha"), 0o755))
	t.Chdir(workDir)

	layout := publishLayout{pagesRoot: modelsDir, imgsRoot: imgsDir, system: "remote-provider"}
	err := pruneOrphanedModels(layout, []string{"alpha", "bad/slug"}, nil)
	require.Error(t, err)
	assert.FileExists(t, filepath.Join(modelsDir, "alpha", "model.json"))
	assert.DirExists(t, filepath.Join(imgsDir, "alpha"))

	outputFormat = ""
	modelsOutputPath = "models"
	imgsOutputPath = "imgs"
	models = minimalPublishModels("keep")
	components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	relationships = nil
	publishDryRun = false
	publishPrune = true

	require.NoError(t, os.WriteFile(filepath.Join(modelsDir, publishedModelsManifestFile), []byte("null"), 0o644))
	err = remoteProviderSystem()
	require.Error(t, err)
	assert.Contains(t, err.Error(), publishedModelsManifestFile)

	badManifest, err := json.Marshal([]string{"alpha", "bad/slug"})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(modelsDir, publishedModelsManifestFile), badManifest, 0o644))
	err = remoteProviderSystem()
	require.Error(t, err)
	assert.FileExists(t, filepath.Join(modelsDir, "alpha", "model.json"))
	assert.DirExists(t, filepath.Join(imgsDir, "alpha"))
}

func TestPublishRejectsUnsafeModelSlugsUpFront(t *testing.T) {
	for _, tc := range []struct {
		name   string
		run    func() error
		format string
	}{
		{name: "remote-provider", run: remoteProviderSystem, format: ""},
		{name: "website", run: websiteSystem, format: "md"},
	} {
		for _, bad := range []string{"", ".", "..", "bad/slug", `bad\slug`} {
			t.Run(tc.name+"/"+bad, func(t *testing.T) {
				utils.SetupMeshkitLoggerTesting(t, false)
				savePublishGlobals(t)

				root := t.TempDir()
				workDir := filepath.Join(root, "work")
				modelsDir := filepath.Join(root, "models")
				imgsDir := filepath.Join(root, "imgs")
				require.NoError(t, os.MkdirAll(workDir, 0o755))
				require.NoError(t, os.MkdirAll(modelsDir, 0o755))
				require.NoError(t, os.MkdirAll(imgsDir, 0o755))
				t.Chdir(workDir)

				outputFormat = tc.format
				modelsOutputPath = "models"
				imgsOutputPath = "imgs"
				models = minimalPublishModels("valid-model", bad)
				components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
				relationships = nil
				publishDryRun = false
				publishPrune = false

				err := tc.run()
				require.Error(t, err)
				_, statErr := os.Stat(filepath.Join(modelsDir, "valid-model"))
				assert.True(t, os.IsNotExist(statErr), "valid-model should not be written when another model slug is unsafe")
			})
		}
	}
}

func TestRemoteProviderSystem_CaseOnlyRenamePreservesActiveModel(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	savePublishGlobals(t)

	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	modelsDir := filepath.Join(root, "rp-models")
	imgsDir := filepath.Join(root, "rp-imgs")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	require.NoError(t, os.MkdirAll(modelsDir, 0o755))
	require.NoError(t, os.MkdirAll(imgsDir, 0o755))
	t.Chdir(workDir)

	outputFormat = ""
	modelsOutputPath = "rp-models"
	imgsOutputPath = "rp-imgs"
	components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	relationships = nil
	publishDryRun = false
	publishPrune = true

	models = minimalPublishModels("AWS")
	require.NoError(t, remoteProviderSystem())
	assert.FileExists(t, filepath.Join(modelsDir, "AWS", "model.json"))
	assert.DirExists(t, filepath.Join(imgsDir, "aws"))

	models = minimalPublishModels("aws")
	require.NoError(t, remoteProviderSystem())
	assert.FileExists(t, filepath.Join(modelsDir, "aws", "model.json"))
	assert.DirExists(t, filepath.Join(imgsDir, "aws"))

	gotManifest, err := os.ReadFile(filepath.Join(modelsDir, publishedModelsManifestFile))
	require.NoError(t, err)
	var slugs []string
	require.NoError(t, json.Unmarshal(gotManifest, &slugs))
	assert.Equal(t, []string{"aws"}, slugs)
}

func TestPruneRefusesEmptyModelsSource(t *testing.T) {
	for _, tc := range []struct {
		name   string
		run    func() error
		format string
		page   string
	}{
		{name: "remote-provider", run: remoteProviderSystem, format: "", page: "model.json"},
		{name: "website-md", run: websiteSystem, format: "md", page: "index.md"},
	} {
		for _, dryRun := range []bool{false, true} {
			mode := "apply"
			if dryRun {
				mode = "dry-run"
			}
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				utils.SetupMeshkitLoggerTesting(t, false)
				savePublishGlobals(t)

				root := t.TempDir()
				workDir := filepath.Join(root, "work")
				modelsDir := filepath.Join(root, "models")
				imgsDir := filepath.Join(root, "imgs")
				require.NoError(t, os.MkdirAll(workDir, 0o755))
				require.NoError(t, os.MkdirAll(filepath.Join(modelsDir, "existing"), 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(modelsDir, "existing", tc.page), []byte("keep"), 0o644))
				require.NoError(t, os.MkdirAll(filepath.Join(imgsDir, "existing"), 0o755))
				manifestBytes, err := json.Marshal([]string{"existing"})
				require.NoError(t, err)
				require.NoError(t, os.WriteFile(filepath.Join(modelsDir, publishedModelsManifestFile), manifestBytes, 0o644))
				t.Chdir(workDir)

				outputFormat = tc.format
				modelsOutputPath = "models"
				imgsOutputPath = "imgs"
				models = nil
				components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
				relationships = nil
				publishDryRun = dryRun
				publishPrune = true

				err = tc.run()
				require.Error(t, err)
				assert.Contains(t, err.Error(), "refusing to prune")
				assert.FileExists(t, filepath.Join(modelsDir, "existing", tc.page))
				assert.DirExists(t, filepath.Join(imgsDir, "existing"))

				gotManifest, readErr := os.ReadFile(filepath.Join(modelsDir, publishedModelsManifestFile))
				require.NoError(t, readErr)
				var slugs []string
				require.NoError(t, json.Unmarshal(gotManifest, &slugs))
				assert.Equal(t, []string{"existing"}, slugs)
			})
		}
	}
}

func TestPruneSharedRootsAndSymlinkContainment(t *testing.T) {
	t.Run("shared pages and imgs root retains active formatted icon directory", func(t *testing.T) {
		utils.SetupMeshkitLoggerTesting(t, false)
		savePublishGlobals(t)

		root := t.TempDir()
		workDir := filepath.Join(root, "work")
		sharedDir := filepath.Join(root, "shared")
		require.NoError(t, os.MkdirAll(workDir, 0o755))
		require.NoError(t, os.MkdirAll(sharedDir, 0o755))
		t.Chdir(workDir)

		outputFormat = ""
		modelsOutputPath = "shared"
		imgsOutputPath = "shared"
		components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
		relationships = nil
		publishDryRun = false
		publishPrune = true

		models = minimalPublishModels("aws-ec2", "AWS EC2")
		require.NoError(t, remoteProviderSystem())
		assert.FileExists(t, filepath.Join(sharedDir, "AWS EC2", "model.json"))
		assert.FileExists(t, filepath.Join(sharedDir, "aws-ec2", "model.json"))

		// Drop "aws-ec2" while "AWS EC2" remains active; "aws-ec2" holds "AWS EC2" icons and must not be deleted.
		models = minimalPublishModels("AWS EC2")
		require.NoError(t, remoteProviderSystem())
		assert.FileExists(t, filepath.Join(sharedDir, "AWS EC2", "model.json"))
		assert.DirExists(t, filepath.Join(sharedDir, "aws-ec2"))
	})

	t.Run("skips orphan directory containing symlinked active target", func(t *testing.T) {
		utils.SetupMeshkitLoggerTesting(t, false)
		savePublishGlobals(t)

		root := t.TempDir()
		pagesDir := filepath.Join(root, "pages")
		imgsDir := filepath.Join(root, "imgs")
		orphanSubdir := filepath.Join(pagesDir, "orphan", "nested")
		require.NoError(t, os.MkdirAll(orphanSubdir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(orphanSubdir, "model.json"), []byte("{}"), 0o644))
		require.NoError(t, os.MkdirAll(imgsDir, 0o755))
		if err := os.Symlink(orphanSubdir, filepath.Join(pagesDir, "active-link")); err != nil {
			t.Skipf("symlinks unavailable in environment: %v", err)
		}

		layout := publishLayout{pagesRoot: pagesDir, imgsRoot: imgsDir, system: "remote-provider"}
		require.NoError(t, pruneOrphanedModels(layout, []string{"orphan"}, []string{"active-link"}))
		assert.FileExists(t, filepath.Join(orphanSubdir, "model.json"))
	})

	t.Run("savePublishedManifest writes atomically without temporary leftovers", func(t *testing.T) {
		dir := t.TempDir()
		manifestPath := filepath.Join(dir, publishedModelsManifestFile)
		require.NoError(t, savePublishedManifest(manifestPath, []string{"alpha"}))
		require.NoError(t, savePublishedManifest(manifestPath, []string{"beta"}))

		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		assert.Equal(t, publishedModelsManifestFile, entries[0].Name())

		got, hasManifest, err := loadPublishedManifest(manifestPath)
		require.NoError(t, err)
		require.True(t, hasManifest)
		assert.Equal(t, []string{"beta"}, got)
	})
}

func TestCollectPublishSlugs_RejectsDuplicateSlugs(t *testing.T) {
	t.Run("website formatting collision", func(t *testing.T) {
		utils.SetupMeshkitLoggerTesting(t, false)
		savePublishGlobals(t)

		root := t.TempDir()
		workDir := filepath.Join(root, "work")
		modelsDir := filepath.Join(root, "models")
		imgsDir := filepath.Join(root, "imgs")
		require.NoError(t, os.MkdirAll(workDir, 0o755))
		require.NoError(t, os.MkdirAll(modelsDir, 0o755))
		require.NoError(t, os.MkdirAll(imgsDir, 0o755))
		t.Chdir(workDir)

		outputFormat = "md"
		modelsOutputPath = "models"
		imgsOutputPath = "imgs"
		models = minimalPublishModels("AWS EC2", "aws-ec2")
		components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
		relationships = nil
		publishDryRun = false
		publishPrune = false

		err := websiteSystem()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "aws-ec2")
		assert.Contains(t, err.Error(), "AWS EC2")
		_, statErr := os.Stat(filepath.Join(modelsDir, "aws-ec2"))
		assert.True(t, os.IsNotExist(statErr), "colliding models must not be written")
	})

	t.Run("remote-provider duplicate model name", func(t *testing.T) {
		_, err := collectPublishSlugs("remote-provider", minimalPublishModels("dup-model", "dup-model"))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "dup-model")
	})
}

func TestResolvePublishLayout_JSRequiresMesheryIOSegment(t *testing.T) {
	for _, invalidPath := range []string{
		"arbitrary/integrations",
		"my-meshery.io/integrations",
		"/tmp/not-meshery.io/integrations",
	} {
		t.Run(invalidPath, func(t *testing.T) {
			utils.SetupMeshkitLoggerTesting(t, false)
			savePublishGlobals(t)

			outputFormat = "js"
			modelsOutputPath = invalidPath
			imgsOutputPath = "imgs"
			models = minimalPublishModels("alpha")
			components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
			relationships = nil
			publishDryRun = true
			publishPrune = true

			err := websiteSystem()
			require.Error(t, err)
			assert.Contains(t, err.Error(), "meshery.io")
		})
	}
}

func TestPruneFirstRun_LogsManifestSeedingNotice(t *testing.T) {
	t.Run("dry-run with prune and no manifest", func(t *testing.T) {
		var logBuf bytes.Buffer
		utils.SetupMeshkitLoggerTesting(t, false)
		utils.Log.UpdateLogOutput(&logBuf)
		savePublishGlobals(t)

		root := t.TempDir()
		workDir := filepath.Join(root, "work")
		modelsDir := filepath.Join(root, "models")
		imgsDir := filepath.Join(root, "imgs")
		require.NoError(t, os.MkdirAll(workDir, 0o755))
		require.NoError(t, os.MkdirAll(modelsDir, 0o755))
		require.NoError(t, os.MkdirAll(imgsDir, 0o755))
		t.Chdir(workDir)

		outputFormat = "md"
		modelsOutputPath = "models"
		imgsOutputPath = "imgs"
		models = minimalPublishModels("alpha")
		components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
		relationships = nil
		publishDryRun = true
		publishPrune = true

		require.NoError(t, websiteSystem())
		out := logBuf.String()
		assert.Contains(t, out, "Models to remove:  unknown")
		assert.Contains(t, out, publishedModelsManifestFile)
		assert.Contains(t, out, "subsequent runs")
	})

	t.Run("real prune run with no manifest", func(t *testing.T) {
		var logBuf bytes.Buffer
		utils.SetupMeshkitLoggerTesting(t, false)
		utils.Log.UpdateLogOutput(&logBuf)
		savePublishGlobals(t)

		root := t.TempDir()
		workDir := filepath.Join(root, "work")
		modelsDir := filepath.Join(root, "models")
		imgsDir := filepath.Join(root, "imgs")
		require.NoError(t, os.MkdirAll(workDir, 0o755))
		require.NoError(t, os.MkdirAll(modelsDir, 0o755))
		require.NoError(t, os.MkdirAll(imgsDir, 0o755))
		t.Chdir(workDir)

		outputFormat = "md"
		modelsOutputPath = "models"
		imgsOutputPath = "imgs"
		models = minimalPublishModels("alpha")
		components = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
		relationships = nil
		publishDryRun = false
		publishPrune = true

		require.NoError(t, websiteSystem())
		out := logBuf.String()
		assert.Contains(t, out, "No "+publishedModelsManifestFile+" manifest found yet")
		assert.Contains(t, out, "seeding manifest")
		assert.FileExists(t, filepath.Join(modelsDir, publishedModelsManifestFile))
	})
}
