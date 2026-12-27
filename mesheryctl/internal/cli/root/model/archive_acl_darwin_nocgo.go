//go:build darwin && !cgo

package model

import (
	"errors"
	"os"
)

func checkArchiveACL(_ *os.File) error {
	return errors.New("cannot safely replace an archive without native ACL inspection (cgo disabled)")
}
