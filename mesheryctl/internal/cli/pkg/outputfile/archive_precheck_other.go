//go:build !windows && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly && !aix && !solaris

package outputfile

import "os"

func checkExistingArchiveBeforeStaging(_ *os.File) error { return nil }
