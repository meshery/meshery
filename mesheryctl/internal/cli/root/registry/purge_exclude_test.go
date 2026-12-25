package registry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestPurgeExcludeNames(t *testing.T) {
	tests := []struct {
		exclude string
		wantErr bool
	}{
		{"cilum", true},
		{"cilium,cilum", true},
		{" cilium ,", false},
		{"kubernetes", false},
		{"meshery-core", false},
	}

	for _, tt := range tests {
		t.Run(tt.exclude, func(t *testing.T) {
			resetPurgeFlags(t)
			root := t.TempDir()
			modelsDir := filepath.Join(root, "models")
			buildModelDir(t, modelsDir, "aws", []string{"v1.0.0", "v1.1.0"}, nil)
			buildModelDir(t, modelsDir, "cilium", []string{"v1.0.0", "v1.1.0"}, nil)
			t.Chdir(root)

			purgeExclude = tt.exclude
			utils.SilentFlag = true

			err := purgeCmd.RunE(purgeCmd, nil)
			_, statErr := os.Stat(filepath.Join(modelsDir, "aws", "v1.0.0"))

			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "cilum") || !strings.Contains(err.Error(), "nothing was deleted") {
					t.Fatalf("expected unknown name error, got %v", err)
				}
				if statErr != nil {
					t.Fatalf("aws v1.0.0 should still exist: %v", statErr)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !os.IsNotExist(statErr) {
				t.Fatalf("aws v1.0.0 should be purged, got %v", statErr)
			}
			if strings.Contains(tt.exclude, "cilium") {
				if _, e := os.Stat(filepath.Join(modelsDir, "cilium", "v1.0.0")); e != nil {
					t.Fatalf("excluded cilium was purged: %v", e)
				}
			}
		})
	}
}
