package outputfile

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func checkExistingArchiveBeforeStaging(f *os.File) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil {
		return err
	}
	if info.NumberOfLinks != 1 {
		return errors.New("cannot safely replace an archive without exactly one hard link")
	}
	return nil
}
