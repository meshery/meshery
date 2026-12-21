//go:build !linux

package model

import (
	"errors"
	"os"
)

func checkArchiveReplacement(os.FileInfo) error {
	return errors.New("cannot guarantee archive access controls and hard links are preserved on this platform")
}

func preserveArchiveAccess(_, _ *os.File) error {
	return errors.New("cannot guarantee archive access controls are preserved on this platform")
}
