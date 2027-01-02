//go:build unix

package utils

import (
	"os"
	"testing"
)

func assertKubeconfigPermissions(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat kubeconfig: %v", err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("kubeconfig permissions = %04o, want %04o", got, want)
	}
}
