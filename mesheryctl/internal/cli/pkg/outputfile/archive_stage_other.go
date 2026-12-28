//go:build !windows && !(darwin && cgo)

package outputfile

import "os"

func createArchiveStagingDir(dir string) (string, error) {
	return os.MkdirTemp(dir, ".meshery-")
}
