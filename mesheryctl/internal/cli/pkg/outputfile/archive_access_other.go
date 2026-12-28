//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly && !aix && !solaris

package outputfile

import "os"

func preserveArchiveAccess(src, dst *os.File) error {
	info, err := src.Stat()
	if err != nil {
		return err
	}
	return dst.Chmod(info.Mode().Perm())
}

func openArchiveForWrite(path string) (*os.File, error) { return os.OpenFile(path, os.O_WRONLY, 0) }
