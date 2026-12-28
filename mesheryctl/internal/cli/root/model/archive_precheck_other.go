//go:build !darwin && !freebsd && !openbsd && !netbsd && !dragonfly && !aix && !solaris

package model

import "os"

func checkExistingArchiveBeforeStaging(_ *os.File) error { return nil }
