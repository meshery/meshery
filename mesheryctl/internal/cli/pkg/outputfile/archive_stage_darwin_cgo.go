//go:build darwin && cgo

package outputfile

import "os"

func createArchiveStagingDir(dir string) (string, error) {
	path, err := os.MkdirTemp(dir, ".meshery-")
	if err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err == nil {
		err = clearArchiveACL(f)
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
	}
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}
