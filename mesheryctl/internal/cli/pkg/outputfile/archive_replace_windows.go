package outputfile

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var replaceFileW = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW").Call
var setArchiveInheritance = inheritArchiveDACL
var setArchiveDisposition = windows.SetFileInformationByHandle

func replaceArchive(staged, destination string, existing bool) error {
	if !existing {
		path, err := windows.UTF16PtrFromString(staged)
		if err != nil {
			return err
		}
		// Keep DELETE access acquired before the final DACL can deny reopening.
		h, err := windows.CreateFile(path, windows.DELETE|windows.READ_CONTROL|windows.WRITE_DAC, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			return fmt.Errorf("opening staged archive for publication: %w", err)
		}
		defer windows.CloseHandle(h)
		if err := renameArchiveHandle(h, destination); err != nil {
			return fmt.Errorf("publishing staged archive: %w", err)
		}
		if err := setArchiveInheritance(h, destination); err != nil {
			remove := byte(1)
			if removeErr := setArchiveDisposition(h, windows.FileDispositionInfo, &remove, 1); removeErr != nil {
				if moveErr := renameArchiveHandle(h, staged); moveErr != nil {
					return fmt.Errorf("setting archive DACL: %w; removing archive: %v; moving archive back to %s: %v", err, removeErr, staged, moveErr)
				}
				return fmt.Errorf("setting archive DACL: %w; removing archive: %v; archive moved to %s", err, removeErr, staged)
			}
			return err
		}
		return nil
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

func renameArchiveHandle(h windows.Handle, destination string) error {
	absolute, err := filepath.Abs(destination)
	if err != nil {
		return err
	}
	name, err := windows.UTF16FromString(absolute)
	if err != nil {
		return err
	}
	// FILE_RENAME_INFO uses a variable-length UTF-16 filename and native alignment.
	type renameInfo struct {
		ReplaceIfExists byte
		RootDirectory   windows.Handle
		FileNameLength  uint32
		FileName        [1]uint16
	}
	var layout renameInfo
	offset := int(unsafe.Offsetof(layout.FileName))
	size := offset + len(name)*2
	buffer := make([]uintptr, (size+int(unsafe.Sizeof(uintptr(0)))-1)/int(unsafe.Sizeof(uintptr(0))))
	info := (*renameInfo)(unsafe.Pointer(&buffer[0]))
	info.FileNameLength = uint32((len(name) - 1) * 2)
	copy(unsafe.Slice((*uint16)(unsafe.Add(unsafe.Pointer(info), offset)), len(name)), name)
	return windows.SetFileInformationByHandle(h, windows.FileRenameInfo, (*byte)(unsafe.Pointer(info)), uint32(size))
}

func inheritArchiveDACL(h windows.Handle, destination string) error {
	probe, err := os.CreateTemp(filepath.Dir(destination), ".meshery-acl-*")
	if err != nil {
		return fmt.Errorf("creating destination ACL probe: %w", err)
	}
	probePath := probe.Name()
	defer os.Remove(probePath)
	if err := probe.Close(); err != nil {
		return fmt.Errorf("closing destination ACL probe: %w", err)
	}
	sd, err := windows.GetNamedSecurityInfo(probePath, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("reading destination ACL probe security info: %w", err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("reading destination ACL probe DACL: %w", err)
	}
	if err := windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		return fmt.Errorf("setting inherited archive DACL: %w", err)
	}
	return nil
}
