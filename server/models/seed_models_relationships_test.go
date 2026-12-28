package models

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSeededModelsRetainRelationships guards issue #23071. Meshery seeds only a
// model's newest version directory (GetModelDirectoryPaths uses
// sortedVersionDirs[0]), so a relationship that exists only in an older version
// is never registered. cert-manager and dapr both regressed this way when the
// model generator added newer version directories without carrying their
// relationships forward.
//
// The test reads the directories GetModelDirectoryPaths would seed, asserts
// that the newest version of each affected model still carries its
// relationships, and verifies that each relationship file's embedded
// model.model.version matches the seeded version directory.
func TestSeededModelsRetainRelationships(t *testing.T) {
	seededDirs, err := GetModelDirectoryPaths(ModelsPath)
	if err != nil {
		t.Fatalf("GetModelDirectoryPaths(%q): %v", ModelsPath, err)
	}

	// Models known to carry relationships; each must have at least this many
	// relationship files in its seeded (newest) version directory.
	wantRelationships := map[string]int{
		"cert-manager": 3,
		"chaos-mesh":   48,
		"dapr":         1,
		"kubernetes":   105,
	}

	for model, want := range wantRelationships {
		needle := "/" + model + "/"
		var defDir string
		for _, dir := range seededDirs {
			if strings.Contains(filepath.ToSlash(dir), needle) {
				defDir = dir
				break
			}
		}
		if defDir == "" {
			t.Errorf("model %q has no seeded directory", model)
			continue
		}

		relDir := filepath.Join(defDir, "relationships")
		entries, err := os.ReadDir(relDir)
		if err != nil {
			t.Errorf("model %q: seeded directory %q has no relationships: %v", model, defDir, err)
			continue
		}

		wantVersion := filepath.Base(filepath.Dir(filepath.Clean(defDir)))
		got := 0
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			got++

			relPath := filepath.Join(relDir, e.Name())
			data, err := os.ReadFile(relPath)
			if err != nil {
				t.Errorf("model %q: read %q: %v", model, relPath, err)
				continue
			}
			var rel struct {
				Model struct {
					Model struct {
						Version string `json:"version"`
					} `json:"model"`
				} `json:"model"`
			}
			if err := json.Unmarshal(data, &rel); err != nil {
				t.Errorf("model %q: parse %q: %v", model, relPath, err)
				continue
			}
			if rel.Model.Model.Version != wantVersion {
				t.Errorf("model %q: %q has embedded model.model.version %q, want %q", model, relPath, rel.Model.Model.Version, wantVersion)
			}
		}
		if got < want {
			t.Errorf("model %q: seeded directory %q has %d relationship files, want at least %d", model, defDir, got, want)
		}
	}
}

func isPlainASCIIJSONFilename(name string) bool {
	if !strings.HasSuffix(name, ".json") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r >= 0x7f {
			return false
		}
	}
	return true
}

// TestKubernetesRelationshipFilenames guards issue #25776. Relationship loaders
// filter entries by ".json" suffix, so a trailing invisible character such as
// U+200E causes the file to be silently skipped instead of failing validation.
func TestKubernetesRelationshipFilenames(t *testing.T) {
	relDirs, err := filepath.Glob(filepath.Join(ModelsPath, "kubernetes", "*", "*", "relationships"))
	if err != nil {
		t.Fatalf("filepath.Glob: %v", err)
	}
	if len(relDirs) == 0 {
		t.Fatalf("no kubernetes relationship directories found under %q", ModelsPath)
	}

	for _, relDir := range relDirs {
		entries, err := os.ReadDir(relDir)
		if err != nil {
			t.Errorf("os.ReadDir(%q): %v", relDir, err)
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if !isPlainASCIIJSONFilename(e.Name()) {
				t.Errorf("relationship file %q in %q must be plain ASCII ending in .json", e.Name(), relDir)
			}
		}
	}
}
