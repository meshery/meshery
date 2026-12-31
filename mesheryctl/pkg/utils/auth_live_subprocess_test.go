package utils

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAuthFileErrorsThroughMesheryctl(t *testing.T) {
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("unable to locate test source file")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(sourceFile), "../../.."))

	workDir := t.TempDir()
	binaryPath := filepath.Join(workDir, "mesheryctl")
	build := exec.Command("go", "build", "-o", binaryPath, "./mesheryctl/cmd/mesheryctl")
	build.Dir = repoRoot
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building mesheryctl subprocess failed: %v\n%s", err, output)
	}

	tests := []struct {
		name         string
		tokenPath    string
		expectedCode string
	}{
		{
			name:         "missing auth file",
			tokenPath:    filepath.Join(workDir, "missing-auth.json"),
			expectedCode: ErrUnauthenticatedCode,
		},
		{
			name:         "unreadable auth path",
			tokenPath:    workDir,
			expectedCode: ErrFileReadCode,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.Command(binaryPath, "design", "list", "--token", tt.tokenPath)
			output, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("mesheryctl unexpectedly succeeded:\n%s", output)
			}
			if !strings.Contains(string(output), tt.expectedCode) {
				t.Fatalf("mesheryctl output did not contain error code %s:\n%s", tt.expectedCode, output)
			}
		})
	}
}
