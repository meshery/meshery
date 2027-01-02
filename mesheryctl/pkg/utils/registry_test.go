package utils

import (
	"os"
	"path/filepath"
	"testing"

	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	meshkitUtils "github.com/meshery/meshkit/utils"
	"github.com/meshery/meshkit/utils/manifests"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateMDStyleDocs(t *testing.T) {
	tests := []struct {
		name              string
		model             meshkitRegistryUtils.ModelCSV
		components        []meshkitRegistryUtils.ComponentCSV
		relationships     []meshkitRegistryUtils.RelationshipCSV
		preCreateModelDir bool
		expectedModelDir  string
	}{
		{
			name: "creates missing model directory and writes index.md and icons",
			model: meshkitRegistryUtils.ModelCSV{
				Model:            "Test Model",
				ModelDisplayName: "Test Model",
				Category:         "Orchestration & Management",
				SubCategory:      "Scheduling & Orchestration",
				SVGColor:         "<svg>color</svg>",
				SVGWhite:         "<svg>white</svg>",
			},
			components: []meshkitRegistryUtils.ComponentCSV{
				{
					Component: "TestComp",
					SVGColor:  "<svg>comp-color</svg>",
					SVGWhite:  "<svg>comp-white</svg>",
				},
			},
			relationships:     []meshkitRegistryUtils.RelationshipCSV{},
			preCreateModelDir: false,
			expectedModelDir:  "test-model",
		},
		{
			name: "succeeds when model directory already exists",
			model: meshkitRegistryUtils.ModelCSV{
				Model:            "ExistingModel",
				ModelDisplayName: "Existing Model",
				Category:         "Cloud Native Network",
				SubCategory:      "Service Mesh",
				SVGColor:         "<svg>color</svg>",
				SVGWhite:         "<svg>white</svg>",
			},
			components:        []meshkitRegistryUtils.ComponentCSV{},
			relationships:     []meshkitRegistryUtils.RelationshipCSV{},
			preCreateModelDir: true,
			expectedModelDir:  "existingmodel",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpRoot := t.TempDir()
			workDir := filepath.Join(tmpRoot, "workdir")
			require.NoError(t, os.MkdirAll(workDir, 0o755))
			t.Chdir(workDir)

			modelRelPath := filepath.Join("out", "models")
			imgRelPath := filepath.Join("out", "imgs")

			if tt.preCreateModelDir {
				require.NoError(t, os.MkdirAll(filepath.Join(tmpRoot, modelRelPath, tt.expectedModelDir), 0o755))
			}

			err := GenerateMDStyleDocs(tt.model, tt.components, tt.relationships, modelRelPath, imgRelPath)
			require.NoError(t, err)

			indexPath := filepath.Join(tmpRoot, modelRelPath, tt.expectedModelDir, "index.md")
			content, err := os.ReadFile(indexPath)
			require.NoError(t, err)
			assert.NotEmpty(t, content)

			colorIconPath := filepath.Join(tmpRoot, imgRelPath, tt.expectedModelDir, "icons", "color", tt.expectedModelDir+"-color.svg")
			colorSVG, err := os.ReadFile(colorIconPath)
			require.NoError(t, err)
			assert.Equal(t, tt.model.SVGColor, string(colorSVG))

			whiteIconPath := filepath.Join(tmpRoot, imgRelPath, tt.expectedModelDir, "icons", "white", tt.expectedModelDir+"-white.svg")
			whiteSVG, err := os.ReadFile(whiteIconPath)
			require.NoError(t, err)
			assert.Equal(t, tt.model.SVGWhite, string(whiteSVG))

			for _, comp := range tt.components {
				compDir := meshkitUtils.FormatName(manifests.FormatToReadableString(comp.Component))
				compColorPath := filepath.Join(tmpRoot, imgRelPath, tt.expectedModelDir, "components", compDir, "icons", "color", compDir+"-color.svg")
				compColorSVG, err := os.ReadFile(compColorPath)
				require.NoError(t, err)
				assert.Equal(t, comp.SVGColor, string(compColorSVG))

				compWhitePath := filepath.Join(tmpRoot, imgRelPath, tt.expectedModelDir, "components", compDir, "icons", "white", compDir+"-white.svg")
				compWhiteSVG, err := os.ReadFile(compWhitePath)
				require.NoError(t, err)
				assert.Equal(t, comp.SVGWhite, string(compWhiteSVG))
			}
		})
	}
}

func TestGenerateMDStyleDocsReturnsMeshKitErrorWithPath(t *testing.T) {
	tmpRoot := t.TempDir()
	workDir := filepath.Join(tmpRoot, "workdir")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	t.Chdir(workDir)

	// A file where the models directory should be makes creating the model directory fail.
	require.NoError(t, os.MkdirAll(filepath.Join(tmpRoot, "out"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tmpRoot, "out", "models"), []byte("not a directory"), 0o644))

	model := meshkitRegistryUtils.ModelCSV{Model: "Test Model", ModelDisplayName: "Test Model"}
	err := GenerateMDStyleDocs(model, nil, nil, filepath.Join("out", "models"), filepath.Join("out", "imgs"))

	require.Error(t, err)
	assert.Equal(t, ErrGenerateModelDocsCode, meshkiterrors.GetCode(err))
	assert.Contains(t, err.Error(), "creating model directory")
	assert.Contains(t, err.Error(), "test-model")
}

func TestGenerateMDXStyleDocs(t *testing.T) {
	tmpRoot := t.TempDir()
	workDir := filepath.Join(tmpRoot, "workdir")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	t.Chdir(workDir)

	modelRelPath := filepath.Join("out", "models")
	imgRelPath := filepath.Join("out", "imgs")
	model := meshkitRegistryUtils.ModelCSV{
		Model:            "Test Model",
		ModelDisplayName: "Test Model",
		Category:         "Orchestration & Management",
		SubCategory:      "Scheduling & Orchestration",
		SVGColor:         "<svg>color</svg>",
		SVGWhite:         "<svg>white</svg>",
	}
	components := []meshkitRegistryUtils.ComponentCSV{
		{
			Component: "TestComp",
			SVGColor:  "<svg>comp-color</svg>",
			SVGWhite:  "<svg>comp-white</svg>",
		},
	}

	err := GenerateMDXStyleDocs(model, components, modelRelPath, imgRelPath)
	require.NoError(t, err)

	const expectedModelDir = "test-model"
	mdxPath := filepath.Join(tmpRoot, modelRelPath, expectedModelDir, "index.mdx")
	content, err := os.ReadFile(mdxPath)
	require.NoError(t, err)
	assert.NotEmpty(t, content)

	colorIconPath := filepath.Join(tmpRoot, imgRelPath, expectedModelDir, "icons", "color", expectedModelDir+"-color.svg")
	colorSVG, err := os.ReadFile(colorIconPath)
	require.NoError(t, err)
	assert.Equal(t, model.SVGColor, string(colorSVG))

	whiteIconPath := filepath.Join(tmpRoot, imgRelPath, expectedModelDir, "icons", "white", expectedModelDir+"-white.svg")
	whiteSVG, err := os.ReadFile(whiteIconPath)
	require.NoError(t, err)
	assert.Equal(t, model.SVGWhite, string(whiteSVG))

	// Regression check: white SVG must be stored under imgDir, never inside modelDir.
	wrongWhiteIconPath := filepath.Join(tmpRoot, modelRelPath, expectedModelDir, "icons", "white", expectedModelDir+"-white.svg")
	assert.NoFileExists(t, wrongWhiteIconPath)
}

func TestGenerateMDXStyleDocsReturnsMeshKitErrorWithPath(t *testing.T) {
	tmpRoot := t.TempDir()
	workDir := filepath.Join(tmpRoot, "workdir")
	require.NoError(t, os.MkdirAll(workDir, 0o755))
	t.Chdir(workDir)

	// A file where the icons directory should be makes creating imgDir fail.
	require.NoError(t, os.MkdirAll(filepath.Join(tmpRoot, "out"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(tmpRoot, "out", "imgs"), []byte("not a directory"), 0o644))

	model := meshkitRegistryUtils.ModelCSV{Model: "Test Model", ModelDisplayName: "Test Model"}
	err := GenerateMDXStyleDocs(model, nil, filepath.Join("out", "models"), filepath.Join("out", "imgs"))

	require.Error(t, err)
	assert.Equal(t, ErrGenerateModelDocsCode, meshkiterrors.GetCode(err))
	assert.Contains(t, err.Error(), "creating icons directory")
	assert.Contains(t, err.Error(), "test-model")
}
