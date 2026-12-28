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

func preserveArchiveAccess(src, dst *os.File) (func() error, error) {
	checkMode, err := preserveArchiveMode(src, dst)
	if err != nil {
		return nil, err
	}
	stagedOwner, err := archiveOwner(dst)
	if err != nil {
		return nil, err
	}
	return func() error {
		if err := checkMode(); err != nil {
			return err
		}
		owner, err := archiveOwner(src)
		if err != nil {
			return err
		}
		if !owner.Equals(stagedOwner) {
			return errors.New("cannot preserve archive owner")
		}
		return nil
	}, nil
}

func archiveOwner(f *os.File) (*windows.SID, error) {
	sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return nil, err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return nil, err
	}
	if owner == nil || !owner.IsValid() {
		return nil, errors.New("cannot determine archive owner")
	}
	return owner, nil
}
