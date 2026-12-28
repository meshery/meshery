//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly && !aix && !solaris

package outputfile

import (
	"errors"
	"os"
)

func checkArchiveReplacement(info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return errors.New("cannot safely replace a non-regular archive")
	}
	return nil
}

func preserveArchiveAccess(src, dst *os.File) error {
	info, err := src.Stat()
	if err != nil {
		return err
	}
	return dst.Chmod(info.Mode().Perm())
}

func openArchiveForWrite(path string) (*os.File, error) { return os.OpenFile(path, os.O_WRONLY, 0) }
