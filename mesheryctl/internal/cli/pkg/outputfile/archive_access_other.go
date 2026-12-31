//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly && !aix && !solaris

package outputfile

import "os"

func preserveArchiveMode(src, dst *os.File) (func() error, error) {
	info, err := src.Stat()
	if err != nil {
		return nil, err
	}
	mode := info.Mode().Perm()
	if err := dst.Chmod(mode); err != nil {
		return nil, err
	}
	return func() error {
		current, err := src.Stat()
		if err != nil {
			return err
		}
		if mode != current.Mode().Perm() {
			return errArchiveAccessChanged
		}
		return nil
	}, nil
}

func openArchiveForWrite(path string) (*os.File, error) { return os.OpenFile(path, os.O_WRONLY, 0) }
