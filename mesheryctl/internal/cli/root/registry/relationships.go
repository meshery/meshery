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
		return nil, ErrReadModelVersions(err, modelsPath)
	}

	for _, modelEntry := range entries {
		if !modelEntry.IsDir() {
			continue
		}
		modelPath := filepath.Join(modelsPath, modelEntry.Name())
		versionEntries, err := os.ReadDir(modelPath)
		if err != nil {
			return nil, ErrReadModelVersions(err, modelPath)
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
			carryErrors = append(carryErrors, ErrReadModelVersions(err, modelPath))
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

			newVersionPath := filepath.Join(modelPath, newVersion)
			var versionErrors []error
			if previousVersion != "" {
				if err := carryVersionRelationships(modelPath, modelName, previousVersion, newVersion); err != nil {
					versionErrors = append(versionErrors, err)
				}
			}
			if len(skipped) > 0 {
				versionErrors = append(versionErrors, ErrInheritRelationships(modelName, skipped, newVersionPath))
			}
			if len(versionErrors) > 0 {
				failed[newVersion] = struct{}{}
				carryErrors = append(carryErrors, versionErrors...)
				continue
			}
			// Only after a complete carry-forward, because it can advise
			// removing the directory the relationships came from.
			if err := warnUnversionedDirectories(modelPath, modelName, previousVersion, newVersion, versions); err != nil {
				carryErrors = append(carryErrors, err)
			}
		}
	}

	return errors.Join(carryErrors...)
}

// carryVersionRelationships copies the relationships of previousVersion that
// newVersion does not already have and whose component kinds it still has.
func carryVersionRelationships(modelPath, modelName, previousVersion, newVersion string) error {
	newVersionPath := filepath.Join(modelPath, newVersion)
	source := filepath.Join(modelPath, previousVersion, defVersion, "relationships")
	destination := filepath.Join(newVersionPath, defVersion, "relationships")
	files, err := relationshipFiles(source)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return ErrReadModelFiles(err, source, newVersionPath)
	}
	if len(files) == 0 {
		return nil
	}

	destinationFiles, err := relationshipFiles(destination)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ErrReadModelFiles(err, destination, newVersionPath)
	}
	existingFiles := make(map[string]struct{}, len(destinationFiles))
	for _, file := range destinationFiles {
		existingFiles[file.Name()] = struct{}{}
	}

	previousKinds, err := modelComponentKinds(filepath.Join(modelPath, previousVersion, defVersion, "components"), newVersionPath)
	if err != nil {
		return err
	}
	componentKinds, err := modelComponentKinds(filepath.Join(newVersionPath, defVersion, "components"), newVersionPath)
	if err != nil {
		return err
	}

	var checkErrors []error
	missingFiles := make([]os.DirEntry, 0, len(files))
	for _, file := range files {
		if _, exists := existingFiles[file.Name()]; exists {
			continue
		}
		staleKinds, err := relationshipKindsMissingFromModel(filepath.Join(source, file.Name()), modelName, newVersionPath, previousKinds, componentKinds)
		if err != nil {
			checkErrors = append(checkErrors, err)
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
	return errors.Join(append(checkErrors, copyRelationships(missingFiles, source, destination, newVersionPath))...)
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
			unversionedRelationships := filepath.Join(modelPath, version, defVersion, "relationships")
			files, err := relationshipFiles(unversionedRelationships)
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return ErrReadModelFiles(err, unversionedRelationships, "")
			}
			missing := 0
			for _, file := range files {
				path := filepath.Join(newRelationships, file.Name())
				if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
					missing++
				} else if err != nil {
					return ErrReadModelFiles(err, path, "")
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
// declares no kind. Errors name newVersionPath, the model version being filled.
func modelComponentKinds(directory, newVersionPath string) (map[string]struct{}, error) {
	files, err := relationshipFiles(directory)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]struct{}{}, nil
	}
	if err != nil {
		return nil, ErrReadModelFiles(err, directory, newVersionPath)
	}

	kinds := make(map[string]struct{}, len(files))
	for _, file := range files {
		path := filepath.Join(directory, file.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, ErrReadModelFiles(err, path, newVersionPath)
		}
		var definition struct {
			Component struct {
				Kind string `json:"kind"`
			} `json:"component"`
		}
		if err := json.Unmarshal(data, &definition); err != nil {
			return nil, ErrReadModelFiles(err, path, newVersionPath)
		}
		kind := definition.Component.Kind
		if kind == "" {
			kind = strings.TrimSuffix(file.Name(), ".json")
		}
		kinds[kind] = struct{}{}
	}
	return kinds, nil
}

func relationshipKindsMissingFromModel(path, modelName, newVersionPath string, previousKinds, componentKinds map[string]struct{}) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, ErrReadModelFiles(err, path, newVersionPath)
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
		return nil, ErrReadModelFiles(err, path, newVersionPath)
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
// directories use the same layout, so it serves both. The error is returned as
// is, because callers treat a missing directory as an empty one.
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
			return nil, err
		}
		if info.Mode().IsRegular() {
			files = append(files, entry)
		}
	}
	return files, nil
}

// copyRelationships copies the files that can be read and updated to the model
// version in newVersionPath, and reports the ones that cannot. A write failure
// is all or nothing: it removes the files this call already wrote so a version
// is never left half carried.
func copyRelationships(files []os.DirEntry, source, destination, newVersionPath string) error {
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
			readErrors = append(readErrors, ErrReadModelFiles(err, path, newVersionPath))
			continue
		}
		data, err = setRelationshipModelVersion(data, path, newVersionPath)
		if err != nil {
			readErrors = append(readErrors, err)
			continue
		}
		info, err := file.Info()
		if err != nil {
			readErrors = append(readErrors, ErrReadModelFiles(err, path, newVersionPath))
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
		return errors.Join(append(readErrors, ErrWriteRelationships(err, destination, newVersionPath))...)
	}

	written := make([]string, 0, len(copies))
	for _, file := range copies {
		path := filepath.Join(destination, file.name)
		if err := writeNewFile(path, newVersionPath, file.data, file.mode); err != nil {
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
func writeNewFile(path, newVersionPath string, data []byte, mode os.FileMode) error {
	output, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return ErrWriteRelationships(err, path, newVersionPath)
	}
	if _, err := output.Write(data); err != nil {
		_ = output.Close()
		_ = os.Remove(path)
		return ErrWriteRelationships(err, path, newVersionPath)
	}
	if err := output.Close(); err != nil {
		_ = os.Remove(path)
		return ErrWriteRelationships(err, path, newVersionPath)
	}
	return nil
}

// setRelationshipModelVersion sets the embedded model version of the relationship
// read from path to the version in newVersionPath.
func setRelationshipModelVersion(data []byte, path, newVersionPath string) ([]byte, error) {
	var relationship map[string]json.RawMessage
	if err := json.Unmarshal(data, &relationship); err != nil {
		return nil, ErrReadModelFiles(err, path, newVersionPath)
	}

	var model map[string]json.RawMessage
	if err := json.Unmarshal(relationship["model"], &model); err != nil || model == nil {
		return nil, ErrReadModelFiles(errors.New("relationship has no model definition"), path, newVersionPath)
	}
	var modelVersion map[string]json.RawMessage
	if err := json.Unmarshal(model["model"], &modelVersion); err != nil || modelVersion == nil {
		return nil, ErrReadModelFiles(errors.New("relationship has no embedded model version"), path, newVersionPath)
	}
	if _, ok := modelVersion["version"]; !ok {
		return nil, ErrReadModelFiles(errors.New("relationship has no embedded model version"), path, newVersionPath)
	}

	encodedVersion, err := json.Marshal(filepath.Base(newVersionPath))
	if err != nil {
		return nil, ErrReadModelFiles(err, path, newVersionPath)
	}
	modelVersion["version"] = encodedVersion
	modelBytes, err := json.Marshal(modelVersion)
	if err != nil {
		return nil, ErrReadModelFiles(err, path, newVersionPath)
	}
	model["model"] = modelBytes
	updatedModel, err := json.Marshal(model)
	if err != nil {
		return nil, ErrReadModelFiles(err, path, newVersionPath)
	}
	relationship["model"] = updatedModel
	relationshipBytes, err := json.MarshalIndent(relationship, "", "  ")
	if err != nil {
		return nil, ErrReadModelFiles(err, path, newVersionPath)
	}
	return append(relationshipBytes, '\n'), nil
}
