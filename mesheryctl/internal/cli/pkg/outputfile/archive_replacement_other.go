//go:build !windows && !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly && !aix && !solaris

package outputfile

import (
	"errors"
	"os"
)

func checkArchiveReplacement(_ *os.File, info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return errors.New("cannot safely replace a non-regular archive")
	}
	return nil
}

func preserveArchiveAccess(src, dst *os.File) (func() error, error) {
	return preserveArchiveMode(src, dst)
}
