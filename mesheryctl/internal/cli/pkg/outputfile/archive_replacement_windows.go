package outputfile

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func checkArchiveReplacement(f *os.File, info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return errors.New("cannot safely replace a non-regular archive")
	}
	var handleInfo windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &handleInfo); err != nil {
		return err
	}
	if handleInfo.NumberOfLinks != 1 {
		return errors.New("cannot safely replace an archive without exactly one hard link")
	}
	return nil
}
