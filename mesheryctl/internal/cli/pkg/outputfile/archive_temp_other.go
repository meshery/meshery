//go:build !darwin || cgo

package outputfile

import (
	"fmt"
	"os"
	"path/filepath"
)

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

func cleanupArchiveStagingDir(path string) { _ = os.Remove(filepath.Dir(path)) }
