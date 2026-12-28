//go:build darwin && !cgo

package outputfile

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
)

func createModelArchiveTempFile(archivePath string, mode os.FileMode) (*os.File, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return nil, err
	}
	name := fmt.Sprintf(".meshery-%x%s", token, filepath.Ext(archivePath))
	return os.OpenFile(filepath.Join(filepath.Dir(archivePath), name), os.O_RDWR|os.O_CREATE|os.O_EXCL, mode)
}

func cleanupArchiveStagingDir(_ string) {}
