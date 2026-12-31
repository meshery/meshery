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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Masterminds/semver/v3"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitutils "github.com/meshery/meshkit/utils"
)

// modelVersions records the version directories present before generation so
// the sync can distinguish new versions from existing versions it refreshed.
type modelVersions map[string]map[string]struct{}

func snapshotModelVersions(modelsPath string) (modelVersions, error) {
	models := make(modelVersions)
	entries, err := os.ReadDir(modelsPath)
	if errors.Is(err, os.ErrNotExist) {
		return models, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read models directory %q: %w", modelsPath, err)
	}

	for _, modelEntry := range entries {
		if !modelEntry.IsDir() {
			continue
		}
		modelPath := filepath.Join(modelsPath, modelEntry.Name())
		versionEntries, err := os.ReadDir(modelPath)
		if err != nil {
			return nil, fmt.Errorf("read model directory %q: %w", modelPath, err)
		}

		for _, versionEntry := range versionEntries {
			if !versionEntry.IsDir() {
				continue
			}
			if models[modelEntry.Name()] == nil {
				models[modelEntry.Name()] = make(map[string]struct{})
			}
			models[modelEntry.Name()][versionEntry.Name()] = struct{}{}
		}
	}

	return models, nil
}

// carryForwardRelationships copies missing relationships from the closest
// older model version into each version directory created by this generation
// run. Explicit relationships generated for the new version take precedence,
// and inherited relationships whose component kinds were removed are skipped.
func carryForwardRelationships(modelsPath string, before modelVersions) error {
	return carryForwardRelationshipsWithOptions(modelsPath, before, false)
}

// carryForwardRelationshipsWithOptions extends carryForwardRelationships with
// repo-only reporting when skipRelationships is enabled: brand-new models with
// no previous version and no pre-seeded relationships emit an explicit warning
// naming the model so gaps are visible rather than silently dropped.
func carryForwardRelationshipsWithOptions(modelsPath string, before modelVersions, skipRelationships bool) error {
	after, err := snapshotModelVersions(modelsPath)
	if err != nil {
		return err
	}

	var carryErrors []error
	modelNames := make([]string, 0, len(after))
	for modelName := range after {
		modelNames = append(modelNames, modelName)
	}
	sort.Strings(modelNames)

	for _, modelName := range modelNames {
		modelPath := filepath.Join(modelsPath, modelName)
		versions, err := modelVersionsOldestFirst(modelPath)
		if err != nil {
			carryErrors = append(carryErrors, fmt.Errorf("order versions of %s: %w", modelName, err))
			continue
		}

		// A version that failed or is incomplete is not a source for newer
		// versions; they fall back to the next older one and are reported as
		// incomplete too, so removing them all and rerunning retries the chain.
		failed := make(map[string]struct{})
		for i, newVersion := range versions {
			if _, existed := before[modelName][newVersion]; existed {
				continue
			}
			previousVersion, skipped := closestUsableVersion(versions[:i], failed)

			var versionErrors []error
			if previousVersion != "" {
				if err := carryVersionRelationships(modelPath, modelName, previousVersion, newVersion); err != nil {
					versionErrors = append(versionErrors, err)
				}
			}
			if len(skipped) > 0 {
				versionErrors = append(versionErrors, fmt.Errorf("%s %s did not inherit from %s, which failed", modelName, newVersion, strings.Join(skipped, ", ")))
			}
			if len(versionErrors) > 0 {
				failed[newVersion] = struct{}{}
				carryErrors = append(carryErrors, fmt.Errorf("carry relationships to %s %s (remove %q and rerun to retry): %w", modelName, newVersion, filepath.Join(modelPath, newVersion), errors.Join(versionErrors...)))
				continue
			}
			// Only after a complete carry-forward, because it can advise
			// removing the directory the relationships came from.
			if err := warnUnversionedDirectories(modelPath, modelName, previousVersion, newVersion, versions); err != nil {
				carryErrors = append(carryErrors, err)
			}
		}

		if skipRelationships && len(before[modelName]) == 0 && len(versions) > 0 {
			if err := warnBrandNewModelWithoutRelationships(modelPath, modelName, versions); err != nil {
				carryErrors = append(carryErrors, err)
			}
		}
	}

	return errors.Join(carryErrors...)
}

// warnBrandNewModelWithoutRelationships emits an explicit warning when a
// brand-new model (no previous version to carry forward from) is generated
// with --skip-relationships and has no pre-seeded relationship definitions in
// the repo. Pre-seeded relationships are preserved without warning.
func warnBrandNewModelWithoutRelationships(modelPath, modelName string, versions []string) error {
	for _, version := range versions {
		files, err := relationshipFiles(filepath.Join(modelPath, version, defVersion, "relationships"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("read relationships for brand-new model %s %s: %w", modelName, version, err)
		}
		if len(files) > 0 {
			return nil
		}
	}
	if utils.Log != nil {
		newest := versions[len(versions)-1]
		utils.Log.Warnf("brand-new model %s (%s) has no previous version to carry relationships forward from and no pre-seeded relationships in %q: add relationship definitions via a PR if needed", modelName, newest, filepath.Join(modelPath, newest, defVersion, "relationships"))
	}
	return nil
}

// carryVersionRelationships copies the relationships of previousVersion that
// newVersion does not already have and whose component kinds it still has.
func carryVersionRelationships(modelPath, modelName, previousVersion, newVersion string) error {
	source := filepath.Join(modelPath, previousVersion, defVersion, "relationships")
	destination := filepath.Join(modelPath, newVersion, defVersion, "relationships")
	files, err := relationshipFiles(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read relationships for %s %s: %w", modelName, previousVersion, err)
	}
	if len(files) == 0 {
		return nil
	}

	destinationFiles, err := relationshipFiles(destination)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read relationships for new %s %s: %w", modelName, newVersion, err)
	}
	existingFiles := make(map[string]struct{}, len(destinationFiles))
	for _, file := range destinationFiles {
		existingFiles[file.Name()] = struct{}{}
	}

	previousKinds, err := modelComponentKinds(filepath.Join(modelPath, previousVersion, defVersion, "components"))
	if err != nil {
		return fmt.Errorf("read components for %s %s: %w", modelName, previousVersion, err)
	}
	componentKinds, err := modelComponentKinds(filepath.Join(modelPath, newVersion, defVersion, "components"))
	if err != nil {
		return fmt.Errorf("read components for new %s %s: %w", modelName, newVersion, err)
	}

	var checkErrors []error
	missingFiles := make([]os.DirEntry, 0, len(files))
	for _, file := range files {
		if _, exists := existingFiles[file.Name()]; exists {
			continue
		}
		staleKinds, err := relationshipKindsMissingFromModel(filepath.Join(source, file.Name()), modelName, previousKinds, componentKinds)
		if err != nil {
			checkErrors = append(checkErrors, fmt.Errorf("check relationship %s: %w", file.Name(), err))
			continue
		}
		if len(staleKinds) > 0 {
			if utils.Log != nil {
				utils.Log.Warnf("Skipping inherited relationship %s for %s %s: referenced component kinds are missing: %s", file.Name(), modelName, newVersion, strings.Join(staleKinds, ", "))
			}
			continue
		}
		missingFiles = append(missingFiles, file)
	}
	if len(missingFiles) == 0 {
		return errors.Join(checkErrors...)
	}
	return errors.Join(append(checkErrors, copyRelationships(missingFiles, source, destination, newVersion))...)
}

// modelVersionsOldestFirst lists the version directories of a model in the
// order Meshery Server uses to pick the newest one to register. Not every
// directory name is a version: f5-networks uses
// "f5-bigip-ctlr-customresourcedefinitions.yml". Such a name ranks below every
// name that carries a version, so the first real version inherits from it.
func modelVersionsOldestFirst(modelPath string) ([]string, error) {
	directories, err := meshkitutils.GetAllVersionDirsSortedDesc(modelPath)
	if err != nil {
		return nil, err
	}
	versions := make([]string, 0, len(directories))
	for i := len(directories) - 1; i >= 0; i-- {
		versions = append(versions, filepath.Base(directories[i]))
	}
	return versions, nil
}

// warnUnversionedDirectories names the directories of a model that carry no
// version once newVersion exists beside them. Nothing replaces or removes such a
// directory, and it can hold relationships that newVersion did not inherit, so
// both cases need someone to look at them.
func warnUnversionedDirectories(modelPath, modelName, previousVersion, newVersion string, versions []string) error {
	if utils.Log == nil {
		return nil
	}
	newRelationships := filepath.Join(modelPath, newVersion, defVersion, "relationships")
	for _, version := range versions {
		if version == newVersion || hasVersion(version) {
			continue
		}
		if version != previousVersion {
			files, err := relationshipFiles(filepath.Join(modelPath, version, defVersion, "relationships"))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("read relationships for %s %s: %w", modelName, version, err)
			}
			missing := 0
			for _, file := range files {
				if _, err := os.Stat(filepath.Join(newRelationships, file.Name())); errors.Is(err, os.ErrNotExist) {
					missing++
				} else if err != nil {
					return fmt.Errorf("check relationship %s for new %s %s: %w", file.Name(), modelName, newVersion, err)
				}
			}
			if missing > 0 {
				utils.Log.Warnf("%s %s was not given %d of the %d relationships in %q, which is not named after a version: copy the ones it needs, then remove that directory", modelName, newVersion, missing, len(files), filepath.Join(modelPath, version))
				continue
			}
		}
		if hasVersion(newVersion) {
			utils.Log.Warnf("%s now has %s, so %q, which is not named after a version, is stale: check that nothing in it is still needed, then remove it", modelName, newVersion, filepath.Join(modelPath, version))
		}
	}
	return nil
}

// dottedNumbers matches the version in names that NormalizeVersion returns
// unchanged although they carry one, such as "edge-26.10.1" or "v0.9.8.4".
var dottedNumbers = regexp.MustCompile(`\d+\.\d+`)

// hasVersion reports whether a version directory name carries a version, as
// meshkit sees it when it orders the directories. NormalizeVersion finds a
// version inside a longer name, such as "v2.yaml".
func hasVersion(name string) bool {
	if _, err := semver.NewVersion(name); err == nil {
		return true
	}
	return dottedNumbers.MatchString(name) || meshkitutils.NormalizeVersion(name) != name
}

// closestUsableVersion returns the newest version in older, which is sorted
// oldest first, that did not fail, or an empty string if there is none. It also
// returns the failed versions it passed over.
func closestUsableVersion(older []string, failed map[string]struct{}) (string, []string) {
	var skipped []string
	for i := len(older) - 1; i >= 0; i-- {
		if _, isFailed := failed[older[i]]; !isFailed {
			return older[i], skipped
		}
		skipped = append(skipped, older[i])
	}
	return "", skipped
}

// modelComponentKinds returns the kinds declared by the component files in
// directory. Filenames don't always match the kind ("digital ocean.json"
// declares "digital-ocean"), so the filename is only used when a file
// declares no kind.
func modelComponentKinds(directory string) (map[string]struct{}, error) {
	files, err := relationshipFiles(directory)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]struct{}{}, nil
	}
	if err != nil {
		return nil, err
	}

	kinds := make(map[string]struct{}, len(files))
	for _, file := range files {
		path := filepath.Join(directory, file.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read %q: %w", path, err)
		}
		var definition struct {
			Component struct {
				Kind string `json:"kind"`
			} `json:"component"`
		}
		if err := json.Unmarshal(data, &definition); err != nil {
			return nil, fmt.Errorf("decode %q: %w", path, err)
		}
		kind := definition.Component.Kind
		if kind == "" {
			kind = strings.TrimSuffix(file.Name(), ".json")
		}
		kinds[kind] = struct{}{}
	}
	return kinds, nil
}

func relationshipKindsMissingFromModel(path, modelName string, previousKinds, componentKinds map[string]struct{}) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var relationship struct {
		Selectors []struct {
			Allow struct {
				From []relationshipEndpoint `json:"from"`
				To   []relationshipEndpoint `json:"to"`
			} `json:"allow"`
		} `json:"selectors"`
	}
	if err := json.Unmarshal(data, &relationship); err != nil {
		return nil, fmt.Errorf("decode relationship: %w", err)
	}

	missing := make(map[string]struct{})
	checkKind := func(endpoint relationshipEndpoint) {
		// Kinds absent from the previous version, such as "self", are not
		// component kinds this model could have dropped.
		if endpoint.Kind == "" || (endpoint.Model.Name != "" && endpoint.Model.Name != modelName) {
			return
		}
		if _, existed := previousKinds[endpoint.Kind]; !existed {
			return
		}
		if _, exists := componentKinds[endpoint.Kind]; !exists {
			missing[endpoint.Kind] = struct{}{}
		}
	}
	for _, selector := range relationship.Selectors {
		for _, endpoint := range append(selector.Allow.From, selector.Allow.To...) {
			checkKind(endpoint)
			for _, matched := range append(endpoint.Match.From, endpoint.Match.To...) {
				checkKind(matched)
			}
		}
	}

	kinds := make([]string, 0, len(missing))
	for kind := range missing {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	return kinds, nil
}

type relationshipEndpoint struct {
	Kind  string `json:"kind"`
	Model struct {
		Name string `json:"name"`
	} `json:"model"`
	Match struct {
		From []relationshipEndpoint `json:"from"`
		To   []relationshipEndpoint `json:"to"`
	} `json:"match"`
}

// relationshipFiles lists the regular .json files in directory. Component
// directories use the same layout, so it serves both.
func relationshipFiles(directory string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, err
	}
	files := make([]os.DirEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, fmt.Errorf("inspect %q: %w", filepath.Join(directory, entry.Name()), err)
		}
		if info.Mode().IsRegular() {
			files = append(files, entry)
		}
	}
	return files, nil
}

// copyRelationships copies the files that can be read and updated, and
// reports the ones that cannot. A write failure is all or nothing: it removes
// the files this call already wrote so a version is never left half carried.
func copyRelationships(files []os.DirEntry, source, destination, version string) error {
	type fileCopy struct {
		name string
		data []byte
		mode os.FileMode
	}

	var readErrors []error
	copies := make([]fileCopy, 0, len(files))
	for _, file := range files {
		path := filepath.Join(source, file.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			readErrors = append(readErrors, fmt.Errorf("read %q: %w", path, err))
			continue
		}
		data, err = setRelationshipModelVersion(data, version)
		if err != nil {
			readErrors = append(readErrors, fmt.Errorf("update embedded model version in %q: %w", path, err))
			continue
		}
		info, err := file.Info()
		if err != nil {
			readErrors = append(readErrors, fmt.Errorf("read file info for %q: %w", path, err))
			continue
		}
		copies = append(copies, fileCopy{name: file.Name(), data: data, mode: info.Mode().Perm()})
	}
	if len(copies) == 0 {
		return errors.Join(readErrors...)
	}

	_, statErr := os.Stat(destination)
	createdDestination := errors.Is(statErr, os.ErrNotExist)
	if err := os.MkdirAll(destination, 0755); err != nil {
		return errors.Join(append(readErrors, fmt.Errorf("create %q: %w", destination, err))...)
	}

	written := make([]string, 0, len(copies))
	for _, file := range copies {
		path := filepath.Join(destination, file.name)
		if err := writeNewFile(path, file.data, file.mode); err != nil {
			for _, path := range written {
				_ = os.Remove(path)
			}
			if createdDestination {
				_ = os.Remove(destination)
			}
			return errors.Join(append(readErrors, err)...)
		}
		written = append(written, path)
	}
	return errors.Join(readErrors...)
}

// writeNewFile creates path, failing if it already exists. A file it created
// but could not finish writing is removed.
func writeNewFile(path string, data []byte, mode os.FileMode) error {
	output, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("create %q: %w", path, err)
	}
	if _, err := output.Write(data); err != nil {
		_ = output.Close()
		_ = os.Remove(path)
		return fmt.Errorf("write %q: %w", path, err)
	}
	if err := output.Close(); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("close %q: %w", path, err)
	}
	return nil
}

func setRelationshipModelVersion(data []byte, version string) ([]byte, error) {
	var relationship map[string]json.RawMessage
	if err := json.Unmarshal(data, &relationship); err != nil {
		return nil, fmt.Errorf("decode relationship: %w", err)
	}

	var model map[string]json.RawMessage
	if err := json.Unmarshal(relationship["model"], &model); err != nil || model == nil {
		return nil, errors.New("relationship has no model definition")
	}
	var modelVersion map[string]json.RawMessage
	if err := json.Unmarshal(model["model"], &modelVersion); err != nil || modelVersion == nil {
		return nil, errors.New("relationship has no embedded model version")
	}
	if _, ok := modelVersion["version"]; !ok {
		return nil, errors.New("relationship has no embedded model version")
	}

	encodedVersion, err := json.Marshal(version)
	if err != nil {
		return nil, fmt.Errorf("encode model version: %w", err)
	}
	modelVersion["version"] = encodedVersion
	modelBytes, err := json.Marshal(modelVersion)
	if err != nil {
		return nil, fmt.Errorf("encode embedded model: %w", err)
	}
	model["model"] = modelBytes
	updatedModel, err := json.Marshal(model)
	if err != nil {
		return nil, fmt.Errorf("encode relationship model: %w", err)
	}
	relationship["model"] = updatedModel
	relationshipBytes, err := json.MarshalIndent(relationship, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode relationship: %w", err)
	}
	return append(relationshipBytes, '\n'), nil
}
