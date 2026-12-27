//go:build !darwin || !cgo

package model

import "os"

func inheritNewArchiveAccess(_ *os.File, _ string) error { return nil }
