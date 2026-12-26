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
