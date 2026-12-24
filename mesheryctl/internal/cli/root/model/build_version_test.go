package model

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitOci "github.com/meshery/meshkit/models/oci"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"
)

// newModelBuildCommandForTest builds a throwaway `mesheryctl model` command with
// a fresh build subcommand attached.
func newModelBuildCommandForTest() *cobra.Command {
	buildCmd := &cobra.Command{
		Use:     buildModelCmd.Use,
		Args:    buildModelCmd.Args,
		PreRunE: buildModelCmd.PreRunE,
		RunE:    buildModelCmd.RunE,
	}
	buildModelCmd.Flags().VisitAll(func(flag *pflag.Flag) {
		buildCmd.Flags().AddFlag(flag)
	})
	mesheryctlflags.InitValidators(buildCmd)

	cmd := &cobra.Command{Use: ModelCmd.Use}
	cmd.AddCommand(buildCmd)
	return cmd
}

// TestModelBuildVersionDirectories covers how model build recognizes version directories.
// Counting only v-prefixed names rejected models such as aad-pod-identity (4.1.18) and
// packaged every version of models such as knative-serving into one archive.
func TestModelBuildVersionDirectories(t *testing.T) {
	const (
		modelName       = "test-model"
		modelDefinition = `{"schemaVersion": "models.meshery.io/v1beta2", "name": "test-model", "version": "v1.0.0"}`
	)

	tests := []struct {
		Name string
		// Files to create under the model directory
		Files []string
		// Arg is the build argument
		Arg string
		// ExpectedFile is the only file written to the working directory, empty if an error is expected
		ExpectedFile string
		// ExpectedContent is a path that must exist in the archive
		ExpectedContent string
		// ExpectedError returns the expected error for the given model directory
		ExpectedError func(modelDir string) error
	}{
		{
			Name:            "given name only and one version without leading v when model build then model is built",
			Files:           []string{"4.1.18/model.json"},
			Arg:             modelName,
			ExpectedFile:    "test-model.tar",
			ExpectedContent: "4.1.18/model.json",
		},
		{
			Name:            "given name only and one version with leading v when model build then model is built",
			Files:           []string{"v1.0.0/model.json"},
			Arg:             modelName,
			ExpectedFile:    "test-model.tar",
			ExpectedContent: "v1.0.0/model.json",
		},
		{
			Name:            "given name only and version with yaml definition when model build then model is built",
			Files:           []string{"4.1.18/model.yaml"},
			Arg:             modelName,
			ExpectedFile:    "test-model.tar",
			ExpectedContent: "4.1.18/model.yaml",
		},
		{
			Name:            "given name only and definition one level down when model build then model is built",
			Files:           []string{"4.1.18/v1.0.0/model.json"},
			Arg:             modelName,
			ExpectedFile:    "test-model.tar",
			ExpectedContent: "4.1.18/v1.0.0/model.json",
		},
		{
			Name:            "given name only and docs directory next to version when model build then model is built",
			Files:           []string{"v1.0.0/model.json", "docs/guide.md"},
			Arg:             modelName,
			ExpectedFile:    "test-model.tar",
			ExpectedContent: "docs/guide.md",
		},
		{
			Name:            "given name only and .git directory next to version when model build then model is built",
			Files:           []string{"v1.0.0/model.json", ".git/config"},
			Arg:             modelName,
			ExpectedFile:    "test-model.tar",
			ExpectedContent: "v1.0.0/model.json",
		},
		{
			Name:  "given name only and two versions when model build then throw error",
			Files: []string{"1.18.1/model.json", "v1.24.2/model.json"},
			Arg:   modelName,
			ExpectedError: func(string) error {
				return ErrModelBuildFromStrings(errBuildUsage, fmt.Sprintf(errBuildMultiVersionNotSupported, "1.18.1, v1.24.2"))
			},
		},
		{
			Name:  "given name only and two versions with definitions one level down when model build then throw error",
			Files: []string{"knative-v1.24.2/v1.0.0/model.json", "v1.24.2/v1.0.0/model.json"},
			Arg:   modelName,
			ExpectedError: func(string) error {
				return ErrModelBuildFromStrings(errBuildUsage, fmt.Sprintf(errBuildMultiVersionNotSupported, "knative-v1.24.2, v1.24.2"))
			},
		},
		{
			Name:  "given name only and docs directory without version when model build then throw error",
			Files: []string{"docs/guide.md"},
			Arg:   modelName,
			ExpectedError: func(modelDir string) error {
				return ErrModelBuildFromStrings(errBuildUsage, fmt.Sprintf(errBuildNoVersionFound, modelDir))
			},
		},
		{
			Name:            "given name and version when model build then only that version is built",
			Files:           []string{"4.1.18/model.json", "v5.0.0/model.json"},
			Arg:             modelName + "/4.1.18",
			ExpectedFile:    "test-model-4.1.18.tar",
			ExpectedContent: "model.json",
		},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			modelsDir := t.TempDir()
			modelDir := filepath.Join(modelsDir, modelName)
			for _, file := range tc.Files {
				path := filepath.Join(modelDir, file)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, []byte(modelDefinition), 0o644))
			}

			// archives are written to the working directory
			workDir := t.TempDir()
			t.Chdir(workDir)

			cmd := newModelBuildCommandForTest()
			defer utils.ResetCommandFlags(buildModelCmd, t)
			cmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))
			cmd.SetArgs([]string{"build", tc.Arg, "--path", modelsDir})
			err := cmd.Execute()

			written, readErr := os.ReadDir(workDir)
			require.NoError(t, readErr)

			if tc.ExpectedError != nil {
				require.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tc.ExpectedError(modelDir))
				require.Empty(t, written, "no archive must be written when the build is refused")
				return
			}

			require.NoError(t, err)
			require.Len(t, written, 1)
			require.Equal(t, tc.ExpectedFile, written[0].Name())

			extractDir := t.TempDir()
			require.NoError(t, meshkitOci.UnCompressOCIArtifact(tc.ExpectedFile, extractDir))
			require.FileExists(t, filepath.Join(extractDir, tc.ExpectedContent))
		})
	}
}

func TestFindModelVersionDirsReturnsReadErrors(t *testing.T) {
	dir := t.TempDir()
	regularFile := filepath.Join(dir, "not-a-directory")
	require.NoError(t, os.WriteFile(regularFile, []byte("regular file"), 0o644))

	tests := []struct {
		Name string
		Path string
	}{
		{Name: "given missing model directory then return error", Path: filepath.Join(dir, "missing")},
		{Name: "given regular file as model directory then return error", Path: regularFile},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			_, err := findModelVersionDirs(tc.Path)
			require.Error(t, err)

			_, err = hasModelDefinition(tc.Path)
			require.Error(t, err)
		})
	}
}
