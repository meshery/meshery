//go:build !darwin

package model

import "os"

func checkExistingArchiveBeforeStaging(_ *os.File) error { return nil }
