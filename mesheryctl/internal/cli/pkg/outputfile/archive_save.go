package outputfile

import (
	"errors"
	"os"
	"path/filepath"

	meshkiterrors "github.com/meshery/meshkit/errors"
)

// closeArchiveTempFile is replaceable in tests to simulate a delayed write failure.
var closeArchiveTempFile = (*os.File).Close

var errArchiveAccessChanged = errors.New("archive access controls changed during replacement")

// IsMeshkitError reports whether err is a MeshKit error, directly or wrapped with %w.
func IsMeshkitError(err error) bool {
	var errV1 *meshkiterrors.Error
	var errV2 *meshkiterrors.ErrorV2
	return errors.As(err, &errV1) || errors.As(err, &errV2)
}

// StepError records which step of saving the model archive failed, so the error
// shown to the user can describe it without naming the hidden temporary file.
type StepError struct {
	Step string
	Err  error
}

func (e *StepError) Error() string { return e.Step + ": " + e.Err.Error() }

func (e *StepError) Unwrap() error { return e.Err }

// wrapStep marks err as having happened while doing step. A MeshKit error is returned
// unchanged, so it is still shown as it is.
func wrapStep(step string, err error) error {
	if err == nil {
		return nil
	}
	if IsMeshkitError(err) {
		return err
	}
	return &StepError{Step: step, Err: err}
}

// Save stages a regular-file replacement beside the destination, preserves its access controls,
// and publishes it only after writing, syncing, and closing succeed. The mode applies to new files.
func Save(archivePath string, mode os.FileMode, write func(*os.File) error) error {
	return save(archivePath, mode, write, false)
}

func WriteFile(path string, data []byte, mode os.FileMode) error {
	return save(path, mode, func(f *os.File) error {
		_, err := f.Write(data)
		return err
	}, true)
}

func save(archivePath string, mode os.FileMode, write func(*os.File) error, displayOutput bool) (err error) {
	originalPath := archivePath
	archivePath, descriptor, err := resolveArchivePath(archivePath)
	if err != nil {
		return wrapStep("resolving the archive path", err)
	}

	// renaming over a read-only archive would replace it, where writing in place was refused.
	// The error is returned as it is, not as MeshKit's ErrSavingImage, which drops it and with it
	// the "permission denied" that explains the refusal.
	pathInfo, err := os.Lstat(archivePath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if descriptor || (err == nil && !pathInfo.Mode().IsRegular()) {
		if !displayOutput {
			return errors.New("cannot safely replace a non-regular archive")
		}
		if descriptor {
			pathInfo, err = os.Stat(archivePath)
			if err != nil {
				return err
			}
		}
		return writeStream(originalPath, pathInfo, write)
	}
	if displayOutput && os.IsNotExist(err) {
		f, err := os.OpenFile(archivePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		writeErr := write(f)
		closeErr := f.Close()
		if writeErr != nil {
			return writeErr
		}
		return closeErr
	}
	f, err := openArchiveForWrite(archivePath)
	if err != nil && (displayOutput || !os.IsNotExist(err)) {
		return err
	}
	existing := err == nil
	if existing {
		defer func() { _ = f.Close() }()
		// writing in place kept the existing archive's mode; the rename would replace it
		info, statErr := f.Stat()
		if statErr != nil {
			return wrapStep("reading the existing archive", statErr)
		}
		if pathInfo == nil || !os.SameFile(pathInfo, info) {
			return errors.New("archive changed while opening it")
		}
		if err = checkArchiveReplacement(f, info); err != nil {
			return wrapStep("checking the existing archive", err)
		}
		if err = checkExistingArchiveBeforeStaging(f); err != nil {
			return wrapStep("checking the existing archive", err)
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
		return wrapStep("creating a temporary file in the output folder", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		if err != nil {
			_ = os.Remove(tmpPath)
		}
		cleanupArchiveStagingDir(tmpPath)
	}()

	if err = write(tmp); err != nil {
		return wrapStep("writing the archive", err)
	}
	if err = tmp.Sync(); err != nil {
		return wrapStep("syncing the archive", err)
	}
	var checkAccess func() error
	if existing {
		if checkAccess, err = preserveArchiveAccess(f, tmp); err != nil {
			return wrapStep("preserving the archive access controls", err)
		}
	}
	if !existing {
		if err = inheritNewArchiveAccess(tmp, archivePath); err != nil {
			return wrapStep("inheriting archive access controls", err)
		}
	}
	if err = tmp.Sync(); err != nil {
		return wrapStep("syncing the archive metadata", err)
	}
	if err = closeArchiveTempFile(tmp); err != nil {
		return wrapStep("closing the archive", err)
	}
	resolved, descriptor, err := resolveArchivePath(originalPath)
	if err != nil || descriptor || resolved != archivePath {
		return errors.New("archive path changed during replacement")
	}
	current, statErr := os.Lstat(archivePath)
	if existing {
		if statErr != nil || !os.SameFile(pathInfo, current) {
			return errors.New("archive changed during replacement")
		}
		if err = checkArchiveReplacement(f, current); err != nil {
			return wrapStep("checking the existing archive", err)
		}
		if err = checkAccess(); err != nil {
			return wrapStep("checking the existing archive", err)
		}
		// Windows does not allow replacing a file while this handle is open.
		if err = f.Close(); err != nil {
			return wrapStep("closing the existing archive", err)
		}
	} else if !os.IsNotExist(statErr) {
		return errors.New("archive appeared during replacement")
	}
	return wrapStep("replacing the archive", replaceArchive(tmpPath, archivePath, existing))
}

func writeStream(path string, info os.FileInfo, write func(*os.File) error) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer func() {
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
	}()
	current, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) {
		return errors.New("output changed while opening it")
	}
	if current.Mode().IsRegular() {
		if err := f.Truncate(0); err != nil {
			return err
		}
	}
	return write(f)
}

// maxArchiveSymlinks bounds how many symlinks resolveArchivePath follows, so a symlink loop fails
const maxArchiveSymlinks = 255

func resolveArchivePath(path string) (string, bool, error) {
	original := path
	for range maxArchiveSymlinks {
		parent, leaf := filepath.Split(path)
		if leaf == "" || leaf == "." || leaf == ".." {
			return "", false, &os.PathError{Op: "resolve", Path: original, Err: os.ErrInvalid}
		}
		if parent == "" {
			parent = "."
		}
		parent, err := filepath.EvalSymlinks(parent)
		if err != nil {
			return "", false, err
		}
		path = filepath.Join(parent, leaf)
		if isDescriptorPath(parent, leaf) {
			return path, true, nil
		}
		info, err := os.Lstat(path)
		if os.IsNotExist(err) || (err == nil && info.Mode()&os.ModeSymlink == 0) {
			return path, false, nil
		}
		if err != nil {
			return "", false, err
		}
		target, err := os.Readlink(path)
		if err != nil {
			return "", false, err
		}
		switch {
		case filepath.IsAbs(target):
			path = target
		case filepath.VolumeName(target) != "":
			return "", false, &os.PathError{Op: "resolve", Path: original, Err: os.ErrInvalid}
		case os.IsPathSeparator(target[0]):
			path = filepath.VolumeName(parent) + target
		default:
			prefix, _ := filepath.Split(path)
			path = prefix + target
		}
	}
	return "", false, &os.PathError{Op: "resolve", Path: original, Err: errors.New("too many levels of symbolic links")}
}

func isDescriptorPath(parent, leaf string) bool {
	switch parent {
	case "/dev/fd":
		return true
	case "/dev":
		return leaf == "stdin" || leaf == "stdout" || leaf == "stderr"
	}
	return isProcDescriptorDir(parent)
}
