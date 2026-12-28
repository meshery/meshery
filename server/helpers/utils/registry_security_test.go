package utils

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	meshkitutils "github.com/meshery/meshkit/utils"
	"github.com/meshery/schemas/models/v1beta3/component"
	"github.com/stretchr/testify/require"
)

func TestWriteSVGsOnFileSystemRejectsTraversalAndProtectsShutdownDelete(t *testing.T) {
	uiSVGPathsMu.Lock()
	origPaths := UISVGPaths
	UISVGPaths = nil
	uiSVGPathsMu.Unlock()
	t.Cleanup(func() {
		uiSVGPathsMu.Lock()
		UISVGPaths = origPaths
		uiSVGPathsMu.Unlock()
	})

	victimDir := t.TempDir()
	victimFile := filepath.Join(victimDir, "keep.txt")
	require.NoError(t, os.WriteFile(victimFile, []byte("important"), 0600))

	absUI, err := filepath.Abs(UI)
	require.NoError(t, err)
	relToVictim, err := filepath.Rel(absUI, victimDir)
	require.NoError(t, err)

	raw, err := json.Marshal(map[string]any{
		"component": map[string]any{"kind": "../evil"},
		"model": map[string]any{
			"name": relToVictim,
			"metadata": map[string]any{
				"svgColor":    "<svg/>",
				"svgWhite":    "<svg/>",
				"svgComplete": "<svg/>",
			},
		},
		"styles": map[string]any{
			"svgColor":    "<svg/>",
			"svgWhite":    "<svg/>",
			"svgComplete": "<svg/>",
		},
	})
	require.NoError(t, err)

	var comp component.ComponentDefinition
	require.NoError(t, json.Unmarshal(raw, &comp))

	WriteSVGsOnFileSystem(&comp)

	uiSVGPathsMu.Lock()
	recorded := append([]string(nil), UISVGPaths...)
	uiSVGPathsMu.Unlock()
	require.Empty(t, recorded, "traversal dirname must not be recorded in UISVGPaths")

	uiSVGPathsMu.Lock()
	UISVGPaths = append(UISVGPaths, victimDir, "")
	uiSVGPathsMu.Unlock()

	DeleteSVGsFromFileSystem()

	_, err = os.Stat(victimFile)
	require.NoError(t, err, "DeleteSVGsFromFileSystem must not remove directories outside UI")
}

func TestCreateVersionedDirectoryForModelAndCompRejectsTraversal(t *testing.T) {

	for _, tc := range []struct {
		name      string
		version   string
		modelName string
	}{
		{name: "traversal model", version: "1.0.0", modelName: "../../escape"},
		{name: "traversal version", version: "../escape", modelName: "validmodel"},
		{name: "empty model", version: "1.0.0", modelName: ""},
		{name: "empty version", version: "", modelName: "validmodel"},
		{name: "dotdot model", version: "1.0.0", modelName: ".."},
		{name: "backslash model", version: "1.0.0", modelName: "foo\\bar"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := CreateVersionedDirectoryForModelAndComp(tc.version, tc.modelName)
			require.Error(t, err)
		})
	}

	baseDir := filepath.Join(meshkitutils.GetHome(), RegistryLocation)
	testModel := "safemodel-test-regression"
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Join(baseDir, testModel)) })
	modelDir, compDir, err := CreateVersionedDirectoryForModelAndComp("1.2.3", testModel)
	require.NoError(t, err)
	require.DirExists(t, modelDir)
	require.DirExists(t, compDir)
	require.True(t, isPathWithinBase(baseDir, modelDir))
}
