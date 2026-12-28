package system

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestEnsureMesheryFolderPermissions(t *testing.T) {
	origFolder := utils.MesheryFolder
	t.Cleanup(func() {
		utils.MesheryFolder = origFolder
	})

	targetDir := filepath.Join(t.TempDir(), ".meshery")
	utils.MesheryFolder = targetDir

	if err := ensureMesheryFolder(); err != nil {
		t.Fatalf("ensureMesheryFolder() failed: %v", err)
	}

	info, err := os.Stat(targetDir)
	if err != nil {
		t.Fatalf("os.Stat(%q) failed: %v", targetDir, err)
	}
	if !info.IsDir() {
		t.Fatalf("%q is not a directory", targetDir)
	}

	if runtime.GOOS != "windows" {
		if got := info.Mode().Perm(); got != 0700 {
			t.Fatalf("expected directory mode 0700, got %#o", got)
		}
	}
}
