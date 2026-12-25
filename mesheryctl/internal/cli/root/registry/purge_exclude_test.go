package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestPurgeRejectsUnknownExclude(t *testing.T) {
	root := t.TempDir()
	modelsDir := filepath.Join(root, "models")
	buildModelDir(t, modelsDir, "cilium", []string{"v1.0.0", "v1.1.0"}, nil)
	t.Chdir(root)

	for _, unknown := range []string{"cilum", "kubernetes", "meshery-core"} {
		t.Run(unknown, func(t *testing.T) {
			resetPurgeFlags(t)
			purgeExclude = unknown
			utils.SilentFlag = true

			err := purgeCmd.RunE(purgeCmd, nil)
			if err == nil || !strings.Contains(err.Error(), unknown) {
				t.Fatalf("expected error about %s, got %v", unknown, err)
			}

			for _, v := range []string{"v1.0.0", "v1.1.0"} {
				versionDir := filepath.Join(modelsDir, "cilium", v)
				if _, statErr := os.Stat(versionDir); statErr != nil {
					t.Fatalf("unknown exclude deleted %s: %v", versionDir, statErr)
				}
			}
		})
	}
}
