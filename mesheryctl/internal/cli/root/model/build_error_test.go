package model

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	gcrv1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/outputfile"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkitOci "github.com/meshery/meshkit/models/oci"
	"github.com/stretchr/testify/require"
)

// requireSectionsOnce checks that each section of a MeshKit error message appears once, as it
// does when the error is not nested inside another MeshKit error.
func requireSectionsOnce(t *testing.T, err error) {
	t.Helper()
	for _, section := range []string{"Short Description:", "Probable Cause:", "Suggested Remediation:"} {
		require.Equal(t, 1, strings.Count(err.Error(), section), "%q must appear once in %q", section, err.Error())
	}
}

// skipUnlessPermissionsEnforced skips tests that rely on a file mode refusing access.
func skipUnlessPermissionsEnforced(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file permissions are not enforced in this environment")
	}
}

func TestMeshkitErrorOr(t *testing.T) {
	wrap := func(err error) error { return ErrModelBuildImage(err) }
	meshkitV1 := meshkitOci.ErrSavingImage(errors.New("disk full"))
	meshkitV2 := meshkiterrors.NewV2("meshkit-0000", meshkiterrors.Alert, []string{"short"}, []string{"long"}, []string{"cause"}, []string{"remedy"}, nil)
	wrapped := fmt.Errorf("saving archive: %w", meshkitV1)

	tests := []struct {
		Name     string
		Err      error
		Expected error
	}{
		{Name: "given a plain error then it is wrapped", Err: errors.New("boom"), Expected: ErrModelBuildImage(errors.New("boom"))},
		{Name: "given a MeshKit error then it is returned unchanged", Err: meshkitV1, Expected: meshkitV1},
		{Name: "given a MeshKit ErrorV2 then it is returned unchanged", Err: meshkitV2, Expected: meshkitV2},
		{Name: "given a MeshKit error wrapped with %w then it is returned unchanged", Err: wrapped, Expected: wrapped},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			got := meshkitErrorOr(tc.Err, wrap)
			if tc.Err == tc.Expected {
				require.Same(t, tc.Expected, got)
				return
			}
			utils.AssertMeshkitErrorsEqual(t, got, tc.Expected)
		})
	}
}

// TestModelBuildSaveErrors checks the save step returns a MeshKit error from the save as it is,
// with its own code and each section once, and wraps any other error in ErrModelArchiveSave.
func TestModelBuildSaveErrors(t *testing.T) {
	meshkitErr := meshkitOci.ErrSavingImage(errors.New("no space left on device"))
	plainErr := errors.New("no space left on device")

	tests := []struct {
		Name         string
		SaveErr      error
		Expected     error
		ExpectedCode string
	}{
		{
			Name:         "given a MeshKit error from the save when model build then it is returned unwrapped",
			SaveErr:      meshkitErr,
			Expected:     meshkitErr,
			ExpectedCode: meshkitOci.ErrSavingImageCode,
		},
		{
			Name:         "given a MeshKit error wrapped with %w from the save when model build then it is returned unwrapped",
			SaveErr:      fmt.Errorf("saving: %w", meshkitErr),
			Expected:     fmt.Errorf("saving: %w", meshkitErr),
			ExpectedCode: meshkitOci.ErrSavingImageCode,
		},
		{
			Name:         "given a plain error from the save when model build then ErrModelArchiveSave keeps its text",
			SaveErr:      plainErr,
			Expected:     ErrModelArchiveSave(outputfile.WrapStep("writing the archive", plainErr), saveTestArchiveName),
			ExpectedCode: ErrModelArchiveSaveCode,
		},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			modelsDir, _ := setupModelBuildSaveTest(t)
			saveOCIArtifact = func(gcrv1.Image, *os.File, string) error { return tc.SaveErr }
			t.Cleanup(func() { saveOCIArtifact = defaultSaveOCIArtifact })

			err := runModelBuildSave(t, modelsDir)

			require.Error(t, err)
			require.Equal(t, tc.ExpectedCode, meshkiterrors.GetCode(err))
			utils.AssertMeshkitErrorsEqual(t, err, tc.Expected)
			requireSectionsOnce(t, err)
			if tc.ExpectedCode == ErrModelArchiveSaveCode {
				require.Equal(t, "Unable to save the model archive demo.tar: no space left on device (writing the archive)", meshkiterrors.GetLDescription(err))
			}
		})
	}
}

// TestModelBuildImageErrors checks the image build step returns a MeshKit error as it is and
// wraps any other error in ErrModelBuildImage.
func TestModelBuildImageErrors(t *testing.T) {
	meshkitErr := meshkitOci.ErrCreateLayer(errors.New("file too large"))
	plainErr := errors.New("file too large")

	tests := []struct {
		Name         string
		BuildErr     error
		Expected     error
		ExpectedCode string
	}{
		{
			Name:         "given a MeshKit error from the image build when model build then it is returned unwrapped",
			BuildErr:     meshkitErr,
			Expected:     meshkitErr,
			ExpectedCode: meshkitOci.ErrCreateLayerCode,
		},
		{
			Name:         "given a plain error from the image build when model build then ErrModelBuildImage keeps its text",
			BuildErr:     plainErr,
			Expected:     ErrModelBuildImage(plainErr),
			ExpectedCode: ErrModelBuildImageCode,
		},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			modelsDir, workDir := setupModelBuildSaveTest(t)
			buildOCIImage = func(string) (gcrv1.Image, error) { return nil, tc.BuildErr }
			t.Cleanup(func() {
				buildOCIImage = func(sourcePath string) (gcrv1.Image, error) { return meshkitOci.BuildImage(sourcePath) }
			})

			err := runModelBuildSave(t, modelsDir)

			require.Error(t, err)
			require.Equal(t, tc.ExpectedCode, meshkiterrors.GetCode(err))
			utils.AssertMeshkitErrorsEqual(t, err, tc.Expected)
			requireSectionsOnce(t, err)
			require.Empty(t, dirNames(t, workDir), "no archive must be written when the image build fails")
		})
	}
}

// TestModelBuildSourceReadErrors checks that failures reading or staging the model files return
// ErrModelSourceRead with the underlying error, not ErrModelBuild and its parameter remediation.
func TestModelBuildSourceReadErrors(t *testing.T) {
	skipUnlessPermissionsEnforced(t)

	tests := []struct {
		Name string
		// Setup creates the model under modelsDir, makes part of it unreadable and returns the
		// model argument and the error the failing step returns for it
		Setup func(t *testing.T, modelsDir string) (arg string, cause error)
	}{
		{
			Name: "given an unreadable version directory when building by name then ErrModelSourceRead is returned",
			Setup: func(t *testing.T, modelsDir string) (string, error) {
				locked := filepath.Join(modelsDir, "demo", "v2.0.0")
				lockDir(t, locked)
				_, cause := findModelVersionDirs(filepath.Join(modelsDir, "demo"))
				return "demo", cause
			},
		},
		{
			Name: "given an unreadable subdirectory of the version when building a version then ErrModelSourceRead is returned",
			Setup: func(t *testing.T, modelsDir string) (string, error) {
				versionDir := filepath.Join(modelsDir, "demo", "v1.0.0")
				lockDir(t, filepath.Join(versionDir, "locked"))
				_, cause := isModelDirectory(versionDir, "demo", "v1.0.0")
				return "demo/v1.0.0", cause
			},
		},
		{
			Name: "given an unreadable file in a model with git metadata when model build then ErrModelSourceRead is returned",
			Setup: func(t *testing.T, modelsDir string) (string, error) {
				versionDir := filepath.Join(modelsDir, "demo", "v1.0.0")
				require.NoError(t, os.MkdirAll(filepath.Join(versionDir, ".git"), 0o755))
				secret := filepath.Join(versionDir, "secret.txt")
				require.NoError(t, os.WriteFile(secret, []byte("secret"), 0o000))
				_, cleanup, cause := prepareModelBuildSource(versionDir)
				cleanup()
				return "demo/v1.0.0", cause
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			modelsDir, _ := setupModelBuildSaveTest(t)
			arg, cause := tc.Setup(t, modelsDir)
			require.Error(t, cause, "the test setup must make the step fail")

			cmd := newModelBuildCommandForTest()
			t.Cleanup(func() { utils.ResetCommandFlags(buildModelCmd, t) })
			cmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))
			cmd.SetArgs([]string{"build", arg, "--path", modelsDir})
			err := cmd.Execute()

			require.Error(t, err)
			utils.AssertMeshkitErrorsEqual(t, err, ErrModelSourceRead(cause))
			require.Contains(t, meshkiterrors.GetLDescription(err), "permission denied")
			requireSectionsOnce(t, err)
		})
	}
}

// lockDir creates dir and removes all access to it for the rest of the test.
func lockDir(t *testing.T, dir string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.Chmod(dir, 0o000))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

// TestModelBuildPathNotADirectory checks that a file passed as the model or as its version, or a
// path that does not exist, is reported as an argument mistake with ErrModelBuild and its usage,
// not as a failure to read the model files.
func TestModelBuildPathNotADirectory(t *testing.T) {
	tests := []struct {
		Name string
		// Files lists the regular files to create under the models directory
		Files []string
		Arg   string
		// ExpectedError returns the expected error for the models directory
		ExpectedError func(modelsDir string) error
	}{
		{
			Name:  "given a file as the version when model build then the version is reported as not a directory",
			Files: []string{"demo/notaversion"},
			Arg:   "demo/notaversion",
			ExpectedError: func(modelsDir string) error {
				return ErrModelBuildFromStrings(errBuildUsage, fmt.Sprintf(errBuildFolderNotDirectory, filepath.Join(modelsDir, "demo", "notaversion")))
			},
		},
		{
			Name:  "given a file as the model when building by name then the model is reported as not a directory",
			Files: []string{"demo"},
			Arg:   "demo",
			ExpectedError: func(modelsDir string) error {
				return ErrModelBuildFromStrings(errBuildUsage, fmt.Sprintf(errBuildFolderNotDirectory, filepath.Join(modelsDir, "demo")))
			},
		},
		{
			Name:  "given a file as the model when building a version then the model is reported as not a directory",
			Files: []string{"demo"},
			Arg:   "demo/v1.0.0",
			ExpectedError: func(modelsDir string) error {
				return ErrModelBuildFromStrings(errBuildUsage, fmt.Sprintf(errBuildFolderNotDirectory, filepath.Join(modelsDir, "demo")))
			},
		},
		{
			Name: "given a nonexistent model when model build then the folder is reported as not found",
			Arg:  "nosuch",
			ExpectedError: func(modelsDir string) error {
				return ErrModelBuildFromStrings(errBuildUsage, fmt.Sprintf(errBuildFolderNotFound, filepath.Join(modelsDir, "nosuch")))
			},
		},
		{
			Name: "given a nonexistent model and version when model build then the model folder is reported as not found",
			Arg:  "nosuch/v1.0.0",
			ExpectedError: func(modelsDir string) error {
				return ErrModelBuildFromStrings(errBuildUsage, fmt.Sprintf(errBuildFolderNotFound, filepath.Join(modelsDir, "nosuch")))
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			modelsDir := t.TempDir()
			for _, file := range tc.Files {
				path := filepath.Join(modelsDir, file)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, []byte("not a directory"), 0o644))
			}
			t.Chdir(t.TempDir())

			cmd := newModelBuildCommandForTest()
			t.Cleanup(func() { utils.ResetCommandFlags(buildModelCmd, t) })
			cmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))
			cmd.SetArgs([]string{"build", tc.Arg, "--path", modelsDir})
			err := cmd.Execute()

			require.Error(t, err)
			require.Equal(t, ErrModelBuildCode, meshkiterrors.GetCode(err))
			utils.AssertMeshkitErrorsEqual(t, err, tc.ExpectedError(modelsDir))
		})
	}
}

func TestDescribeArchiveSaveError(t *testing.T) {
	tests := []struct {
		Name     string
		Err      error
		Expected string
	}{
		{
			Name:     "given a path error then only its cause is kept",
			Err:      &os.PathError{Op: "open", Path: "demo.tar", Err: os.ErrPermission},
			Expected: "permission denied",
		},
		{
			Name:     "given a path error during a step then the temporary file is not named and the step is",
			Err:      outputfile.WrapStep("creating a temporary file in the output folder", &os.PathError{Op: "open", Path: ".demo-123.tar", Err: os.ErrPermission}),
			Expected: "permission denied (creating a temporary file in the output folder)",
		},
		{
			Name:     "given a failed rename then only its cause and the step are kept",
			Err:      outputfile.WrapStep("replacing the archive", &os.LinkError{Op: "rename", Old: ".demo-123.tar", New: "demo.tar", Err: errors.New("file exists")}),
			Expected: "file exists (replacing the archive)",
		},
		{
			Name:     "given a plain error during a step then it is kept with the step",
			Err:      outputfile.WrapStep("writing the archive", errors.New("no space left on device")),
			Expected: "no space left on device (writing the archive)",
		},
		{
			Name:     "given a plain error then it is kept as it is",
			Err:      errors.New("no space left on device"),
			Expected: "no space left on device",
		},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			require.Equal(t, tc.Expected, describeArchiveSaveError(tc.Err))
		})
	}
}

func TestArchiveSaveStepKeepsMeshkitErrors(t *testing.T) {
	meshkitErr := meshkitOci.ErrSavingImage(errors.New("no space left on device"))
	require.Same(t, meshkitErr, outputfile.WrapStep("writing the archive", meshkitErr))
	require.NoError(t, outputfile.WrapStep("writing the archive", nil))
}
