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
	"bytes"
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
// models/ in the Meshery repository. Each
// <model>/<model version>/<definition version>/ holds a model.json and
// components/<Kind>.json files.
type lintRegistry struct {
	dir         string
	fsys        fs.FS
	files       map[string][]string       // model name -> definition files
	definitions map[string]lintDefinition // file -> its content, read on first use
	mentions    map[[2]string][]string    // folder and kind -> result of mentioning
}

// lintDefinition holds the fields of a component definition that lint uses.
type lintDefinition struct {
	Status   string `json:"status"`
	Metadata struct {
		IsAnnotation bool `json:"isAnnotation"`
	} `json:"metadata"`
	Component struct {
		Kind    string `json:"kind"`
		Version string `json:"version"`
		Schema  string `json:"schema"`
	} `json:"component"`

	// model is read from model.json. The definition embeds a copy, but the
	// server registers the one in model.json and the copy can be out of date.
	model lintModel
}

type lintModel struct {
	Status string `json:"status"`
	Model  struct {
		Version string `json:"version"`
	} `json:"model"`
}

// lintComponentRef is what a component in a design says it is.
type lintComponentRef struct {
	model, modelVersion, kind, apiVersion string
}

func newLintRegistry(dir string) (*lintRegistry, error) {
	r := &lintRegistry{
		dir:         dir,
		fsys:        os.DirFS(dir),
		files:       map[string][]string{},
		definitions: map[string]lintDefinition{},
		mentions:    map[[2]string][]string{},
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
		r.files[model] = append(r.files[model], file)
	}
	return r, nil
}

func (r *lintRegistry) read(file string) (lintDefinition, error) {
	if definition, ok := r.definitions[file]; ok {
		return definition, nil
	}
	var definition lintDefinition
	if err := r.decode(file, &definition); err != nil {
		return definition, err
	}
	if err := r.decode(path.Join(path.Dir(path.Dir(file)), "model.json"), &definition.model); err != nil {
		return definition, err
	}
	r.definitions[file] = definition
	return definition, nil
}

func (r *lintRegistry) decode(file string, into any) error {
	content, err := fs.ReadFile(r.fsys, file)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(content, into); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	return nil
}

// named returns the model's files that are named after kind. That is where a
// definition normally is, but the kind it declares is what counts.
func (r *lintRegistry) named(model, kind string) []string {
	var files []string
	for _, file := range r.files[model] {
		if path.Base(file) == kind+".json" {
			files = append(files, file)
		}
	}
	return files
}

// mentioning returns the model's other files that contain kind as a JSON
// string, from one model version or, when that is empty, from all of them.
// Decoding every definition of a large model takes seconds, so this leaves only
// the ones that can declare the kind. A file that cannot be read may declare it
// too, so it is returned for the caller to report.
func (r *lintRegistry) mentioning(model, modelVersion, kind string) []string {
	folder := model + "/"
	if modelVersion != "" {
		folder += modelVersion + "/"
	}
	key := [2]string{folder, kind}
	if files, ok := r.mentions[key]; ok {
		return files
	}
	var files []string
	for _, file := range r.files[model] {
		if path.Base(file) == kind+".json" || !strings.HasPrefix(file, folder) {
			continue
		}
		content, err := fs.ReadFile(r.fsys, file)
		if err != nil || bytes.Contains(content, []byte(`"`+kind+`"`)) {
			files = append(files, file)
		}
	}
	r.mentions[key] = files
	return files
}

// lintRegistration reports a component that the registry does not define, and
// returns the definition of one that it does. It matches the way the server's
// selector.GetDefinition does: model, kind and apiVersion have to match, and
// the model version only picks between several matches. Ignored models and
// components are skipped, because the server does not register them.
func lintRegistration(report *lintReport, registry *lintRegistry, path, label string, ref lintComponentRef) (match lintDefinition, found bool) {
	if _, ok := registry.files[ref.model]; !ok {
		report.add(lintSeverityError, "unknown-model", path+"/model", "%s: model %q is not in %s", label, ref.model, registry.dir)
		return match, false
	}
	if ref.apiVersion == "" {
		// The caller reports it.
		return match, false
	}

	var (
		unreadable  bool
		apiVersions []string
	)
	// The server looks a kind up by the part before its first dot.
	kind, _, _ := strings.Cut(ref.kind, ".")
	search := func(files []string) {
		for _, file := range files {
			definition, err := registry.read(file)
			if err != nil {
				unreadable = true
				report.add(lintSeverityWarning, "unknown-component", path+"/component", "%s: skipped a definition that cannot be read: %s", label, err)
				continue
			}
			if definition.Component.Kind != kind || definition.Status != "enabled" || definition.model.Status == "ignored" {
				continue
			}
			if definition.Component.Version != ref.apiVersion {
				if !slices.Contains(apiVersions, definition.Component.Version) {
					apiVersions = append(apiVersions, definition.Component.Version)
				}
				continue
			}
			match, found = definition, true
			if definition.model.Model.Version == ref.modelVersion {
				return
			}
		}
	}
	search(registry.named(ref.model, kind))
	if !found {
		search(registry.mentioning(ref.model, "", kind))
	} else if ref.modelVersion != "" && match.model.Model.Version != ref.modelVersion {
		// Only another model version matched. The design's own one can still
		// declare the kind in a file with another name.
		search(registry.mentioning(ref.model, ref.modelVersion, kind))
	}

	switch {
	case found:
	case unreadable:
		// Already reported, and it may be the definition that is missing.
	case len(apiVersions) > 0:
		report.add(lintSeverityError, "unknown-component", path+"/component/version", "%s: kind %s of model %s has no apiVersion %q in %s, only %s", label, kind, ref.model, ref.apiVersion, registry.dir, strings.Join(apiVersions, ", "))
	default:
		report.add(lintSeverityError, "unknown-component", path+"/component/kind", "%s: model %s has no enabled component of kind %q in %s", label, ref.model, kind, registry.dir)
	}
	return match, found
}
