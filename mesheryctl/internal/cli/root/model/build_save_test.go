package model

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fluxcd/pkg/tar"
	gcrv1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/google/go-containerregistry/pkg/v1/validate"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/require"
)

const (
	saveTestArchiveName     = "demo.tar"
	saveTestExistingArchive = "archive from an earlier successful build"
)

// setupModelBuildSaveTest creates a one-version model named demo and makes a fresh directory the
// working directory, where model build writes the archive. It returns both directories.
func setupModelBuildSaveTest(t *testing.T) (modelsDir, workDir string) {
	t.Helper()
	modelsDir = t.TempDir()
	definition := filepath.Join(modelsDir, "demo", "v1.0.0", "model.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(definition), 0o755))
	require.NoError(t, os.WriteFile(definition, []byte(`{"name": "demo", "version": "v1.0.0"}`), 0o644))

	workDir = t.TempDir()
	t.Chdir(workDir)
	return modelsDir, workDir
}

// runModelBuildSave runs model build for the demo model in modelsDir.
func runModelBuildSave(t *testing.T, modelsDir string) error {
	t.Helper()
	cmd := newModelBuildCommandForTest()
	t.Cleanup(func() { utils.ResetCommandFlags(buildModelCmd, t) })
	cmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))
	cmd.SetArgs([]string{"build", "demo", "--path", modelsDir})
	return cmd.Execute()
}

// dirNames returns the names of the entries in dir, hidden ones included.
func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// requireValidArchive checks path holds a valid OCI image of the demo model.
func requireValidArchive(t *testing.T, path string) {
	t.Helper()
	extractDir := t.TempDir()
	img, err := tarball.ImageFromPath(path, nil)
	require.NoError(t, err)
	require.NoError(t, validate.Image(img), "archive must be a valid OCI image")
	layers, err := img.Layers()
	require.NoError(t, err)
	require.NotEmpty(t, layers)
	blob, err := layers[0].Compressed()
	require.NoError(t, err)
	defer func() { require.NoError(t, blob.Close()) }()
	require.NoError(t, tar.Untar(blob, extractDir, tar.WithMaxUntarSize(-1), tar.WithSkipSymlinks()))
	require.FileExists(t, filepath.Join(extractDir, "v1.0.0", "model.json"))
}

// TestModelBuildSaveArchive covers how model build saves the archive. It used to write
// straight to the final file, so a failed save left a partial archive behind and truncated
// any archive from an earlier build.
func writeArchiveTestBytes(f *os.File, data []byte) error {
	_, err := f.Write(data)
	return err
}

func TestModelBuildSaveArchive(t *testing.T) {
	errSave := errors.New("simulated save failure")

	// failAfterWriting writes part of the archive and then fails, as when the disk fills up
	failAfterWriting := func(_ gcrv1.Image, f *os.File, _ string) error {
		if err := writeArchiveTestBytes(f, []byte("partial archive")); err != nil {
			return err
		}
		return errSave
	}

	// blockRename writes the archive and then puts a non-empty directory in the archive's
	// place, so the save succeeds and the temporary file exists but the rename onto
	// demo.tar fails
	tempFileWritten := false
	blockRename := func(_ gcrv1.Image, f *os.File, _ string) error {
		path := f.Name()
		if err := writeArchiveTestBytes(f, []byte("complete archive")); err != nil {
			return err
		}
		tempFileWritten = true
		dir := filepath.Dir(filepath.Dir(path))
		if noCGOArchiveDarwin {
			dir = filepath.Dir(path)
		}
		return os.MkdirAll(filepath.Join(dir, saveTestArchiveName, "keep"), 0o755)
	}

	tests := []struct {
		Name string
		// Existing is what the working directory holds before the build: "file" for an
		// archive from an earlier build, or empty for nothing
		Existing string
		// RenameFails marks the case where the rename onto the archive fails; its error text
		// depends on the platform, so only the error code is compared
		RenameFails bool
		// Save replaces the archive save; nil uses meshkitOci.SaveOCIArtifact
		Save func(gcrv1.Image, *os.File, string) error
		// ExpectedError is the expected error; nil if the build must succeed
		ExpectedError error
		// ExpectedFiles lists the names left in the working directory
		ExpectedFiles []string
	}{
		{
			Name:          "given failing save and existing archive when model build then existing archive is unchanged and no temporary file is left",
			Existing:      "file",
			Save:          failAfterWriting,
			ExpectedError: ErrModelArchiveSave(archiveSaveStep("writing the archive", errSave), saveTestArchiveName),
			ExpectedFiles: []string{saveTestArchiveName},
		},
		{
			Name:          "given failing save and no existing archive when model build then no archive or temporary file is left",
			Save:          failAfterWriting,
			ExpectedError: ErrModelArchiveSave(archiveSaveStep("writing the archive", errSave), saveTestArchiveName),
			ExpectedFiles: []string{},
		},
		{
			Name:          "given rename that fails when model build then no temporary file is left",
			Save:          blockRename,
			RenameFails:   true,
			ExpectedError: ErrModelArchiveSave(archiveSaveStep("replacing the archive", errors.New("rename fails")), saveTestArchiveName),
			ExpectedFiles: []string{saveTestArchiveName},
		},
		{
			Name:          "given successful save and existing archive when model build then archive is replaced",
			Existing:      "file",
			ExpectedFiles: []string{saveTestArchiveName},
		},
		{
			Name:          "given successful save when model build then archive is written",
			ExpectedFiles: []string{saveTestArchiveName},
		},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			modelsDir, workDir := setupModelBuildSaveTest(t)
			archivePath := filepath.Join(workDir, saveTestArchiveName)
			switch tc.Existing {
			case "file":
				require.NoError(t, os.WriteFile(archivePath, []byte(saveTestExistingArchive), 0o644))
			}

			if tc.Save != nil {
				saveOCIArtifact = tc.Save
				t.Cleanup(func() { saveOCIArtifact = defaultSaveOCIArtifact })
			}

			err := runModelBuildSave(t, modelsDir)

			require.Equal(t, tc.ExpectedFiles, dirNames(t, workDir), "no partial archive or temporary file must be left in the working directory")

			if refusesArchiveReplacement() && tc.Existing == "file" {
				require.ErrorContains(t, err, archiveRefusalMessage())
				content, readErr := os.ReadFile(archivePath)
				require.NoError(t, readErr)
				require.Equal(t, saveTestExistingArchive, string(content))
				return
			}

			if tc.ExpectedError != nil {
				require.Error(t, err)
				if tc.RenameFails {
					require.True(t, tempFileWritten, "the temporary file must be written before the rename")
					require.Equal(t, ErrModelArchiveSaveCode, meshkiterrors.GetCode(err))
					require.DirExists(t, filepath.Join(archivePath, "keep"))
				} else {
					utils.AssertMeshkitErrorsEqual(t, err, tc.ExpectedError)
				}
				if tc.Existing == "file" {
					content, readErr := os.ReadFile(archivePath)
					require.NoError(t, readErr)
					require.Equal(t, saveTestExistingArchive, string(content), "existing archive must be unchanged")
				}
				return
			}

			require.NoError(t, err)
			requireValidArchive(t, archivePath)
		})
	}
}

// TestModelBuildSaveArchiveSymlink checks a symlinked archive is updated through the symlink,
// as when the archive was written in place, instead of the symlink being replaced by a file.
func TestModelBuildSaveArchiveSymlink(t *testing.T) {
	tests := []struct {
		Name string
		// Links maps each symlink to create in the working directory to its target
		Links map[string]string
		// ExistingTarget writes an archive from an earlier build to target/demo.tar
		ExistingTarget bool
	}{
		{
			Name:           "given symlink to existing archive when model build then symlink is kept and its target updated",
			Links:          map[string]string{saveTestArchiveName: filepath.Join("target", saveTestArchiveName)},
			ExistingTarget: true,
		},
		{
			Name:  "given dangling symlink when model build then symlink is kept and its target created",
			Links: map[string]string{saveTestArchiveName: filepath.Join("target", saveTestArchiveName)},
		},
		{
			Name: "given dangling symlink to another symlink when model build then both are kept and the final target created",
			Links: map[string]string{
				saveTestArchiveName:                 filepath.Join("target", "link.tar"),
				filepath.Join("target", "link.tar"): filepath.Join("target", saveTestArchiveName),
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			modelsDir, workDir := setupModelBuildSaveTest(t)
			targetDir := filepath.Join(workDir, "target")
			require.NoError(t, os.MkdirAll(targetDir, 0o755))
			targetPath := filepath.Join(targetDir, saveTestArchiveName)
			if tc.ExistingTarget {
				require.NoError(t, os.WriteFile(targetPath, []byte(saveTestExistingArchive), 0o644))
			}
			for link, target := range tc.Links {
				// a relative target is relative to the directory holding the symlink
				rel, err := filepath.Rel(filepath.Dir(filepath.Join(workDir, link)), filepath.Join(workDir, target))
				require.NoError(t, err)
				if err := os.Symlink(rel, filepath.Join(workDir, link)); err != nil {
					t.Skipf("symlinks are not available: %v", err)
				}
			}

			err := runModelBuildSave(t, modelsDir)
			if refusesArchiveReplacement() && tc.ExistingTarget {
				require.ErrorContains(t, err, archiveRefusalMessage())
				content, readErr := os.ReadFile(targetPath)
				require.NoError(t, readErr)
				require.Equal(t, saveTestExistingArchive, string(content))
			} else {
				require.NoError(t, err)
				requireValidArchive(t, targetPath)
			}

			for link := range tc.Links {
				info, err := os.Lstat(filepath.Join(workDir, link))
				require.NoError(t, err)
				require.NotZero(t, info.Mode()&os.ModeSymlink, "%s must still be a symlink", link)
			}

			expectedTargetFiles := []string{saveTestArchiveName}
			if len(tc.Links) > 1 {
				expectedTargetFiles = []string{saveTestArchiveName, "link.tar"}
			}
			require.Equal(t, []string{saveTestArchiveName, "target"}, dirNames(t, workDir), "no temporary file must be left")
			require.Equal(t, expectedTargetFiles, dirNames(t, targetDir), "no temporary file must be left")
		})
	}
}

// TestModelBuildSaveArchiveReadOnly checks an existing archive that cannot be written is
// refused, as when the archive was written in place, instead of being replaced by the rename,
// and that the error names the archive, keeps "permission denied" (which MeshKit's
// ErrSavingImage drops) and shows each section once.
func TestModelBuildSaveArchiveReadOnly(t *testing.T) {
	skipUnlessPermissionsEnforced(t)

	modelsDir, workDir := setupModelBuildSaveTest(t)
	archivePath := filepath.Join(workDir, saveTestArchiveName)
	require.NoError(t, os.WriteFile(archivePath, []byte(saveTestExistingArchive), 0o644))
	require.NoError(t, os.Chmod(archivePath, 0o444))
	t.Cleanup(func() { _ = os.Chmod(archivePath, 0o644) })

	// the error opening the archive for writing, as when it was written in place
	_, openErr := os.OpenFile(saveTestArchiveName, os.O_WRONLY, 0)
	require.Error(t, openErr)

	err := runModelBuildSave(t, modelsDir)

	require.Error(t, err)
	utils.AssertMeshkitErrorsEqual(t, err, ErrModelArchiveSave(openErr, saveTestArchiveName))
	require.Equal(t, "Unable to save the model archive demo.tar: permission denied", meshkiterrors.GetLDescription(err))
	requireSectionsOnce(t, err)
	content, readErr := os.ReadFile(archivePath)
	require.NoError(t, readErr)
	require.Equal(t, saveTestExistingArchive, string(content), "read-only archive must be unchanged")
	require.Equal(t, []string{saveTestArchiveName}, dirNames(t, workDir), "no temporary file must be left")
}

// TestModelBuildSaveArchiveOutputFolderNotWritable checks that when the temporary file cannot be
// created, the error names the archive rather than the temporary file, says which step failed,
// and leaves no file behind.
func TestModelBuildSaveArchiveOutputFolderNotWritable(t *testing.T) {
	skipUnlessPermissionsEnforced(t)

	modelsDir, workDir := setupModelBuildSaveTest(t)
	require.NoError(t, os.Chmod(workDir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(workDir, 0o755) })

	err := runModelBuildSave(t, modelsDir)

	require.Error(t, err)
	require.Equal(t, ErrModelArchiveSaveCode, meshkiterrors.GetCode(err))
	require.Equal(t, "Unable to save the model archive demo.tar: permission denied (creating a temporary file in the output folder)", meshkiterrors.GetLDescription(err))
	require.NotContains(t, err.Error(), ".demo-", "the hidden temporary file must not be named")
	requireSectionsOnce(t, err)
	require.Empty(t, dirNames(t, workDir), "no archive or temporary file must be left")
}

// TestSaveModelArchiveFolderPart checks the temporary file is created in the archive's own
// directory when the archive path has a directory part, and nothing is left behind.
func TestSaveModelArchiveFolderPart(t *testing.T) {
	errSave := errors.New("simulated save failure")

	tests := []struct {
		Name          string
		SaveError     error
		ExpectedFiles []string
	}{
		{Name: "given archive path with directory part and successful save then archive is written there", ExpectedFiles: []string{saveTestArchiveName}},
		{Name: "given archive path with directory part and failing save then nothing is left", SaveError: errSave, ExpectedFiles: []string{}},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			outDir := filepath.Join("out", "sub")
			require.NoError(t, os.MkdirAll(outDir, 0o755))

			var savedTo string
			saveOCIArtifact = func(_ gcrv1.Image, f *os.File, _ string) error {
				path := f.Name()
				savedTo = path
				if err := writeArchiveTestBytes(f, []byte("archive")); err != nil {
					return err
				}
				return tc.SaveError
			}
			t.Cleanup(func() { saveOCIArtifact = defaultSaveOCIArtifact })

			err := saveModelArchive(nil, filepath.Join(outDir, saveTestArchiveName), "demo")

			if noCGOArchiveDarwin {
				require.Equal(t, outDir, filepath.Dir(savedTo))
				require.True(t, strings.HasPrefix(filepath.Base(savedTo), ".meshery-"))
			} else {
				require.Equal(t, outDir, filepath.Dir(filepath.Dir(savedTo)), "temporary file must be in the archive's directory")
				require.True(t, strings.HasPrefix(filepath.Base(filepath.Dir(savedTo)), ".meshery-"), "temporary file must be hidden: %s", savedTo)
			}
			require.ErrorIs(t, err, tc.SaveError)
			require.Equal(t, tc.ExpectedFiles, dirNames(t, outDir))
			require.Equal(t, []string{"sub"}, dirNames(t, "out"))
		})
	}
}

// TestCreateModelArchiveTempFileMode checks the temporary file has its mode from the moment it
// is created. Permissions are checked when a file is opened, so a file created wider and narrowed
// afterwards stays readable through a descriptor opened in between.
func TestCreateModelArchiveTempFileMode(t *testing.T) {
	reference := filepath.Join(t.TempDir(), "reference.tar")
	f, err := os.Create(reference)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	referenceInfo, err := os.Stat(reference)
	require.NoError(t, err)

	tests := []struct {
		Name         string
		Mode         os.FileMode
		ExpectedMode os.FileMode
	}{
		{
			Name:         "given mode 0666 when creating the temporary file then it gets the os.Create mode",
			Mode:         0o666,
			ExpectedMode: referenceInfo.Mode().Perm(),
		},
		{
			Name:         "given mode 0600 when creating the temporary file then it is created at 0600",
			Mode:         0o600,
			ExpectedMode: 0o600,
		},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			if tc.Mode != 0o666 && runtime.GOOS == "windows" {
				t.Skip("Windows file modes only carry the read-only flag")
			}
			dir := t.TempDir()

			file, err := createModelArchiveTempFile(filepath.Join(dir, saveTestArchiveName), tc.Mode)

			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, file.Close()) })
			path := file.Name()
			info, err := os.Stat(path)
			require.NoError(t, err)
			require.Equal(t, tc.ExpectedMode, info.Mode().Perm())
			if noCGOArchiveDarwin {
				require.Equal(t, dir, filepath.Dir(path))
				require.True(t, strings.HasPrefix(filepath.Base(path), ".meshery-"))
			} else {
				require.Equal(t, dir, filepath.Dir(filepath.Dir(path)))
				require.True(t, strings.HasPrefix(filepath.Base(filepath.Dir(path)), ".meshery-"), "temporary file must be hidden: %s", path)
			}
		})
	}
}

// TestModelBuildSaveArchiveMode checks the archive gets the mode it got when it was written in
// place: a new archive that of a file created by os.Create, 0666 before the umask, and an
// existing archive its own mode, which the rename would otherwise replace. While the save is
// writing, the temporary file replacing an existing archive must be no more readable than 0600.
func TestModelBuildSaveArchiveMode(t *testing.T) {
	reference := filepath.Join(t.TempDir(), "reference.tar")
	f, err := os.Create(reference)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	referenceInfo, err := os.Stat(reference)
	require.NoError(t, err)

	tests := []struct {
		Name string
		// ExistingMode is the mode of an archive from an earlier build; 0 for no archive
		ExistingMode os.FileMode
		// ExpectedSaveMode is the temporary file's mode while the archive is written to it
		ExpectedSaveMode os.FileMode
		ExpectedMode     os.FileMode
	}{
		{
			Name:             "given no existing archive when model build then archive gets the os.Create mode",
			ExpectedSaveMode: referenceInfo.Mode().Perm(),
			ExpectedMode:     referenceInfo.Mode().Perm(),
		},
		{
			Name:             "given existing 0600 archive when model build then it is written at 0600 and keeps 0600",
			ExistingMode:     0o600,
			ExpectedSaveMode: 0o600,
			ExpectedMode:     0o600,
		},
		{
			Name:             "given existing 0640 archive when model build then it is written at 0600 and keeps 0640",
			ExistingMode:     0o640,
			ExpectedSaveMode: 0o600,
			ExpectedMode:     0o640,
		},
	}
	if runtime.GOOS == "windows" {
		// Windows exposes only the read-only mode bit. Exercise an existing
		// writable archive and assert the mode Windows reports for writable files.
		windowsMode := referenceInfo.Mode().Perm()
		tests = []struct {
			Name             string
			ExistingMode     os.FileMode
			ExpectedSaveMode os.FileMode
			ExpectedMode     os.FileMode
		}{
			{
				Name:             "given no existing archive then Windows creates a writable archive",
				ExpectedSaveMode: windowsMode,
				ExpectedMode:     windowsMode,
			},
			{
				Name:             "given existing writable archive then Windows replaces it successfully",
				ExistingMode:     0o660,
				ExpectedSaveMode: windowsMode,
				ExpectedMode:     windowsMode,
			},
		}
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			modelsDir, workDir := setupModelBuildSaveTest(t)
			archivePath := filepath.Join(workDir, saveTestArchiveName)
			if tc.ExistingMode != 0 {
				require.NoError(t, os.WriteFile(archivePath, []byte(saveTestExistingArchive), 0o644))
				// chmod, unlike WriteFile, is not limited by the umask
				require.NoError(t, os.Chmod(archivePath, tc.ExistingMode))
			}

			// record the temporary file's mode before and after the real save writes to it
			var saveModes []os.FileMode
			recordMode := func(path string) {
				info, err := os.Stat(path)
				require.NoError(t, err)
				saveModes = append(saveModes, info.Mode().Perm())
			}
			saveOCIArtifact = func(img gcrv1.Image, f *os.File, repositoryName string) error {
				recordMode(f.Name())
				err := defaultSaveOCIArtifact(img, f, repositoryName)
				recordMode(f.Name())
				return err
			}
			t.Cleanup(func() { saveOCIArtifact = defaultSaveOCIArtifact })

			err := runModelBuildSave(t, modelsDir)

			if refusesArchiveReplacement() && tc.ExistingMode != 0 {
				require.ErrorContains(t, err, archiveRefusalMessage())
				content, readErr := os.ReadFile(archivePath)
				require.NoError(t, readErr)
				require.Equal(t, saveTestExistingArchive, string(content))
				return
			}
			require.NoError(t, err)
			require.Equal(t, []os.FileMode{tc.ExpectedSaveMode, tc.ExpectedSaveMode}, saveModes, "temporary file mode while the archive is written")

			info, err := os.Stat(archivePath)
			require.NoError(t, err)
			require.Equal(t, tc.ExpectedMode, info.Mode().Perm())
			requireValidArchive(t, archivePath)
		})
	}
}
