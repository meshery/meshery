//go:build !windows

package model

import "os"

func createArchiveStagingDir(dir string) (string, error) {
	return os.MkdirTemp(dir, ".meshery-")
}
