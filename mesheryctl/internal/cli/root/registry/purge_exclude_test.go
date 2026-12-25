package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestPurgeRejectsUnknownExclude(t *testing.T) {
	resetPurgeFlags(t)
	root := t.TempDir()
	modelsDir := filepath.Join(root, "models")
	buildModelDir(t, modelsDir, "cilium", []string{"v1.0.0", "v1.1.0"}, nil)
	t.Chdir(root)

	purgeExclude = "cilum"
	utils.SilentFlag = true

	err := purgeCmd.RunE(purgeCmd, nil)
	if err == nil || !strings.Contains(err.Error(), "cilum") {
		t.Fatalf("expected error about cilum, got %v", err)
	}

	for _, v := range []string{"v1.0.0", "v1.1.0"} {
		versionDir := filepath.Join(modelsDir, "cilium", v)
		if _, statErr := os.Stat(versionDir); statErr != nil {
			t.Fatalf("unknown exclude deleted %s: %v", versionDir, statErr)
		}
	}
}
