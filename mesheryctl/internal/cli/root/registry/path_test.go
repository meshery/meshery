package registry

import (
	"os"
	"path/filepath"
	"testing"
)

// chdir changes the working directory for the duration of a test and restores
// it afterwards.
func chdir(t *testing.T, dir string) {
	t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir %s: %v", dir, err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
}

func TestDefaultModelsLocation(t *testing.T) {
	// Lay out a fake repo root containing a models directory and a
	// mesheryctl subdirectory, mirroring how the command is actually run.
	root := t.TempDir()
	// On macOS t.TempDir() lives under /private/var symlinks; resolve so the
	// directory probes below compare against a stable path.
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("evalsymlinks: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "models"), 0o755); err != nil {
		t.Fatalf("mkdir models: %v", err)
	}
	subDir := filepath.Join(root, "mesheryctl")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir mesheryctl: %v", err)
	}
	subDirWithGoMod := filepath.Join(root, "subwithgomod")
	if err := os.MkdirAll(subDirWithGoMod, 0o755); err != nil {
		t.Fatalf("mkdir subwithgomod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(subDirWithGoMod, "go.mod"), []byte("module github.com/meshery/meshery\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	emptyDir := t.TempDir() // no models directory anywhere

	// Parent has a models directory while repoRoot has .git and no models/.
	parentWithModels := t.TempDir()
	parentWithModels, err = filepath.EvalSymlinks(parentWithModels)
	if err != nil {
		t.Fatalf("evalsymlinks: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(parentWithModels, "models"), 0o755); err != nil {
		t.Fatalf("mkdir parent models: %v", err)
	}
	rootUnderParentModels := filepath.Join(parentWithModels, "meshery")
	if err := os.MkdirAll(filepath.Join(rootUnderParentModels, ".git"), 0o755); err != nil {
		t.Fatalf("mkdir .git: %v", err)
	}

	tests := []struct {
		name string
		cwd  string
		want string
	}{
		{
			name: "from repo root",
			cwd:  root,
			want: "models",
		},
		{
			name: "from repo root without models dir when parent has models dir",
			cwd:  rootUnderParentModels,
			want: "models",
		},
		{
			name: "from subdirectory",
			cwd:  subDir,
			want: filepath.Join("..", "models"),
		},
		{
			name: "from subdirectory containing go.mod resolves to parent models",
			cwd:  subDirWithGoMod,
			want: filepath.Join("..", "models"),
		},
		{
			name: "no models directory falls back to repo-root assumption",
			cwd:  emptyDir,
			want: "models",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chdir(t, tt.cwd)
			if got := defaultModelsLocation(); got != tt.want {
				t.Errorf("defaultModelsLocation() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolveOutputLocation(t *testing.T) {
	// Both roots come from t.TempDir so the absolute case stays absolute on
	// Windows, where a bare "\work" has no volume name.
	tmp := t.TempDir()
	cwd := filepath.Join(tmp, "work", "run")
	absolute := filepath.Join(tmp, "work", "wanted")

	tests := []struct {
		name     string
		location string
		want     string
	}{
		{
			name:     "absolute location is used as given",
			location: absolute,
			want:     absolute,
		},
		{
			name:     "absolute location is cleaned",
			location: absolute + string(filepath.Separator),
			want:     absolute,
		},
		{
			name:     "relative location resolves against the working directory",
			location: "models",
			want:     filepath.Join(tmp, "work", "run", "models"),
		},
		{
			name:     "relative parent location resolves against the working directory",
			location: filepath.Join("..", "models"),
			want:     filepath.Join(tmp, "work", "models"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveOutputLocation(cwd, tt.location); got != tt.want {
				t.Errorf("resolveOutputLocation(%q, %q) = %q, want %q", cwd, tt.location, got, tt.want)
			}
		})
	}
}
