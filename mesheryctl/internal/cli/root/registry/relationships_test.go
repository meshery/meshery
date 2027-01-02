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
	"slices"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

func TestCarryForwardRelationshipsToNewModelVersion(t *testing.T) {
	modelsPath := t.TempDir()
	modelPath := filepath.Join(modelsPath, "sample-model")
	previousRelationships := filepath.Join(modelPath, "v1.2.0", defVersion, "relationships")
	if err := os.MkdirAll(previousRelationships, 0755); err != nil {
		t.Fatal(err)
	}

	previousDefinition := []byte(`{"name":"sample-edge","model":{"name":"sample-model","model":{"version":"v1.2.0"}}}`)
	previousPath := filepath.Join(previousRelationships, "sample-edge.json")
	if err := os.WriteFile(previousPath, previousDefinition, 0644); err != nil {
		t.Fatal(err)
	}

	before, err := snapshotModelVersions(modelsPath)
	if err != nil {
		t.Fatalf("snapshot model versions: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(modelPath, "v1.3.0", defVersion, "components"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := carryForwardRelationships(modelsPath, before); err != nil {
		t.Fatalf("carry forward relationships: %v", err)
	}

	carriedPath := filepath.Join(modelPath, "v1.3.0", defVersion, "relationships", "sample-edge.json")
	carriedDefinition, err := os.ReadFile(carriedPath)
	if err != nil {
		t.Fatalf("read carried relationship: %v", err)
	}
	var relationship struct {
		Name  string `json:"name"`
		Model struct {
			Model struct {
				Version string `json:"version"`
			} `json:"model"`
		} `json:"model"`
	}
	if err := json.Unmarshal(carriedDefinition, &relationship); err != nil {
		t.Fatalf("decode carried relationship: %v", err)
	}
	if relationship.Name != "sample-edge" {
		t.Errorf("carried relationship name = %q, want sample-edge", relationship.Name)
	}
	if relationship.Model.Model.Version != "v1.3.0" {
		t.Errorf("embedded model version = %q, want v1.3.0", relationship.Model.Model.Version)
	}

	unchangedDefinition, err := os.ReadFile(previousPath)
	if err != nil {
		t.Fatalf("read previous relationship: %v", err)
	}
	if string(unchangedDefinition) != string(previousDefinition) {
		t.Errorf("previous relationship was modified: got %s, want %s", unchangedDefinition, previousDefinition)
	}
}

func TestCarryForwardRelationshipsMergesMissingDefinitions(t *testing.T) {
	modelsPath := t.TempDir()
	modelPath := filepath.Join(modelsPath, "sample-model")
	previousRelationships := filepath.Join(modelPath, "v1.2.0", defVersion, "relationships")
	if err := os.MkdirAll(previousRelationships, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"inherited-edge.json", "generated-edge.json"} {
		definition := []byte(`{"model":{"model":{"version":"v1.2.0"}}}`)
		if err := os.WriteFile(filepath.Join(previousRelationships, name), definition, 0644); err != nil {
			t.Fatal(err)
		}
	}

	before, err := snapshotModelVersions(modelsPath)
	if err != nil {
		t.Fatalf("snapshot model versions: %v", err)
	}
	newRelationships := filepath.Join(modelPath, "v1.3.0", defVersion, "relationships")
	if err := os.MkdirAll(newRelationships, 0755); err != nil {
		t.Fatal(err)
	}
	generatedDefinition := []byte(`{"model":{"model":{"version":"v1.3.0"}},"source":"generated"}`)
	if err := os.WriteFile(filepath.Join(newRelationships, "generated-edge.json"), generatedDefinition, 0644); err != nil {
		t.Fatal(err)
	}
	newOnlyDefinition := []byte(`{"model":{"model":{"version":"v1.3.0"}},"source":"generated"}`)
	if err := os.WriteFile(filepath.Join(newRelationships, "new-edge.json"), newOnlyDefinition, 0644); err != nil {
		t.Fatal(err)
	}

	if err := carryForwardRelationships(modelsPath, before); err != nil {
		t.Fatalf("carry forward relationships: %v", err)
	}

	inheritedDefinition, err := os.ReadFile(filepath.Join(newRelationships, "inherited-edge.json"))
	if err != nil {
		t.Fatalf("read inherited relationship: %v", err)
	}
	var inherited struct {
		Model struct {
			Model struct {
				Version string `json:"version"`
			} `json:"model"`
		} `json:"model"`
	}
	if err := json.Unmarshal(inheritedDefinition, &inherited); err != nil {
		t.Fatalf("decode inherited relationship: %v", err)
	}
	if inherited.Model.Model.Version != "v1.3.0" {
		t.Errorf("inherited relationship version = %q, want v1.3.0", inherited.Model.Model.Version)
	}

	got, err := os.ReadFile(filepath.Join(newRelationships, "generated-edge.json"))
	if err != nil {
		t.Fatalf("read generated relationship: %v", err)
	}
	if string(got) != string(generatedDefinition) {
		t.Errorf("generated relationship changed: got %s, want %s", got, generatedDefinition)
	}
	got, err = os.ReadFile(filepath.Join(newRelationships, "new-edge.json"))
	if err != nil {
		t.Fatalf("read new generated relationship: %v", err)
	}
	if string(got) != string(newOnlyDefinition) {
		t.Errorf("new generated relationship changed: got %s, want %s", got, newOnlyDefinition)
	}
}

func TestCarryForwardRelationshipsSkipsRemovedComponentKinds(t *testing.T) {
	modelsPath := t.TempDir()
	modelPath := filepath.Join(modelsPath, "sample-model")
	previousRelationships := filepath.Join(modelPath, "v1.2.0", defVersion, "relationships")
	if err := os.MkdirAll(previousRelationships, 0755); err != nil {
		t.Fatal(err)
	}
	staleDefinition := []byte(`{"model":{"model":{"version":"v1.2.0"}},"selectors":[{"allow":{"from":[{"kind":"ExistingKind","model":{"name":"sample-model"}}],"to":[{"kind":"RemovedKind","model":{"name":"sample-model"}}]}}]}`)
	if err := os.WriteFile(filepath.Join(previousRelationships, "stale-edge.json"), staleDefinition, 0644); err != nil {
		t.Fatal(err)
	}
	externalDefinition := []byte(`{"model":{"model":{"version":"v1.2.0"}},"selectors":[{"allow":{"from":[{"kind":"ExistingKind","model":{"name":"sample-model"}}],"to":[{"kind":"ExternalKind","model":{"name":"another-model"}}]}}]}`)
	if err := os.WriteFile(filepath.Join(previousRelationships, "external-edge.json"), externalDefinition, 0644); err != nil {
		t.Fatal(err)
	}
	unlistedDefinition := []byte(`{"model":{"model":{"version":"v1.2.0"}},"selectors":[{"allow":{"from":[{"kind":"ExistingKind","model":{"name":"sample-model"}}],"to":[{"kind":"UnlistedKind","model":{"name":"sample-model"}}]}}]}`)
	if err := os.WriteFile(filepath.Join(previousRelationships, "unlisted-edge.json"), unlistedDefinition, 0644); err != nil {
		t.Fatal(err)
	}
	previousComponents := filepath.Join(modelPath, "v1.2.0", defVersion, "components")
	if err := os.MkdirAll(previousComponents, 0755); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"ExistingKind", "RemovedKind"} {
		if err := os.WriteFile(filepath.Join(previousComponents, kind+".json"), []byte(`{"component":{"kind":"`+kind+`"}}`), 0644); err != nil {
			t.Fatal(err)
		}
	}

	before, err := snapshotModelVersions(modelsPath)
	if err != nil {
		t.Fatalf("snapshot model versions: %v", err)
	}
	components := filepath.Join(modelPath, "v1.3.0", defVersion, "components")
	if err := os.MkdirAll(components, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(components, "ExistingKind.json"), []byte(`{"component":{"kind":"ExistingKind"}}`), 0644); err != nil {
		t.Fatal(err)
	}

	if err := carryForwardRelationships(modelsPath, before); err != nil {
		t.Fatalf("carry forward relationships: %v", err)
	}
	newRelationships := filepath.Join(modelPath, "v1.3.0", defVersion, "relationships")
	if _, err := os.Stat(filepath.Join(newRelationships, "stale-edge.json")); !os.IsNotExist(err) {
		t.Errorf("relationship referencing a removed component kind was copied; stat error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(newRelationships, "external-edge.json")); err != nil {
		t.Errorf("relationship referencing another model's kind was not copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(newRelationships, "unlisted-edge.json")); err != nil {
		t.Errorf("relationship referencing a kind absent from both versions was not copied: %v", err)
	}
}

func TestCarryForwardRelationshipsOnlyTouchesNewVersions(t *testing.T) {
	modelsPath := t.TempDir()
	modelPath := filepath.Join(modelsPath, "sample-model")
	relationships := filepath.Join(modelPath, "v1.2.0", defVersion, "relationships")
	if err := os.MkdirAll(relationships, 0755); err != nil {
		t.Fatal(err)
	}
	definition := []byte(`{"model":{"model":{"version":"v1.2.0"}}}`)
	if err := os.WriteFile(filepath.Join(relationships, "edge.json"), definition, 0644); err != nil {
		t.Fatal(err)
	}
	existingComponents := filepath.Join(modelPath, "v1.3.0", defVersion, "components")
	if err := os.MkdirAll(existingComponents, 0755); err != nil {
		t.Fatal(err)
	}

	before, err := snapshotModelVersions(modelsPath)
	if err != nil {
		t.Fatalf("snapshot model versions: %v", err)
	}
	if err := carryForwardRelationships(modelsPath, before); err != nil {
		t.Fatalf("carry forward relationships: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(relationships, "edge.json"))
	if err != nil {
		t.Fatalf("read existing relationship: %v", err)
	}
	if string(got) != string(definition) {
		t.Errorf("existing relationship changed: got %s, want %s", got, definition)
	}
	if _, err := os.Stat(filepath.Join(modelPath, "v1.3.0", defVersion, "relationships", "edge.json")); !os.IsNotExist(err) {
		t.Errorf("relationship was copied into a version that existed before generation; stat error = %v", err)
	}
}

func TestRelationshipKindsMissingFromModelChecksMatchSelectors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "policy-edge.json")
	definition := []byte(`{"selectors":[{"allow":{"from":[{"kind":"Pod","match":{"from":[{"kind":"self"}],"to":[{"kind":"NetworkPolicy"}]}}],"to":[{"kind":"Pod"}]}}]}`)
	if err := os.WriteFile(path, definition, 0644); err != nil {
		t.Fatal(err)
	}

	previousKinds := map[string]struct{}{"Pod": {}, "NetworkPolicy": {}}
	componentKinds := map[string]struct{}{"Pod": {}}
	missing, err := relationshipKindsMissingFromModel(path, "sample-model", previousKinds, componentKinds)
	if err != nil {
		t.Fatalf("check relationship kinds: %v", err)
	}
	if len(missing) != 1 || missing[0] != "NetworkPolicy" {
		t.Errorf("missing kinds = %v, want [NetworkPolicy]", missing)
	}
}

func TestCopyRelationshipsRemovesPartialWrites(t *testing.T) {
	source := filepath.Join(t.TempDir(), "relationships")
	if err := os.MkdirAll(source, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a-edge.json", "b-edge.json"} {
		if err := os.WriteFile(filepath.Join(source, name), []byte(`{"model":{"model":{"version":"v1.2.0"}}}`), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(source, "c-unversioned.json"), []byte(`{"model":{"name":"sample-model"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	files, err := relationshipFiles(source)
	if err != nil {
		t.Fatal(err)
	}

	destination := filepath.Join(t.TempDir(), "relationships")
	// A directory with the second file's name makes its create fail after
	// the first file has been written.
	if err := os.MkdirAll(filepath.Join(destination, "b-edge.json"), 0755); err != nil {
		t.Fatal(err)
	}

	err = copyRelationships(files, source, destination, "v1.3.0")
	if err == nil {
		t.Fatal("copy relationships succeeded, want an error")
	}
	if !strings.Contains(err.Error(), "c-unversioned.json") {
		t.Errorf("error %q does not report the unversioned relationship", err)
	}
	if _, err := os.Stat(filepath.Join(destination, "a-edge.json")); !os.IsNotExist(err) {
		t.Errorf("partially copied relationship was left behind; stat error = %v", err)
	}
}

func TestCarryForwardRelationshipsCopiesValidFilesWhenOneIsMalformed(t *testing.T) {
	modelsPath := t.TempDir()
	modelPath := filepath.Join(modelsPath, "sample-model")
	previousRelationships := filepath.Join(modelPath, "v1.2.0", defVersion, "relationships")
	if err := os.MkdirAll(previousRelationships, 0755); err != nil {
		t.Fatal(err)
	}
	definitions := map[string]string{
		"valid-edge.json":       `{"model":{"model":{"version":"v1.2.0"}}}`,
		"malformed-edge.json":   `{"model":`,
		"unversioned-edge.json": `{"model":{"name":"sample-model"}}`,
		"empty-model-edge.json": `{"model":{"model":{}}}`,
	}
	for name, definition := range definitions {
		if err := os.WriteFile(filepath.Join(previousRelationships, name), []byte(definition), 0644); err != nil {
			t.Fatal(err)
		}
	}

	before, err := snapshotModelVersions(modelsPath)
	if err != nil {
		t.Fatalf("snapshot model versions: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(modelPath, "v1.3.0", defVersion, "components"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := carryForwardRelationships(modelsPath, before); err == nil {
		t.Error("carry forward relationships succeeded, want an error for the malformed files")
	}
	newRelationships := filepath.Join(modelPath, "v1.3.0", defVersion, "relationships")
	if _, err := os.Stat(filepath.Join(newRelationships, "valid-edge.json")); err != nil {
		t.Errorf("valid relationship was not copied: %v", err)
	}
	for _, name := range []string{"malformed-edge.json", "unversioned-edge.json", "empty-model-edge.json"} {
		if _, err := os.Stat(filepath.Join(newRelationships, name)); !os.IsNotExist(err) {
			t.Errorf("%s was copied; stat error = %v", name, err)
		}
	}
}

func TestModelComponentKindsReadsDeclaredKind(t *testing.T) {
	components := t.TempDir()
	// Mirrors models/meshery-dev-icons, where "digital ocean.json" declares
	// the kind "digital-ocean".
	if err := os.WriteFile(filepath.Join(components, "digital ocean.json"), []byte(`{"component":{"kind":"digital-ocean"}}`), 0644); err != nil {
		t.Fatal(err)
	}

	kinds, err := modelComponentKinds(components)
	if err != nil {
		t.Fatalf("read component kinds: %v", err)
	}
	if _, ok := kinds["digital-ocean"]; !ok || len(kinds) != 1 {
		t.Errorf("component kinds = %v, want only digital-ocean", kinds)
	}
}

func TestCarryForwardRelationshipsSkipsFailedVersionAsSource(t *testing.T) {
	modelsPath := t.TempDir()
	modelPath := filepath.Join(modelsPath, "sample-model")
	previousRelationships := filepath.Join(modelPath, "v1.2.0", defVersion, "relationships")
	if err := os.MkdirAll(previousRelationships, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(previousRelationships, "edge.json"), []byte(`{"model":{"model":{"version":"v1.2.0"}}}`), 0644); err != nil {
		t.Fatal(err)
	}

	before, err := snapshotModelVersions(modelsPath)
	if err != nil {
		t.Fatalf("snapshot model versions: %v", err)
	}
	// v1.3.0 fails because one of its component files can't be decoded.
	failedComponents := filepath.Join(modelPath, "v1.3.0", defVersion, "components")
	if err := os.MkdirAll(failedComponents, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(failedComponents, "Broken.json"), []byte(`{"component":`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(modelPath, "v1.4.0", defVersion, "components"), 0755); err != nil {
		t.Fatal(err)
	}

	err = carryForwardRelationships(modelsPath, before)
	if err == nil {
		t.Fatal("carry forward relationships succeeded, want an error for v1.3.0")
	}
	if !strings.Contains(err.Error(), filepath.Join(modelPath, "v1.4.0")) {
		t.Errorf("error does not report v1.4.0 as incomplete: %v", err)
	}

	carried, readErr := os.ReadFile(filepath.Join(modelPath, "v1.4.0", defVersion, "relationships", "edge.json"))
	if readErr != nil {
		t.Fatalf("v1.4.0 did not fall back to v1.2.0: %v", readErr)
	}
	var relationship struct {
		Model struct {
			Model struct {
				Version string `json:"version"`
			} `json:"model"`
		} `json:"model"`
	}
	if err := json.Unmarshal(carried, &relationship); err != nil {
		t.Fatalf("decode carried relationship: %v", err)
	}
	if relationship.Model.Model.Version != "v1.4.0" {
		t.Errorf("embedded model version = %q, want v1.4.0", relationship.Model.Model.Version)
	}
}

// A version directory can be named after the upstream release file, which is not
// a semantic version. It must inherit relationships the same way as others do,
// or the version the server registers loses them.
func TestCarryForwardRelationshipsToNonSemverModelVersion(t *testing.T) {
	const (
		olderVersion    = "azureserviceoperator_customresourcedefinitions_v2.9.0.yaml"
		previousVersion = "azureserviceoperator_customresourcedefinitions_v2.13.0.yaml"
		newVersion      = "azureserviceoperator_customresourcedefinitions_v2.14.0.yaml"
	)

	modelsPath := t.TempDir()
	modelPath := filepath.Join(modelsPath, "azure-sample")
	// v2.9.0 sorts after v2.13.0 as plain text, so inheriting its relationship
	// would mean the version numbers were not compared as numbers.
	for version, name := range map[string]string{
		olderVersion:    "older-edge.json",
		previousVersion: "previous-edge.json",
	} {
		relationships := filepath.Join(modelPath, version, defVersion, "relationships")
		if err := os.MkdirAll(relationships, 0755); err != nil {
			t.Fatal(err)
		}
		definition := []byte(`{"model":{"model":{"version":"` + version + `"}}}`)
		if err := os.WriteFile(filepath.Join(relationships, name), definition, 0644); err != nil {
			t.Fatal(err)
		}
	}

	before, err := snapshotModelVersions(modelsPath)
	if err != nil {
		t.Fatalf("snapshot model versions: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(modelPath, newVersion, defVersion, "components"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := carryForwardRelationships(modelsPath, before); err != nil {
		t.Fatalf("carry forward relationships: %v", err)
	}

	newRelationships := filepath.Join(modelPath, newVersion, defVersion, "relationships")
	carried, err := os.ReadFile(filepath.Join(newRelationships, "previous-edge.json"))
	if err != nil {
		t.Fatalf("relationship was not carried from %s: %v", previousVersion, err)
	}
	var relationship struct {
		Model struct {
			Model struct {
				Version string `json:"version"`
			} `json:"model"`
		} `json:"model"`
	}
	if err := json.Unmarshal(carried, &relationship); err != nil {
		t.Fatalf("decode carried relationship: %v", err)
	}
	if relationship.Model.Model.Version != newVersion {
		t.Errorf("embedded model version = %q, want %q", relationship.Model.Model.Version, newVersion)
	}
	if _, err := os.Stat(filepath.Join(newRelationships, "older-edge.json")); !os.IsNotExist(err) {
		t.Errorf("relationship was carried from %s instead of the closest older version; stat error = %v", olderVersion, err)
	}
	if _, err := os.Stat(filepath.Join(modelPath, previousVersion, defVersion, "relationships", "older-edge.json")); !os.IsNotExist(err) {
		t.Errorf("relationship was copied into a version that existed before generation; stat error = %v", err)
	}
}

// writeRelationships creates a model version directory holding a relationship
// file for each name.
func writeRelationships(t *testing.T, modelPath, version string, names ...string) {
	t.Helper()
	relationships := filepath.Join(modelPath, version, defVersion, "relationships")
	if err := os.MkdirAll(relationships, 0755); err != nil {
		t.Fatal(err)
	}
	definition := []byte(`{"model":{"model":{"version":"` + version + `"}}}`)
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(relationships, name), definition, 0644); err != nil {
			t.Fatal(err)
		}
	}
}

// A directory without a version in its name must not lose its relationships
// when the model gets another version, and must not go unnoticed afterwards.
// f5-networks is the model on master in this state (meshery/meshery#25623).
func TestCarryForwardRelationshipsWithUnversionedDirectory(t *testing.T) {
	const f5Directory = "f5-bigip-ctlr-customresourcedefinitions.yml"

	tests := []struct {
		name        string
		existing    map[string][]string
		newVersion  string
		wantCarried []string
		wantWarning []string
	}{
		{
			name:        "first real version inherits and the old directory is stale",
			existing:    map[string][]string{f5Directory: {"a.json", "b.json"}},
			newVersion:  "v2.20.5",
			wantCarried: []string{"a.json", "b.json"},
			wantWarning: []string{f5Directory, "stale"},
		},
		{
			name:        "relationships that were not a source are reported",
			existing:    map[string][]string{f5Directory: {"a.json", "b.json"}, "v2.20.4": {"c.json"}},
			newVersion:  "v2.20.5",
			wantCarried: []string{"c.json"},
			wantWarning: []string{f5Directory, "was not given 2 of the 2 relationships"},
		},
		{
			name:        "only relationships missing from the new version are counted",
			existing:    map[string][]string{f5Directory: {"a.json", "b.json"}, "v2.20.4": {"b.json"}},
			newVersion:  "v2.20.5",
			wantCarried: []string{"b.json"},
			wantWarning: []string{f5Directory, "was not given 1 of the 2 relationships"},
		},
		{
			name:        "versions in file names are versions",
			existing:    map[string][]string{"crds_v2.9.0.yaml": {"a.json"}, "crds_v2.13.0.yaml": {"b.json"}},
			newVersion:  "v2.14.0",
			wantCarried: []string{"b.json"},
		},
		{
			name:        "release channel names are versions",
			existing:    map[string][]string{"edge-26.9.3": {"a.json"}, "edge-26.10.1": {"b.json"}},
			newVersion:  "edge-26.10.2",
			wantCarried: []string{"b.json"},
		},
		{
			name:        "four-part names are versions",
			existing:    map[string][]string{"v0.9.8.3": {"a.json"}, "v0.9.8.4": {"b.json"}},
			newVersion:  "v0.9.8.5",
			wantCarried: []string{"b.json"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			previousLog := utils.Log
			t.Cleanup(func() { utils.Log = previousLog })
			logs := utils.SetupMeshkitLoggerTesting(t, false)

			modelsPath := t.TempDir()
			modelPath := filepath.Join(modelsPath, "sample-model")
			for version, names := range tt.existing {
				writeRelationships(t, modelPath, version, names...)
			}
			before, err := snapshotModelVersions(modelsPath)
			if err != nil {
				t.Fatalf("snapshot model versions: %v", err)
			}
			if err := os.MkdirAll(filepath.Join(modelPath, tt.newVersion, defVersion, "components"), 0755); err != nil {
				t.Fatal(err)
			}

			if err := carryForwardRelationships(modelsPath, before); err != nil {
				t.Fatalf("carry forward relationships: %v", err)
			}

			files, err := relationshipFiles(filepath.Join(modelPath, tt.newVersion, defVersion, "relationships"))
			if err != nil {
				t.Fatalf("read carried relationships: %v", err)
			}
			carried := make([]string, 0, len(files))
			for _, file := range files {
				carried = append(carried, file.Name())
			}
			if !slices.Equal(carried, tt.wantCarried) {
				t.Errorf("carried relationships = %v, want %v", carried, tt.wantCarried)
			}
			if len(tt.wantWarning) == 0 && logs.Len() > 0 {
				t.Errorf("unexpected warning: %s", logs)
			}
			for _, want := range tt.wantWarning {
				if !strings.Contains(logs.String(), want) {
					t.Errorf("warning %q does not contain %q", logs, want)
				}
			}
		})
	}
}

// Relationships inherited through an intermediate version are not missing, so
// the old directory is only stale for every version after the first.
func TestCarryForwardRelationshipsThroughIntermediateVersion(t *testing.T) {
	const f5Directory = "f5-bigip-ctlr-customresourcedefinitions.yml"

	previousLog := utils.Log
	t.Cleanup(func() { utils.Log = previousLog })
	logs := utils.SetupMeshkitLoggerTesting(t, false)

	modelsPath := t.TempDir()
	modelPath := filepath.Join(modelsPath, "f5-networks")
	names := []string{"a.json", "b.json"}
	writeRelationships(t, modelPath, f5Directory, names...)

	for _, newVersion := range []string{"v2.20.5", "v2.20.6"} {
		logs.Reset()
		before, err := snapshotModelVersions(modelsPath)
		if err != nil {
			t.Fatalf("snapshot model versions: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(modelPath, newVersion, defVersion, "components"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := carryForwardRelationships(modelsPath, before); err != nil {
			t.Fatalf("carry forward relationships to %s: %v", newVersion, err)
		}

		for _, name := range names {
			if _, err := os.Stat(filepath.Join(modelPath, newVersion, defVersion, "relationships", name)); err != nil {
				t.Errorf("%s does not hold %s: %v", newVersion, name, err)
			}
		}
		for _, want := range []string{newVersion, f5Directory, "stale"} {
			if !strings.Contains(logs.String(), want) {
				t.Errorf("warning for %s %q does not contain %q", newVersion, logs, want)
			}
		}
		if strings.Contains(logs.String(), "was not given") {
			t.Errorf("%s holds every relationship but was reported as missing some: %s", newVersion, logs)
		}
	}
}

// A failed carry-forward must not advise removing the directory that still
// holds the only copy of the relationships.
func TestCarryForwardRelationshipsKeepsSourceOfFailedVersion(t *testing.T) {
	previousLog := utils.Log
	t.Cleanup(func() { utils.Log = previousLog })
	logs := utils.SetupMeshkitLoggerTesting(t, false)

	modelsPath := t.TempDir()
	modelPath := filepath.Join(modelsPath, "sample-model")
	writeRelationships(t, modelPath, "sample-crds.yml", "a.json")
	malformed := filepath.Join(modelPath, "sample-crds.yml", defVersion, "relationships", "malformed.json")
	if err := os.WriteFile(malformed, []byte("{"), 0644); err != nil {
		t.Fatal(err)
	}
	before, err := snapshotModelVersions(modelsPath)
	if err != nil {
		t.Fatalf("snapshot model versions: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(modelPath, "v1.0.0", defVersion, "components"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := carryForwardRelationships(modelsPath, before); err == nil {
		t.Fatal("expected an error for the malformed relationship")
	}
	if strings.Contains(logs.String(), "stale") {
		t.Errorf("advised removing the source of a failed carry-forward: %s", logs)
	}
}

func TestHasVersion(t *testing.T) {
	tests := map[string]bool{
		"v2.20.5":           true,
		"1.35.0-rc.1":       true,
		"v2":                true,
		"v2.yaml":           true,
		"3-rc1.tgz":         true,
		"edge-26.10.1":      true,
		"v0.9.8.4":          true,
		"crds_v2.14.0.yaml": true,
		"f5-bigip-ctlr-customresourcedefinitions.yml": false,
		"k6.yaml": false,
		"master":  false,
	}
	for name, want := range tests {
		if got := hasVersion(name); got != want {
			t.Errorf("hasVersion(%q) = %t, want %t", name, got, want)
		}
	}
}

func TestCarryForwardBrandNewModelSkipRelationships(t *testing.T) {
	t.Run("warns explicitly when brand-new model has no pre-seeded relationships", func(t *testing.T) {
		previousLog := utils.Log
		t.Cleanup(func() { utils.Log = previousLog })
		logs := utils.SetupMeshkitLoggerTesting(t, false)

		modelsPath := t.TempDir()
		before, err := snapshotModelVersions(modelsPath)
		if err != nil {
			t.Fatalf("snapshot model versions: %v", err)
		}

		// Generation creates a brand-new model with components only (no relationships).
		newCompDir := filepath.Join(modelsPath, "brand-new-model", "v1.0.0", defVersion, "components")
		if err := os.MkdirAll(newCompDir, 0o755); err != nil {
			t.Fatal(err)
		}

		if err := carryForwardRelationshipsWithOptions(modelsPath, before, true); err != nil {
			t.Fatalf("carryForwardRelationshipsWithOptions failed: %v", err)
		}

		logText := logs.String()
		for _, want := range []string{"brand-new-model", "v1.0.0", "no pre-seeded relationships"} {
			if !strings.Contains(logText, want) {
				t.Errorf("warning log %q does not contain %q", logText, want)
			}
		}
	})

	t.Run("preserves pre-seeded relationships on brand-new model without warning", func(t *testing.T) {
		previousLog := utils.Log
		t.Cleanup(func() { utils.Log = previousLog })
		logs := utils.SetupMeshkitLoggerTesting(t, false)

		modelsPath := t.TempDir()
		before, err := snapshotModelVersions(modelsPath)
		if err != nil {
			t.Fatalf("snapshot model versions: %v", err)
		}

		modelPath := filepath.Join(modelsPath, "preseeded-model")
		writeRelationships(t, modelPath, "v1.0.0", "preseeded-edge.json")
		if err := os.MkdirAll(filepath.Join(modelPath, "v1.0.0", defVersion, "components"), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := carryForwardRelationshipsWithOptions(modelsPath, before, true); err != nil {
			t.Fatalf("carryForwardRelationshipsWithOptions failed: %v", err)
		}

		if _, err := os.Stat(filepath.Join(modelPath, "v1.0.0", defVersion, "relationships", "preseeded-edge.json")); err != nil {
			t.Errorf("pre-seeded relationship was not preserved: %v", err)
		}
		if logs.Len() > 0 {
			t.Errorf("expected no warning for brand-new model with pre-seeded relationships, got: %s", logs.String())
		}
	})

	t.Run("reports a relationships directory that cannot be read", func(t *testing.T) {
		modelsPath := t.TempDir()
		// A file with the directory's name is in the way.
		versionPath := filepath.Join(modelsPath, "brand-new-model", "v1.0.0", defVersion)
		if err := os.MkdirAll(versionPath, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(versionPath, "relationships"), nil, 0o644); err != nil {
			t.Fatal(err)
		}

		err := carryForwardRelationshipsWithOptions(modelsPath, modelVersions{}, true)
		if code := meshkiterrors.GetCode(err); code != ErrReadModelFilesCode {
			t.Errorf("code = %q, want %q: %v", code, ErrReadModelFilesCode, err)
		}
	})

	t.Run("existing model gaining a new version carries forward without brand-new warning", func(t *testing.T) {
		previousLog := utils.Log
		t.Cleanup(func() { utils.Log = previousLog })
		logs := utils.SetupMeshkitLoggerTesting(t, false)

		modelsPath := t.TempDir()
		modelPath := filepath.Join(modelsPath, "existing-model")
		writeRelationships(t, modelPath, "v1.0.0", "edge.json")

		before, err := snapshotModelVersions(modelsPath)
		if err != nil {
			t.Fatalf("snapshot model versions: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(modelPath, "v1.1.0", defVersion, "components"), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := carryForwardRelationshipsWithOptions(modelsPath, before, true); err != nil {
			t.Fatalf("carryForwardRelationshipsWithOptions failed: %v", err)
		}

		if _, err := os.Stat(filepath.Join(modelPath, "v1.1.0", defVersion, "relationships", "edge.json")); err != nil {
			t.Errorf("relationship was not carried forward: %v", err)
		}
		if strings.Contains(logs.String(), "brand-new model") {
			t.Errorf("unexpected brand-new model warning for existing model: %s", logs.String())
		}
	})
}

// leafErrors returns the errors joined in err, at any depth.
func leafErrors(err error) []error {
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return []error{err}
	}
	var leaves []error
	for _, inner := range joined.Unwrap() {
		leaves = append(leaves, leafErrors(inner)...)
	}
	return leaves
}

func TestCarryForwardRelationshipsReportsMeshKitErrors(t *testing.T) {
	type wantError struct {
		code     string
		mentions []string
		cause    error
	}
	write := func(t *testing.T, data string, path ...string) {
		t.Helper()
		file := filepath.Join(path...)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	const component = `{"component":{"kind":"Pod"}}`

	// Every case starts from v1.2.0 with one valid relationship and creates
	// newer versions in arrange, which runs after the snapshot.
	tests := []struct {
		name string
		// source, if set, is a second relationship of v1.2.0, broken.json.
		source  string
		arrange func(t *testing.T, modelPath string)
		want    []wantError
	}{
		{
			name:   "malformed relationship",
			source: `{"model":`,
			arrange: func(t *testing.T, modelPath string) {
				write(t, component, modelPath, "v1.3.0", defVersion, "components", "Pod.json")
			},
			want: []wantError{
				{code: ErrReadModelFilesCode, mentions: []string{"broken.json"}},
				{code: ErrIncompleteVersionCode, mentions: []string{"sample-model v1.3.0 is incomplete"}},
			},
		},
		{
			name:   "relationship without a model version",
			source: `{"model":{"name":"sample-model"}}`,
			arrange: func(t *testing.T, modelPath string) {
				write(t, component, modelPath, "v1.3.0", defVersion, "components", "Pod.json")
			},
			want: []wantError{
				{code: ErrReadModelFilesCode, mentions: []string{"broken.json", "no embedded model version"}},
				{code: ErrIncompleteVersionCode, mentions: []string{"sample-model v1.3.0 is incomplete"}},
			},
		},
		{
			name: "relationship that cannot be written",
			arrange: func(t *testing.T, modelPath string) {
				// A directory with the relationship's name is in the way.
				if err := os.MkdirAll(filepath.Join(modelPath, "v1.3.0", defVersion, "relationships", "edge.json"), 0755); err != nil {
					t.Fatal(err)
				}
			},
			want: []wantError{
				{code: ErrWriteRelationshipsCode, mentions: []string{"edge.json"}, cause: os.ErrExist},
				{code: ErrIncompleteVersionCode, mentions: []string{"sample-model v1.3.0 is incomplete"}},
			},
		},
		{
			name: "older version from the same run failed",
			arrange: func(t *testing.T, modelPath string) {
				write(t, `{"component":`, modelPath, "v1.3.0", defVersion, "components", "Broken.json")
				write(t, component, modelPath, "v1.4.0", defVersion, "components", "Pod.json")
			},
			want: []wantError{
				{code: ErrReadModelFilesCode, mentions: []string{"Broken.json"}},
				{code: ErrIncompleteVersionCode, mentions: []string{"sample-model v1.3.0 is incomplete"}},
				{code: ErrIncompleteVersionCode, mentions: []string{"sample-model v1.4.0 is incomplete", "did not inherit from v1.3.0"}},
			},
		},
		{
			name:   "both the carry-forward and the older version failed",
			source: `{"model":`,
			arrange: func(t *testing.T, modelPath string) {
				write(t, component, modelPath, "v1.3.0", defVersion, "components", "Pod.json")
				write(t, component, modelPath, "v1.4.0", defVersion, "components", "Pod.json")
			},
			want: []wantError{
				{code: ErrReadModelFilesCode, mentions: []string{"broken.json"}},
				{code: ErrIncompleteVersionCode, mentions: []string{"sample-model v1.3.0 is incomplete"}},
				{code: ErrReadModelFilesCode, mentions: []string{"broken.json"}},
				{code: ErrIncompleteVersionCode, mentions: []string{"sample-model v1.4.0 is incomplete", "did not inherit from v1.3.0"}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			modelsPath := t.TempDir()
			modelPath := filepath.Join(modelsPath, "sample-model")
			writeRelationships(t, modelPath, "v1.2.0", "edge.json")
			if tt.source != "" {
				write(t, tt.source, modelPath, "v1.2.0", defVersion, "relationships", "broken.json")
			}
			before, err := snapshotModelVersions(modelsPath)
			if err != nil {
				t.Fatalf("snapshot model versions: %v", err)
			}
			tt.arrange(t, modelPath)

			err = carryForwardRelationships(modelsPath, before)
			if err == nil {
				t.Fatal("carry forward relationships succeeded, want an error")
			}
			if got := meshkiterrors.GetCode(err); got != tt.want[0].code {
				t.Errorf("code of the returned error = %q, want %q", got, tt.want[0].code)
			}
			got := leafErrors(err)
			if len(got) != len(tt.want) {
				t.Fatalf("got %d errors, want %d: %v", len(got), len(tt.want), err)
			}
			// Each incomplete version is named once, and the retry guidance is
			// given once for each of them.
			incomplete := 0
			for _, version := range []string{"v1.3.0", "v1.4.0"} {
				named := fmt.Sprintf("is incomplete (%q)", filepath.Join(modelPath, version))
				want := 0
				if _, err := os.Stat(filepath.Join(modelPath, version)); err == nil {
					want = 1
				}
				if n := strings.Count(err.Error(), named); n != want {
					t.Errorf("%s is named as incomplete %d times, want %d: %v", version, n, want, err)
				}
				incomplete += want
			}
			if n := strings.Count(err.Error(), "remove the incomplete version directory and rerun"); n != incomplete {
				t.Errorf("retry guidance is given %d times, want %d: %v", n, incomplete, err)
			}
			for i, want := range tt.want {
				if code := meshkiterrors.GetCode(got[i]); code != want.code {
					t.Errorf("error %d has code %q, want %q", i, code, want.code)
				}
				for _, text := range want.mentions {
					if !strings.Contains(meshkiterrors.GetLDescription(got[i]), text) {
						t.Errorf("error %d does not mention %q: %v", i, text, got[i])
					}
				}
				if want.cause != nil && !errors.Is(got[i], want.cause) {
					t.Errorf("error %d does not keep its cause %v: %v", i, want.cause, got[i])
				}
				// A MeshKit error inside another repeats its cause and remediation.
				if n := strings.Count(got[i].Error(), "Suggested Remediation"); n != 1 {
					t.Errorf("error %d has %d remediations, want 1: %v", i, n, got[i])
				}
			}
		})
	}
}

func TestSnapshotModelVersionsReportsUnreadableDirectory(t *testing.T) {
	modelsPath := filepath.Join(t.TempDir(), "models")
	versions, err := snapshotModelVersions(modelsPath)
	if err != nil || len(versions) != 0 {
		t.Fatalf("missing models directory: got %v, %v, want no versions and no error", versions, err)
	}

	if err := os.WriteFile(modelsPath, nil, 0644); err != nil {
		t.Fatal(err)
	}
	_, err = snapshotModelVersions(modelsPath)
	if code := meshkiterrors.GetCode(err); code != ErrReadModelVersionsCode {
		t.Errorf("code = %q, want %q: %v", code, ErrReadModelVersionsCode, err)
	}
}

func TestCarryForwardRelationshipsWithoutRelationships(t *testing.T) {
	modelsPath := t.TempDir()
	modelPath := filepath.Join(modelsPath, "sample-model")
	if err := os.MkdirAll(filepath.Join(modelPath, "v1.2.0", defVersion), 0755); err != nil {
		t.Fatal(err)
	}
	before, err := snapshotModelVersions(modelsPath)
	if err != nil {
		t.Fatalf("snapshot model versions: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(modelPath, "v1.3.0", defVersion), 0755); err != nil {
		t.Fatal(err)
	}
	if err := carryForwardRelationships(modelsPath, before); err != nil {
		t.Errorf("missing relationships directory: got %v, want no error", err)
	}
}
