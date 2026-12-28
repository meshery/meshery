package model

import (
	"errors"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"os"
	"path/filepath"
)

// closeArchiveTempFile is replaceable in tests to simulate a delayed write failure.
var closeArchiveTempFile = (*os.File).Close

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
		cleanupArchiveStagingDir(tmpPath)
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
