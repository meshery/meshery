package models

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	meshkitUtils "github.com/meshery/meshkit/utils"
)

// versionDirName matches a model version directory named after a version, the
// form meshkit's NormalizeVersion gives a release tag or asset name: an
// optional "edge-" or "stable-" release channel, an optional "v", one or more
// dot-separated numbers, an optional pre-release suffix such as "-rc1" and
// optional build metadata such as "+f2ca803".
var versionDirName = regexp.MustCompile(`^(?:(?:edge|stable)-)?v?\d+(?:\.\d+)*(?:-[0-9A-Za-z]+(?:[.-][0-9A-Za-z]+)*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

// unversionedModelDirs are version directories, as "<model>/<version dir>",
// whose model source carries no version, so the generator names the directory
// after the source file. An entry stays until the model's source points at a
// versioned release.
var unversionedModelDirs = map[string]bool{
	"f5-networks/f5-bigip-ctlr-customresourcedefinitions.yml": true,
}

// TestModelVersionDirsAreVersions checks that every version directory under
// models/ is named after a version. The directory name becomes the model's
// version in the registry and UI, and GetModelDirectoryPaths seeds only the
// directory that sorts first, so a name such as "release-0.25.6" is shown as
// the version, cannot be matched by a version filter, and can sort above a
// real version and be seeded in its place.
func TestModelVersionDirsAreVersions(t *testing.T) {
	modelsDir := filepath.Join("..", "..", "models")
	modelDirs, err := os.ReadDir(modelsDir)
	if err != nil {
		t.Fatalf("reading %s: %v", modelsDir, err)
	}
	checked := 0
	seenUnversioned := map[string]bool{}
	for _, modelDir := range modelDirs {
		if !modelDir.IsDir() {
			continue
		}
		versionDirs, err := os.ReadDir(filepath.Join(modelsDir, modelDir.Name()))
		if err != nil {
			t.Fatalf("reading %s: %v", filepath.Join(modelsDir, modelDir.Name()), err)
		}
		for _, versionDir := range versionDirs {
			if !versionDir.IsDir() {
				continue
			}
			checked++
			name := versionDir.Name()
			key := modelDir.Name() + "/" + name
			if unversionedModelDirs[key] {
				seenUnversioned[key] = true
				continue
			}
			// A name must look like a version and already be the name
			// NormalizeVersion gives it, which is the name the generator writes.
			version := meshkitUtils.NormalizeVersion(name)
			if versionDirName.MatchString(name) && version == name {
				continue
			}
			if version != name {
				t.Errorf("models/%s is not named after a version; rename it to %q", key, version)
			} else {
				t.Errorf("models/%s is not named after a version and carries none; point the model's source at a versioned release", key)
			}
		}
	}
	if checked == 0 {
		t.Fatalf("no model version directories found under %s - is it excluded by a sparse checkout?", modelsDir)
	}
	for key := range unversionedModelDirs {
		if !seenUnversioned[key] {
			t.Errorf("models/%s no longer exists; remove it from unversionedModelDirs", key)
		}
	}
}
