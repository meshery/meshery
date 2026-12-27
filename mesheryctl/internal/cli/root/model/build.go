package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/google/go-containerregistry/pkg/name"
	gcrv1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	meshkitOci "github.com/meshery/meshkit/models/oci"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

type cmdModelBuildFlags struct {
	Path string `json:"path" validate:"dirpath"`
}

var cmdModelBuildFlagsProvided cmdModelBuildFlags

var buildModelCmd = &cobra.Command{
	Use:   "build",
	Short: "Create an OCI-compliant package from the model files",
	Long: `Create an OCI-compliant package from the model files.
Model files are taken from [path]/[model-name]/[model-version] folder.
Expects input to be in the format scaffolded by the model init command.
When only [model-name] is provided, the model directory must contain exactly one version directory.
A version directory is a subdirectory holding model.json or model.yaml, directly or one level down.
Root-level files such as README.md, .gitignore, and LICENSE, and other subdirectories such as docs, do not affect this validation.
A path to a model directory, such as models/knative-serving, is refused as [model-name]/[model-version]; pass its parent directory with --path instead, as in: mesheryctl model build knative-serving --path models
Find more information at: https://docs.meshery.io/reference/mesheryctl/model/build`,
	Example: `
// Create an OCI-compliant package from the model files
mesheryctl model build [model-name]
mesheryctl model build [model-name]/[model-version]
    `,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
			return ErrModelBuildFromStrings(errBuildUsage)
		}
		args[0] = strings.TrimSpace(args[0])
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		{
			err := mesheryctlflags.ValidateCmdFlags(cmd, &cmdModelBuildFlagsProvided)
			if err != nil {
				return err
			}
		}

		inputParam := args[0]
		name := ""
		version := ""

		{
			parts := strings.Split(inputParam, "/")
			// input param is supposed to be [model-name] or [model-name]/[model-version]
			// since len(args) is validated to be 1 then parts will have at least one element
			if len(parts) > 2 {
				return ErrModelBuildFromStrings(errBuildUsage)
			}
			name, version = buildModelParseModelInput(inputParam)
		}

		// do not validate model name, path and version,
		// as their purpose is to combine into the folder
		// only check if they are not empty and combined folder exists

		// validate name is not empty, version could be empty
		if name == "" {
			return ErrModelBuildFromStrings(errBuildUsage)
		}

		folder := buildModelCompileFolderName(cmdModelBuildFlagsProvided.Path, name, version)
		// check the model folder, and the version folder when one is given, exist and are
		// directories: a missing folder or a file in their place is an argument mistake, so it is
		// reported with the usage rather than as a failure to read the model files
		{
			dirs := []string{buildModelCompileFolderName(cmdModelBuildFlagsProvided.Path, name, "")}
			if version != "" {
				dirs = append(dirs, folder)
			}
			for _, dir := range dirs {
				info, err := os.Stat(dir)
				if os.IsNotExist(err) {
					return ErrModelBuildFromStrings(errBuildUsage, fmt.Sprintf(errBuildFolderNotFound, dir))
				}
				if err == nil && !info.IsDir() {
					return ErrModelBuildFromStrings(errBuildUsage, fmt.Sprintf(errBuildFolderNotDirectory, dir))
				}
			}
		}

		// a path to a model directory, such as models/knative-serving, is split into
		// name "models" and version "knative-serving"; refuse it, as it would package
		// every version of the model, and point to the --path form instead
		if version != "" {
			isModelPath, err := isModelDirectory(folder, name, version)
			if err != nil {
				return ErrModelSourceRead(err)
			}
			if isModelPath {
				return ErrModelBuildFromStrings(
					errBuildUsage,
					fmt.Sprintf(
						errBuildModelPathAsVersion,
						inputParam,
						version,
						shellQuote(version),
						shellQuote(filepath.Join(cmdModelBuildFlagsProvided.Path, name)),
					),
				)
			}
		}

		// if only model name is specified then model folder must contain exactly one version directory,
		// as the whole model folder is packaged and one image holds one version
		if version == "" {
			versions, err := findModelVersionDirs(folder)
			if err != nil {
				return ErrModelSourceRead(err)
			}

			if len(versions) == 0 {
				return ErrModelBuildFromStrings(
					errBuildUsage,
					fmt.Sprintf(
						errBuildNoVersionFound,
						folder,
					),
				)
			}

			if len(versions) > 1 {
				return ErrModelBuildFromStrings(
					errBuildUsage,
					fmt.Sprintf(
						errBuildMultiVersionNotSupported,
						strings.Join(versions, ", "),
					),
				)
			}
		}

		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		// validation is done in Args and PreRunE (so args certainly has one element)
		name, version := buildModelParseModelInput(args[0])

		// validation done above that args contains exactly one argument
		folder := buildModelCompileFolderName(cmdModelBuildFlagsProvided.Path, name, version)

		utils.Log.Infof("Building meshery model from path %s", folder)

		// the root command prints a returned error with its code, so it is not logged here as well
		buildSource, cleanup, err := prepareModelBuildSource(folder)
		if err != nil {
			return ErrModelSourceRead(err)
		}
		defer cleanup()

		img, err := buildOCIImage(buildSource)
		if err != nil {
			return meshkitErrorOr(err, ErrModelBuildImage)
		}

		// Save OCI artifact into a tar file under current folder
		imageName := buildModelCompileImageName(name, version, "tar")

		utils.Log.Infof("Saving OCI artifact as %s", imageName)
		if err := saveModelArchive(img, imageName, ociRepositoryName(name)); err != nil {
			return meshkitErrorOr(err, func(err error) error {
				// the message names the archive rather than the hidden temporary file; the full
				// error, with every path, is kept for --verbose
				utils.Log.Debugf("saving the model archive %s failed: %v", imageName, err)
				return ErrModelArchiveSave(err, imageName)
			})
		}

		return nil
	},
}

func init() {
	buildModelCmd.Flags().StringVarP(&cmdModelBuildFlagsProvided.Path, "path", "p", ".", "(optional) target directory to get model from (default: current dir)")
}

// buildModelParseModelInput parses the user input into model name and version.
// The input can be `model-name` or `model-name/version`.
func buildModelParseModelInput(input string) (name, version string) {
	input = strings.TrimSpace(input)
	parts := strings.Split(input, "/")
	name = strings.TrimSpace(parts[0])
	if len(parts) > 1 {
		version = strings.TrimSpace(parts[1])
	}
	return
}

// findModelVersionDirs returns the names of the version directories in modelDir.
// Version names follow no single format (v1.24.2, 4.1.18, knative-v1.24.2), so a version is
// recognized by the model definition it holds. This leaves out directories such as docs.
func findModelVersionDirs(modelDir string) ([]string, error) {
	entries, err := os.ReadDir(modelDir)
	if err != nil {
		return nil, err
	}

	versions := []string{}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		hasDefinition, err := hasModelDefinition(filepath.Join(modelDir, entry.Name()))
		if err != nil {
			return nil, err
		}
		if hasDefinition {
			versions = append(versions, entry.Name())
		}
	}

	return versions, nil
}

// hasModelDefinition checks whether dir holds a model definition file, either directly
// (as scaffolded by model init) or one level down (as in the models directory of this repository).
func hasModelDefinition(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}

	candidates := []string{dir}
	for _, entry := range entries {
		if entry.IsDir() {
			candidates = append(candidates, filepath.Join(dir, entry.Name()))
		}
	}

	for _, candidate := range candidates {
		for _, name := range []string{"model.json", "model.yaml"} {
			info, err := os.Stat(filepath.Join(candidate, name))
			if err != nil && !os.IsNotExist(err) {
				return false, err
			}
			if err == nil && !info.IsDir() {
				return true, nil
			}
		}
	}

	return false, nil
}

// isModelDirectory reports whether versionDir, given as [model-name]/[model-version], is a model
// directory rather than a version of model name. It holds version directories, and either is not
// itself a version (as in the models directory of this repository), or its versions define a model
// named after versionDir (as scaffolded by model init). It is never one when its definitions belong
// to model name, as in a version whose definitions are nested deeper than one level.
func isModelDirectory(versionDir, name, version string) (bool, error) {
	versions, err := findModelVersionDirs(versionDir)
	if err != nil {
		return false, err
	}
	if len(versions) == 0 {
		return false, nil
	}

	declared := []string{}
	for _, v := range versions {
		names, err := declaredModelNames(filepath.Join(versionDir, v))
		if err != nil {
			return false, err
		}
		declared = append(declared, names...)
	}
	if slices.Contains(declared, name) {
		return false, nil
	}

	isVersion, err := hasModelDefinition(versionDir)
	if err != nil {
		return false, err
	}
	if !isVersion {
		return true, nil
	}

	return slices.Contains(declared, version), nil
}

// shellQuote returns s as a single word of the suggested command, quoted only when it holds
// whitespace or characters special to the shell, for the shell of the platform mesheryctl runs on.
func shellQuote(s string) string {
	return shellQuoteFor(runtime.GOOS, s)
}

// shellQuoteFor quotes s for the shells of goos. On Windows it uses double quotes, which group
// a word in cmd.exe, PowerShell and Git Bash alike and need no escaping, as Windows paths cannot
// contain a double quote; % (cmd.exe) and $ or ` (PowerShell) are still expanded inside them.
// Elsewhere it uses POSIX single quotes (sh, bash, zsh), inside which nothing is expanded.
func shellQuoteFor(goos, s string) string {
	if goos == "windows" {
		if s != "" && windowsShellSafe.MatchString(s) {
			return s
		}
		return `"` + s + `"`
	}
	if s != "" && shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// declaredModelNames returns the model names declared by the model definitions in dir, directly
// or one level down, as found by hasModelDefinition. A definition that cannot be parsed is skipped,
// as the build itself does not parse definitions.
func declaredModelNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	candidates := []string{dir}
	for _, entry := range entries {
		if entry.IsDir() {
			candidates = append(candidates, filepath.Join(dir, entry.Name()))
		}
	}

	names := []string{}
	for _, candidate := range candidates {
		for _, file := range []string{"model.json", "model.yaml"} {
			path := filepath.Join(candidate, file)
			info, err := os.Stat(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if info.IsDir() {
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}

			definition := map[string]any{}
			if file == "model.json" {
				err = json.Unmarshal(data, &definition)
			} else {
				err = yaml.Unmarshal(data, &definition)
			}
			if err != nil {
				continue
			}
			if declared, ok := definition["name"].(string); ok && declared != "" {
				names = append(names, declared)
			}
		}
	}

	return names, nil
}

func buildModelCompileFolderName(path string, name string, version string) string {
	dirParts := make([]string, 0, 3)
	if path != "" {
		dirParts = append(dirParts, path)
	}
	dirParts = append(dirParts, name)
	if version != "" {
		dirParts = append(dirParts, version)
	}
	return filepath.Join(dirParts...)
}

// buildOCIImage packages the model files into an OCI image; tests replace it to simulate failures.
var buildOCIImage = func(sourcePath string) (gcrv1.Image, error) {
	return meshkitOci.BuildImage(sourcePath)
}

// saveOCIArtifact writes the model image as an OCI archive; tests replace it to simulate failures.
var saveOCIArtifact = defaultSaveOCIArtifact

// closeArchiveTempFile is replaceable in tests to simulate a delayed write failure.
var closeArchiveTempFile = (*os.File).Close

func defaultSaveOCIArtifact(img gcrv1.Image, f *os.File, repositoryName string) error {
	ref, err := name.ParseReference(repositoryName + ":latest")
	if err != nil {
		return meshkitOci.ErrSavingImage(err)
	}
	if err := tarball.Write(ref, img, f); err != nil {
		return meshkitOci.ErrSavingImage(err)
	}
	return nil
}

// meshkitErrorOr returns err unchanged when it already is a MeshKit error, directly or wrapped
// with %w, so its own code, cause and remediation are shown once instead of being nested inside
// another MeshKit error. Any other error is passed to wrap, which gives it a code, cause and
// remediation that fit the step that failed.
func meshkitErrorOr(err error, wrap func(error) error) error {
	if isMeshkitError(err) {
		return err
	}
	return wrap(err)
}

// isMeshkitError reports whether err is a MeshKit error, directly or wrapped with %w.
func isMeshkitError(err error) bool {
	var errV1 *meshkiterrors.Error
	var errV2 *meshkiterrors.ErrorV2
	return errors.As(err, &errV1) || errors.As(err, &errV2)
}

// archiveSaveStepError records which step of saving the model archive failed, so the error
// shown to the user can describe it without naming the hidden temporary file.
type archiveSaveStepError struct {
	step string
	err  error
}

func (e *archiveSaveStepError) Error() string { return e.step + ": " + e.err.Error() }

func (e *archiveSaveStepError) Unwrap() error { return e.err }

// archiveSaveStep marks err as having happened while doing step. A MeshKit error is returned
// unchanged, so it is still shown as it is.
func archiveSaveStep(step string, err error) error {
	if err == nil {
		return nil
	}
	if isMeshkitError(err) {
		return err
	}
	return &archiveSaveStepError{step: step, err: err}
}

// describeArchiveSaveError describes err for the message of ErrModelArchiveSave, which names the
// archive itself: the path in an *os.PathError or *os.LinkError (often the hidden temporary
// file) is left out and only its Err is kept, followed by the step that failed, if known.
func describeArchiveSaveError(err error) string {
	cause := err
	step := ""
	var stepErr *archiveSaveStepError
	if errors.As(err, &stepErr) {
		cause, step = stepErr.err, stepErr.step
	}
	var pathErr *os.PathError
	var linkErr *os.LinkError
	switch {
	case errors.As(cause, &pathErr):
		cause = pathErr.Err
	case errors.As(cause, &linkErr):
		cause = linkErr.Err
	}
	if step == "" {
		return cause.Error()
	}
	return fmt.Sprintf("%s (%s)", cause, step)
}

// saveModelArchive stages an OCI archive beside the destination and publishes it after
// writing, syncing, and closing succeed. The destination is rechecked before replacement;
// concurrent path changes between that check and rename cannot be excluded.
func saveModelArchive(img gcrv1.Image, archivePath, repositoryName string) (err error) {
	return saveArchiveFile(archivePath, 0o666, func(f *os.File) error {
		return saveOCIArtifact(img, f, repositoryName)
	})
}

// saveArchiveFile writes a replacement alongside the destination before publishing it.
func saveArchiveFile(archivePath string, mode os.FileMode, write func(*os.File) error) (err error) {
	originalPath := archivePath
	archivePath, err = resolveArchivePath(archivePath)
	if err != nil {
		return archiveSaveStep("resolving the archive path", err)
	}

	// renaming over a read-only archive would replace it, where writing in place was refused.
	// The error is returned as it is, not as MeshKit's ErrSavingImage, which drops it and with it
	// the "permission denied" that explains the refusal.
	pathInfo, err := os.Lstat(archivePath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil && !pathInfo.Mode().IsRegular() {
		return errors.New("cannot safely replace a non-regular archive")
	}
	f, err := openArchiveForWrite(archivePath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	existing := err == nil
	if existing {
		defer func() { _ = f.Close() }()
		// writing in place kept the existing archive's mode; the rename would replace it
		info, statErr := f.Stat()
		if statErr != nil {
			return archiveSaveStep("reading the existing archive", statErr)
		}
		if pathInfo == nil || !os.SameFile(pathInfo, info) {
			return errors.New("archive changed while opening it")
		}
		if err = checkArchiveReplacement(info); err != nil {
			return archiveSaveStep("checking the existing archive", err)
		}
		if err = checkExistingArchiveBeforeStaging(f); err != nil {
			return archiveSaveStep("checking the existing archive", err)
		}
	}

	// A new archive gets the mode os.Create gives it. On Unix, the replacement temp file for an
	// existing archive starts at 0600 so it cannot be read through its open descriptor before the
	// existing mode is applied immediately before rename. Windows only exposes the read-only bit.
	createMode := mode
	if existing {
		createMode = 0o600
	}
	tmp, err := createModelArchiveTempFile(archivePath, createMode)
	if err != nil {
		return archiveSaveStep("creating a temporary file in the output folder", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		if err != nil {
			_ = os.Remove(tmpPath)
		}
		_ = os.Remove(filepath.Dir(tmpPath))
	}()

	if err = write(tmp); err != nil {
		return archiveSaveStep("writing the archive", err)
	}
	if err = tmp.Sync(); err != nil {
		return archiveSaveStep("syncing the archive", err)
	}
	if existing {
		if err = preserveArchiveAccess(f, tmp); err != nil {
			return archiveSaveStep("preserving the archive access controls", err)
		}
		// Windows does not allow replacing a file while this handle is open.
		if err = f.Close(); err != nil {
			return archiveSaveStep("closing the existing archive", err)
		}
	}
	if !existing {
		if err = inheritNewArchiveAccess(tmp, archivePath); err != nil {
			return archiveSaveStep("inheriting archive access controls", err)
		}
	}
	if err = tmp.Sync(); err != nil {
		return archiveSaveStep("syncing the archive metadata", err)
	}
	if err = closeArchiveTempFile(tmp); err != nil {
		return archiveSaveStep("closing the archive", err)
	}
	resolved, err := resolveArchivePath(originalPath)
	if err != nil || resolved != archivePath {
		return errors.New("archive path changed during replacement")
	}
	current, statErr := os.Lstat(archivePath)
	if existing {
		if statErr != nil || !os.SameFile(pathInfo, current) {
			return errors.New("archive changed during replacement")
		}
	} else if !os.IsNotExist(statErr) {
		return errors.New("archive appeared during replacement")
	}
	return archiveSaveStep("replacing the archive", replaceArchive(tmpPath, archivePath, existing))
}

// maxArchiveSymlinks bounds how many symlinks resolveArchivePath follows, so a symlink loop fails
const maxArchiveSymlinks = 255

// resolveArchivePath returns the file an archive at archivePath is written to: archivePath
// itself, or the file a symlink there points to. Writing the archive in place followed the
// symlink, so renaming over the symlink itself would replace it with a regular file and leave
// its target stale. For a dangling symlink it returns the missing target, which os.Create
// creates when it follows the symlink.
func resolveArchivePath(archivePath string) (string, error) {
	info, err := os.Lstat(archivePath)
	if os.IsNotExist(err) {
		return archivePath, nil
	}
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return archivePath, nil
	}

	resolved, err := filepath.EvalSymlinks(archivePath)
	if err == nil {
		return resolved, nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}

	// dangling symlink: follow the links one at a time to the missing target
	path := archivePath
	for range maxArchiveSymlinks {
		target, err := os.Readlink(path)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		info, err := os.Lstat(target)
		if os.IsNotExist(err) || (err == nil && info.Mode()&os.ModeSymlink == 0) {
			return target, nil
		}
		if err != nil {
			return "", err
		}
		path = target
	}
	return "", &os.PathError{Op: "resolve", Path: archivePath, Err: errors.New("too many levels of symbolic links")}
}

// createModelArchiveTempFile returns an open archive file with the requested mode,
// named archive with the destination extension in a private adjacent directory.
func createModelArchiveTempFile(archivePath string, mode os.FileMode) (*os.File, error) {
	dir, base := filepath.Split(archivePath)
	if dir == "" {
		dir = "."
	}
	tmpDir, err := createArchiveStagingDir(dir)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(tmpDir)
	if err != nil {
		_ = os.Remove(tmpDir)
		return nil, err
	}
	if info.Mode().Perm() != 0o700 {
		if err := os.Chmod(tmpDir, 0o700|info.Mode()&os.ModeSetgid); err != nil {
			_ = os.Remove(tmpDir)
			return nil, err
		}
		updated, err := os.Stat(tmpDir)
		if err != nil || updated.Mode()&os.ModeSetgid != info.Mode()&os.ModeSetgid {
			_ = os.Remove(tmpDir)
			if err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("staging directory lost inherited setgid")
		}
	}
	f, err := os.OpenFile(filepath.Join(tmpDir, "archive"+filepath.Ext(base)), os.O_RDWR|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		_ = os.Remove(tmpDir)
		return nil, err
	}
	return f, nil
}

func buildModelCompileImageName(name string, version string, extension string) string {
	if version != "" {
		return fmt.Sprintf(
			"%s-%s.%s",
			name,
			strings.ReplaceAll(version, ".", "-"),
			extension,
		)
	}
	return fmt.Sprintf(
		"%s.%s",
		name,
		extension,
	)
}

var (
	ociRepositoryNamePattern = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*$`)
	ociRepositoryNameInvalid = regexp.MustCompile(`[^a-z0-9]+`)
	shellSafe                = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)
	windowsShellSafe         = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./\\-]+$`)
)

const (
	ociRepositoryNameMinLength = 2
	ociRepositoryNameMaxLength = 255
)

// ociRepositoryName normalizes modelName into a valid OCI distribution
// repository name so SaveOCIArtifact succeeds when the model directory name
// contains spaces or other characters disallowed in image references.
func ociRepositoryName(modelName string) string {
	if len(modelName) >= ociRepositoryNameMinLength && len(modelName) <= ociRepositoryNameMaxLength &&
		ociRepositoryNamePattern.MatchString(modelName) {
		return modelName
	}
	sanitized := strings.Trim(ociRepositoryNameInvalid.ReplaceAllString(strings.ToLower(modelName), "-"), "-")
	if len(sanitized) > ociRepositoryNameMaxLength {
		sanitized = strings.TrimRight(sanitized[:ociRepositoryNameMaxLength], "-")
	}
	switch {
	case sanitized == "":
		return "model"
	case len(sanitized) < ociRepositoryNameMinLength:
		return sanitized + "-model"
	}
	return sanitized
}

// hasGitMetadata checks whether .git exists anywhere within src (as a file or directory).
func hasGitMetadata(src string) (bool, error) {
	hasGit := false
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" {
			hasGit = true
			if d.IsDir() {
				return fs.SkipDir
			}
		}
		return nil
	})
	return hasGit, err
}

// prepareModelBuildSource prepares a build source directory that excludes any Git repository metadata (.git).
// If no .git metadata is present, it returns the original folder with a no-op cleanup to avoid copying overhead.
// If .git metadata is present, it stages a clean copy into an isolated temporary directory outside the source tree.
func prepareModelBuildSource(folder string) (string, func(), error) {
	cleanFolder := filepath.Clean(folder)
	hasGit, err := hasGitMetadata(cleanFolder)
	if err != nil {
		return "", func() {}, err
	}
	if !hasGit {
		return cleanFolder, func() {}, nil
	}

	tmpDir, err := os.MkdirTemp("", "meshery-model-build-*")
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() {
		_ = filepath.WalkDir(tmpDir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0700)
			}
			return nil
		})
		_ = os.RemoveAll(tmpDir)
	}

	if err := copyModelExcludingGit(cleanFolder, tmpDir); err != nil {
		cleanup()
		return "", func() {}, err
	}

	return tmpDir, cleanup, nil
}

type dirPerm struct {
	path string
	perm os.FileMode
}

func isSubpathOrEqual(p, target string) bool {
	cleanTarget := filepath.Clean(target)
	cleanP := filepath.Clean(p)
	if cleanP == cleanTarget {
		return true
	}
	if cleanTarget == string(filepath.Separator) {
		return true
	}
	return strings.HasPrefix(cleanP, cleanTarget+string(filepath.Separator))
}

// copyModelExcludingGit recursively copies src into dst while omitting any .git file or directory.
func copyModelExcludingGit(src, dst string) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !srcInfo.IsDir() {
		return fmt.Errorf("source path is not a directory: %s", src)
	}

	absDst, err := filepath.Abs(dst)
	if err != nil {
		return err
	}
	realDst, err := filepath.EvalSymlinks(absDst)
	if err != nil {
		realDst = absDst
	}

	var dirsToRestore []dirPerm

	err = filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		absPath, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		// Prevent recursion if destination is inside source (e.g. TMPDIR set inside model source)
		if isSubpathOrEqual(absPath, absDst) || isSubpathOrEqual(absPath, realDst) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if realPath, err := filepath.EvalSymlinks(absPath); err == nil {
			if isSubpathOrEqual(realPath, absDst) || isSubpathOrEqual(realPath, realDst) {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
		}

		if d.Name() == ".git" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}

		relPath, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}

		if relPath == "." {
			return nil
		}

		// Prevent path traversal
		if strings.HasPrefix(relPath, "..") || filepath.IsAbs(relPath) {
			return fmt.Errorf("invalid relative path: %s", relPath)
		}

		// Ensure no path segment is ".git"
		segments := strings.Split(filepath.ToSlash(relPath), "/")
		for _, seg := range segments {
			if seg == ".git" {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
		}

		targetPath := filepath.Join(dst, relPath)

		info, err := d.Info()
		if err != nil {
			return err
		}

		if d.IsDir() {
			// Ensure owner write permission (0700) during staging so child items can be created,
			// even if the source directory has read-only permissions (e.g. 0555).
			dirsToRestore = append(dirsToRestore, dirPerm{path: targetPath, perm: info.Mode().Perm()})
			return os.MkdirAll(targetPath, info.Mode().Perm()|0700)
		}

		if d.Type()&fs.ModeSymlink != 0 {
			linkTarget, err := os.Readlink(path)
			if err != nil {
				return err
			}
			cleanTarget := filepath.Clean(linkTarget)
			targetSlash := "/" + filepath.ToSlash(cleanTarget) + "/"
			if cleanTarget == ".git" || strings.Contains(targetSlash, "/.git/") {
				return nil
			}
			return os.Symlink(linkTarget, targetPath)
		}

		if d.Type().IsRegular() {
			return copyModelFile(path, targetPath, info.Mode().Perm())
		}

		return fmt.Errorf("unsupported file type for %s: %s", path, d.Type().String())
	})
	if err != nil {
		return err
	}

	// Restore original directory permissions in reverse order (deepest directories first)
	for i := len(dirsToRestore) - 1; i >= 0; i-- {
		dp := dirsToRestore[i]
		if chmodErr := os.Chmod(dp.path, dp.perm); chmodErr != nil {
			return chmodErr
		}
	}

	return nil
}

func copyModelFile(srcFile, dstFile string, perm os.FileMode) (retErr error) {
	src, err := os.Open(srcFile)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := src.Close(); closeErr != nil {
			retErr = errors.Join(retErr, closeErr)
		}
	}()

	if err := os.MkdirAll(filepath.Dir(dstFile), 0755); err != nil {
		return err
	}

	dst, err := os.OpenFile(dstFile, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := dst.Close(); closeErr != nil {
			retErr = errors.Join(retErr, closeErr)
		}
	}()

	if _, err := io.Copy(dst, src); err != nil {
		return err
	}

	return retErr
}
