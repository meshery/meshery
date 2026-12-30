// Copyright Meshery Authors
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

package design

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

// lintRegistry is a local directory of model definitions, laid out like
// models/ in the Meshery repository:
// <model>/<model version>/<definition version>/components/<Kind>.json
type lintRegistry struct {
	dir         string
	fsys        fs.FS
	files       map[string]map[string][]string // model name -> kind -> definition files
	definitions map[string]lintDefinition      // file -> its content, read on first use
}

// lintDefinition holds the fields of a component definition that lint uses.
type lintDefinition struct {
	Status string `json:"status"`
	Model  struct {
		Status string `json:"status"`
		Model  struct {
			Version string `json:"version"`
		} `json:"model"`
	} `json:"model"`
	Component struct {
		Version string `json:"version"`
		Schema  string `json:"schema"`
	} `json:"component"`
}

// lintComponentRef is what a component in a design says it is.
type lintComponentRef struct {
	model, modelVersion, kind, apiVersion string
}

func newLintRegistry(dir string) (*lintRegistry, error) {
	r := &lintRegistry{
		dir:         dir,
		fsys:        os.DirFS(dir),
		files:       map[string]map[string][]string{},
		definitions: map[string]lintDefinition{},
	}
	files, err := fs.Glob(r.fsys, "*/*/*/components/*.json")
	if err != nil {
		return nil, utils.ErrFileRead(err)
	}
	if len(files) == 0 {
		return nil, utils.ErrInvalidArgument(fmt.Errorf("no component definitions found in --models-dir %q, expected <model>/<model version>/<definition version>/components/<Kind>.json", dir))
	}
	for _, file := range files {
		model, _, _ := strings.Cut(file, "/")
		if r.files[model] == nil {
			r.files[model] = map[string][]string{}
		}
		kind := strings.TrimSuffix(path.Base(file), ".json")
		r.files[model][kind] = append(r.files[model][kind], file)
	}
	return r, nil
}

func (r *lintRegistry) read(file string) (lintDefinition, error) {
	if definition, ok := r.definitions[file]; ok {
		return definition, nil
	}
	var definition lintDefinition
	content, err := fs.ReadFile(r.fsys, file)
	if err != nil {
		return definition, err
	}
	if err := json.Unmarshal(content, &definition); err != nil {
		return definition, fmt.Errorf("%s: %w", file, err)
	}
	r.definitions[file] = definition
	return definition, nil
}

// lintRegistration reports a component that the registry does not define. For
// one that it does, it returns the schema, which can be empty. It matches the
// way the server's selector.GetDefinition does: model, kind and apiVersion have
// to match, and the model version only picks between several matches. Ignored
// models and components are skipped, because the server does not register them.
func lintRegistration(report *lintReport, registry *lintRegistry, path, label string, ref lintComponentRef) (schema string, found bool) {
	kinds, ok := registry.files[ref.model]
	if !ok {
		report.add(lintSeverityError, "unknown-model", path+"/model", "%s: model %q is not in %s", label, ref.model, registry.dir)
		return "", false
	}

	var apiVersions []string
	// The server looks a kind up by the part before its first dot.
	kind, _, _ := strings.Cut(ref.kind, ".")
	for _, file := range kinds[kind] {
		definition, err := registry.read(file)
		if err != nil {
			report.add(lintSeverityWarning, "unknown-component", path+"/component", "%s: its definition cannot be read, so it was not checked: %s", label, err)
			return "", false
		}
		if definition.Status != "enabled" || definition.Model.Status == "ignored" {
			continue
		}
		if definition.Component.Version != ref.apiVersion {
			if !slices.Contains(apiVersions, definition.Component.Version) {
				apiVersions = append(apiVersions, definition.Component.Version)
			}
			continue
		}
		schema, found = definition.Component.Schema, true
		if definition.Model.Model.Version == ref.modelVersion {
			break
		}
	}

	switch {
	case found:
	case len(apiVersions) > 0:
		report.add(lintSeverityError, "unknown-component", path+"/component/version", "%s: kind %s of model %s has no apiVersion %q in %s, only %s", label, kind, ref.model, ref.apiVersion, registry.dir, strings.Join(apiVersions, ", "))
	default:
		report.add(lintSeverityError, "unknown-component", path+"/component/kind", "%s: model %s has no enabled component of kind %q in %s", label, ref.model, kind, registry.dir)
	}
	return schema, found
}
