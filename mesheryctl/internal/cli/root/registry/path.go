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
	"os"
	"path/filepath"
)

// defaultModelsLocation resolves the default relative path to the repo-root
// "models" directory based on the current working directory.
//
// The registry commands document being executed from the root of a
// meshery/meshery fork, but they are also run from subdirectories (e.g.
// mesheryctl/ in CI). A single hardcoded relative default cannot satisfy both:
// "./models" resolves outside the repo when run from a subdirectory, while
// "../models" resolves outside the repo when run from the root. Probe for the
// "models" directory and return a relative path that resolves to it from the
// current directory.
//
// This is only used when the user has not explicitly supplied --output/--input;
// an explicit value is always honored as-is.
func defaultModelsLocation() string {
	cwd, err := os.Getwd()
	if err != nil {
		return "models"
	}
	// Run from the repository root (the documented prerequisite). Avoid probing
	// the parent directory when at the repository root so default generation
	// stays inside the root even if models/ has not been created yet.
	if isDirectory(filepath.Join(cwd, "models")) || isRepoRootDir(cwd) {
		return "models"
	}
	// Run from an immediate subdirectory such as mesheryctl/.
	if isDirectory(filepath.Join(cwd, "..", "models")) {
		return filepath.Join("..", "models")
	}
	// Fall back to the repo-root assumption; generate will create the
	// directory if it does not yet exist.
	return "models"
}

func isRepoRootDir(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return true
	}
	if data, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil && isMesheryGoMod(string(data)) {
		return true
	}
	return false
}

// resolveOutputLocation turns an explicit --output value into the directory
// the command writes.
//
// filepath.Join always concatenates its arguments, so passing an absolute value
// through it appends that value to the working directory instead of replacing
// it: /work/run + /work/wanted becomes /work/run/work/wanted. An absolute value
// is therefore used as given. Relative values, including the auto-detected
// default, still resolve against the working directory.
func resolveOutputLocation(cwd, location string) string {
	if filepath.IsAbs(location) {
		return filepath.Clean(location)
	}
	return filepath.Join(cwd, location)
}

func isDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
