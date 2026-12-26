//go:build !windows

package model

import "os"

func replaceArchive(staged, destination string, existing bool) error {
	return os.Rename(staged, destination)
}
