// # Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package registry

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	mutils "github.com/meshery/meshkit/utils"
)

// modelVersionChannelPrefixes are release-channel prefixes that are part of an
// upstream version name (linkerd publishes "edge-26.11.1"), so they are kept
// when a version is normalized and must be accepted here as well.
var modelVersionChannelPrefixes = []string{"edge-", "stable-"}

// modelVersion pairs a model with one of its version directory names.
type modelVersion struct {
	Model   string
	Version string
}

// modelVersionSnapshot maps every "<model>/<version>" directory below a models
// root to a fingerprint of its contents at one point in time. The fingerprint
// separates a directory this run wrote from a legacy directory it left
// untouched.
type modelVersionSnapshot map[modelVersion]string

// IsModelVersion reports whether version can name a model version. The value
// must carry a semantic version, optionally prefixed with a release channel
// ("edge-", "stable-") and optionally prefixed with "v" or suffixed with
// prerelease or build metadata ("v1.2.3-rc.1+build.5").
//
// Registrants derive a model version from release tags, chart names and
// release asset names, so a value such as a repository name ("metrics-server")
// can reach this point unchanged. NormalizeVersion extracts the version such a
// name carries; when it extracts nothing the name is not a version.
func IsModelVersion(version string) bool {
	normalized := mutils.NormalizeVersion(strings.TrimSpace(version))
	if normalized == "" {
		return false
	}
	for _, prefix := range modelVersionChannelPrefixes {
		normalized = strings.TrimPrefix(normalized, prefix)
	}
	return mesheryctlflags.IsSemver("v" + strings.TrimPrefix(normalized, "v"))
}

// snapshotModelVersionDirs returns every "<model>/<version>" directory below
// root with a fingerprint of its contents. A missing root has no versions yet
// and is not an error.
func snapshotModelVersionDirs(root string) (modelVersionSnapshot, error) {
	versions := modelVersionSnapshot{}
	modelEntries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return versions, nil
		}
		return nil, err
	}

	for _, modelEntry := range modelEntries {
		if !modelEntry.IsDir() {
			continue
		}
		modelDir := filepath.Join(root, modelEntry.Name())
		versionEntries, err := os.ReadDir(modelDir)
		if err != nil {
			return nil, err
		}
		for _, versionEntry := range versionEntries {
			if !versionEntry.IsDir() {
				continue
			}
			versionDir := filepath.Join(modelDir, versionEntry.Name())
			fingerprint, err := fingerprintModelVersionDir(versionDir)
			if err != nil {
				return nil, err
			}
			versions[modelVersion{Model: modelEntry.Name(), Version: versionEntry.Name()}] = fingerprint
		}
	}

	return versions, nil
}

// fingerprintModelVersionDir digests the files below one version directory by
// relative path, size and modification time. MeshKit rewrites model.json and
// adds component files in place, so any write changes the fingerprint, while
// hashing file contents would make the pre-generation snapshot as expensive as
// generation itself.
func fingerprintModelVersionDir(dir string) (string, error) {
	digest := sha256.New()
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relPath, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(digest, "%s\x00%d\x00%d\n", relPath, info.Size(), info.ModTime().UnixNano()); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// invalidGeneratedModelVersions returns the model versions written since
// before that are not semantic versions, sorted for a stable error message.
// A version counts as written when its directory is new or when its
// fingerprint changed: MeshKit rewrites an existing version directory in
// place, so a name-only comparison would skip a directory an earlier failed run
// left behind. Untouched directories are left alone: they may predate version
// normalization and were not written by this run.
func invalidGeneratedModelVersions(before, after modelVersionSnapshot) []modelVersion {
	var invalid []modelVersion
	for mv, fingerprint := range after {
		if previous, existed := before[mv]; existed && previous == fingerprint {
			continue
		}
		if !IsModelVersion(mv.Version) {
			invalid = append(invalid, mv)
		}
	}
	sort.Slice(invalid, func(i, j int) bool {
		if invalid[i].Model != invalid[j].Model {
			return invalid[i].Model < invalid[j].Model
		}
		return invalid[i].Version < invalid[j].Version
	})
	return invalid
}

// modelsWithoutVersionDirs returns the attempted models that have no version
// directory below root at all, sorted for a stable error message. A model that
// was skipped (latest-version-only, or already generated) still has its version
// directory on disk, so an attempted model without one was not generated.
//
// A model that already had a version directory before this run is not covered:
// MeshKit rewrites an existing model in place (or skips it under
// LatestVersionOnly) without creating a directory, and a failed regeneration is
// reported only through its logger, so the directory snapshot cannot tell the
// outcomes apart. See modelsWithExistingVersions.
func modelsWithoutVersionDirs(versions modelVersionSnapshot, attempted map[string]struct{}) []string {
	generated := make(map[string]struct{}, len(versions))
	for mv := range versions {
		generated[mv.Model] = struct{}{}
	}
	var missing []string
	for model := range attempted {
		if _, ok := generated[model]; !ok {
			missing = append(missing, model)
		}
	}
	sort.Strings(missing)
	return missing
}

// modelsWithExistingVersions returns the attempted models that already had a
// version directory before generation, sorted. Their outcome cannot be verified
// from the filesystem: MeshKit rewrites an existing model in place or skips it
// under LatestVersionOnly without creating a directory, and reports a failed
// regeneration only through its logger and with a nil overall error. Reporting
// those outcomes needs per-model results from MeshKit.
func modelsWithExistingVersions(before modelVersionSnapshot, attempted map[string]struct{}) []string {
	existed := make(map[string]struct{}, len(before))
	for mv := range before {
		existed[mv.Model] = struct{}{}
	}
	var unverified []string
	for model := range attempted {
		if _, ok := existed[model]; ok {
			unverified = append(unverified, model)
		}
	}
	sort.Strings(unverified)
	return unverified
}

// validateGeneratedModelVersions compares the model versions below root with
// the snapshot taken before generation and returns a structured error when a
// version this run wrote is not a semantic version, or when a model this run
// attempted left no version directory behind. A version counts as written when
// its directory is new or its contents changed, so a retry that rewrites an
// invalid directory left by an earlier failed run is reported again.
//
// The second check covers models MeshKit rejects before writing anything (for
// example a source that resolves to zero components): the outer generation call
// reports success for those, so the directory comparison alone would let the
// command print success.
//
// A failed regeneration of a model that already had a version directory is not
// detected: the directory is still there, and MeshKit reports the failure only
// in its logs. modelsWithExistingVersions identifies those models so the caller
// can qualify its success message.
func validateGeneratedModelVersions(root string, before modelVersionSnapshot, attempted map[string]struct{}) error {
	after, err := snapshotModelVersionDirs(root)
	if err != nil {
		return ErrGenerateModelVersionSnapshot(err)
	}
	if invalid := invalidGeneratedModelVersions(before, after); len(invalid) > 0 {
		return ErrGenerateInvalidModelVersions(invalid)
	}
	if missing := modelsWithoutVersionDirs(after, attempted); len(missing) > 0 {
		return ErrModelGenerationFailed(strings.Join(missing, ", "),
			errors.New("generation wrote no model version directory (zero components, a timeout, or a generator error); verify the model's source URL resolves to a released version"))
	}
	return nil
}
