package outputfile

import (
	"crypto/rand"
	"fmt"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func createArchiveStagingDir(dir string) (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;OICI;FA;;;%s)(A;OICI;FA;;;SY)", user.User.Sid.String()))
	if err != nil {
		return "", err
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	path := filepath.Join(dir, fmt.Sprintf(".meshery-%x", random))
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	if err := windows.CreateDirectory(name, &sa); err != nil {
		return "", err
	}
	return path, nil
}
