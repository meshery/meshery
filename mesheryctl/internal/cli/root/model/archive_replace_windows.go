package model

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var replaceFileW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW").Call

func replaceArchive(staged, destination string, existing bool) error {
	if !existing {
		if err := inheritArchiveDACL(staged, destination); err != nil {
			return err
		}
		return os.Rename(staged, destination)
	}
	backup := filepath.Join(filepath.Dir(staged), "backup")
	destPtr, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	stagePtr, err := windows.UTF16PtrFromString(staged)
	if err != nil {
		return err
	}
	backupPtr, err := windows.UTF16PtrFromString(backup)
	if err != nil {
		return err
	}
	r, _, callErr := replaceFileW(uintptr(unsafe.Pointer(destPtr)), uintptr(unsafe.Pointer(stagePtr)), uintptr(unsafe.Pointer(backupPtr)), 0, 0, 0)
	if r != 0 {
		if err := os.Remove(backup); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not remove archive backup at %s: %v\n", backup, err)
		}
		return nil
	}
	if callErr == syscall.Errno(1177) {
		if restoreErr := os.Rename(backup, destination); restoreErr != nil {
			return fmt.Errorf("replace failed: %w; restore failed: %v; backup retained at %s", callErr, restoreErr, backup)
		}
	}
	return callErr
}

func inheritArchiveDACL(staged, destination string) error {
	probe, err := os.CreateTemp(filepath.Dir(destination), ".meshery-acl-*")
	if err != nil {
		return err
	}
	probePath := probe.Name()
	defer os.Remove(probePath)
	if err := probe.Close(); err != nil {
		return err
	}
	sd, err := windows.GetNamedSecurityInfo(probePath, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if acl != nil {
		for i := uint32(0); i < uint32(acl.AceCount); i++ {
			var ace *windows.ACCESS_ALLOWED_ACE
			if err := windows.GetAce(acl, i, &ace); err != nil {
				return err
			}
			ace.Header.AceFlags &^= windows.INHERITED_ACE
		}
	}
	return windows.SetNamedSecurityInfo(staged, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}
