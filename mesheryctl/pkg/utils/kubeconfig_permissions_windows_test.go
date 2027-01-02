//go:build windows

package utils

import (
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func assertKubeconfigPermissions(t *testing.T, path string, _ os.FileMode) {
	t.Helper()
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("read kubeconfig DACL: %v", err)
	}
	control, _, err := descriptor.Control()
	if err != nil {
		t.Fatalf("read kubeconfig security descriptor control: %v", err)
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		t.Fatalf("read kubeconfig DACL: %v", err)
	}
	if dacl == nil {
		t.Fatal("kubeconfig has a NULL DACL")
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatal("kubeconfig DACL is not protected from inheritance")
	}
	if dacl.AceCount != 3 {
		t.Fatalf("kubeconfig DACL has %d entries, want 3", dacl.AceCount)
	}

	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatalf("get current user SID: %v", err)
	}
	system, err := windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	if err != nil {
		t.Fatalf("get Local System SID: %v", err)
	}
	administrators, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatalf("get Administrators SID: %v", err)
	}

	expected := map[string]*windows.SID{
		user.User.Sid.String():  user.User.Sid,
		system.String():         system,
		administrators.String(): administrators,
	}
	const expectedKubeconfigAccess = windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE | windows.DELETE
	seen := make(map[string]bool)
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			t.Fatalf("read kubeconfig ACE %d: %v", i, err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			t.Fatalf("kubeconfig ACE %d has unexpected type %#x", i, ace.Header.AceType)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		key := sid.String()
		if _, ok := expected[key]; !ok {
			t.Fatalf("kubeconfig grants access to unexpected SID %s", key)
		}
		if seen[key] {
			t.Fatalf("kubeconfig grants duplicate access to SID %s", key)
		}
		seen[key] = true
		if ace.Mask != expectedKubeconfigAccess {
			t.Fatalf("kubeconfig ACE for %s has access %#x, want %#x", key, ace.Mask, expectedKubeconfigAccess)
		}
	}
	for key := range expected {
		if !seen[key] {
			t.Fatalf("kubeconfig DACL does not grant access to SID %s", key)
		}
	}
}
