//go:build !darwin || !cgo

package outputfile

import "os"

func inheritNewArchiveAccess(_ *os.File, _ string) error { return nil }
