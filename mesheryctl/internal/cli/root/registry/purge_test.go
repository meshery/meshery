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
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// buildModelDir creates repository-style model versions and optional stray files.
func buildModelDir(t *testing.T, modelsDir, name string, versionDirs, extraFiles []string) {
	t.Helper()
	modelPath := filepath.Join(modelsDir, name)
	require.NoError(t, os.MkdirAll(modelPath, 0o755))
	definition := fmt.Sprintf(`{"schemaVersion":"models.meshery.io/v1beta2","name":%q,"version":"v1.0.0"}`, name)
	for _, v := range versionDirs {
		dir := filepath.Join(modelPath, v, "v1.0.0")
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "model.json"), []byte(definition), 0o644))
	}
	for _, f := range extraFiles {
		require.NoError(t, os.WriteFile(filepath.Join(modelPath, f), []byte("x"), 0o644))
	}
}

func sorted(ss []string) []string {
	out := append([]string(nil), ss...)
	sort.Strings(out)
	return out
}

func TestPlanModelVersions(t *testing.T) {
	tests := []struct {
		name       string
		versions   []string
		extraFiles []string
		retain     int
		wantRetain []string
		wantRemove []string
	}{
		{
			name:       "prereleases sort by real semver, not lexically",
			versions:   []string{"v1.35.0", "v1.35.0-alpha.1", "v1.35.0-alpha.2", "v1.35.0-beta.0", "v1.35.0-rc.0", "v1.35.0-rc.1", "v1.36.0"},
			retain:     1,
			wantRetain: []string{"v1.36.0"},
			wantRemove: []string{"v1.35.0-alpha.1", "v1.35.0-alpha.2", "v1.35.0-beta.0", "v1.35.0-rc.0", "v1.35.0-rc.1", "v1.35.0"},
		},
		{
			name:       "retain N keeps the N most recent",
			versions:   []string{"v1.0.0", "v1.1.0", "v1.2.0", "v1.3.0"},
			retain:     2,
			wantRetain: []string{"v1.2.0", "v1.3.0"},
			wantRemove: []string{"v1.0.0", "v1.1.0"},
		},
		{
			name:       "mixed v-prefix and bare versions parse together",
			versions:   []string{"0.7.1", "0.7.2", "v0.8.0"},
			retain:     1,
			wantRetain: []string{"v0.8.0"},
			wantRemove: []string{"0.7.1", "0.7.2"},
		},
		{
			name:       "non-version file and directory entries are left untouched",
			versions:   []string{"v1.0.0", "v1.1.0"},
			extraFiles: []string{"model_template.json", ".DS_Store"},
			retain:     1,
			wantRetain: []string{"v1.1.0"},
			wantRemove: []string{"v1.0.0"},
		},
		{
			name:       "single version model is left untouched",
			versions:   []string{"v1.18.2"},
			retain:     1,
			wantRetain: []string{"v1.18.2"},
			wantRemove: nil,
		},
		{
			name:       "zero parseable version directories",
			versions:   nil,
			extraFiles: []string{"model_template.json"},
			retain:     1,
			wantRetain: nil,
			wantRemove: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			modelsDir := t.TempDir()
			buildModelDir(t, modelsDir, "some-model", tt.versions, tt.extraFiles)

			retain, remove, err := planModelVersions(filepath.Join(modelsDir, "some-model"), tt.retain)
			require.NoError(t, err)
			assert.Equal(t, sorted(tt.wantRetain), sorted(retain))
			assert.Equal(t, sorted(tt.wantRemove), sorted(remove))
		})
	}
}

func TestPurgeIgnoresNotesDirectory(t *testing.T) {
	resetPurgeFlags(t)
	root := t.TempDir()
	modelsDir := filepath.Join(root, "models")
	const name = "aad-pod-identity"
	buildModelDir(t, modelsDir, name, []string{"4.1.18"}, nil)
	modelPath := filepath.Join(modelsDir, name)
	notes := filepath.Join(modelPath, "2026-12-17", "notes.txt")
	require.NoError(t, os.MkdirAll(filepath.Dir(notes), 0o755))
	require.NoError(t, os.WriteFile(notes, []byte("notes"), 0o644))

	retain, remove, err := planModelVersions(modelPath, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"4.1.18"}, retain)
	assert.Empty(t, remove)

	t.Chdir(root)
	utils.SilentFlag = true
	require.NoError(t, purgeCmd.RunE(purgeCmd, nil))
	assert.FileExists(t, filepath.Join(modelPath, "4.1.18", "v1.0.0", "model.json"))
	assert.FileExists(t, notes)
}

func TestPlanModelVersionsRequiresDefinition(t *testing.T) {
	dir := t.TempDir()
	for _, file := range []string{
		"0.1.0/notes.txt",
		"1.0.0/model.json",
		"2.0.0/model.yaml",
		"3.0.0/v1.0.0/model.yaml",
		"4.0.0/docs/example/model.json",
		"2026-12-17/model.json",
		"2026-12-18/v1.0.0/model.json",
		"6.0.0/2026-12-17/model.json",
		"0.2.0/1.0.0/model.json",
	} {
		path := filepath.Join(dir, file)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(`{"name":"test-model"}`), 0o644))
	}
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "5.0.0", "model.json"), 0o755))

	retain, remove, err := planModelVersions(dir, 2)
	require.NoError(t, err)
	assert.Equal(t, []string{"2.0.0", "3.0.0"}, retain)
	assert.Equal(t, []string{"0.2.0", "1.0.0"}, remove)
}

func TestPlanModelVersionsUnreadableNestedDirectory(t *testing.T) {
	modelsDir := t.TempDir()
	buildModelDir(t, modelsDir, "some-model", []string{"1.0.0", "2.0.0", "3.0.0"}, nil)
	model := filepath.Join(modelsDir, "some-model")
	// The first unreadable directory sorts before a real definition. The
	// second hides the only definition, so that version must be left alone.
	for _, path := range []string{
		filepath.Join(model, "2.0.0", "v0.9.0"),
		filepath.Join(model, "3.0.0", "v1.0.0"),
	} {
		require.NoError(t, os.MkdirAll(path, 0o755))
		require.NoError(t, os.Chmod(path, 0))
		t.Cleanup(func() { _ = os.Chmod(path, 0o755) })
		if _, err := os.ReadDir(path); err == nil {
			t.Skip("directory permissions are not enforced")
		}
	}

	retain, remove, err := planModelVersions(model, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"2.0.0"}, retain)
	assert.Equal(t, []string{"1.0.0"}, remove)
}

func TestPlanModelVersionsUnreadableVersionDirectory(t *testing.T) {
	modelsDir := t.TempDir()
	buildModelDir(t, modelsDir, "some-model", []string{"1.0.0", "2.0.0", "3.0.0"}, nil)
	model := filepath.Join(modelsDir, "some-model")
	unreadable := filepath.Join(model, "2.0.0")
	require.NoError(t, os.Chmod(unreadable, 0))
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o755) })
	if _, err := os.ReadDir(unreadable); err == nil {
		t.Skip("directory permissions are not enforced")
	}

	retain, remove, err := planModelVersions(model, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"3.0.0"}, retain)
	assert.Equal(t, []string{"1.0.0"}, remove)
}

func TestPlanModelVersionsIgnoresSymlinks(t *testing.T) {
	modelsDir := t.TempDir()
	buildModelDir(t, modelsDir, "some-model", []string{"v1.0.0", "v1.1.0"}, nil)

	outside := t.TempDir()
	buildModelDir(t, outside, "other", []string{"v9.9.9"}, nil)
	target := filepath.Join(outside, "other", "v9.9.9")
	link := filepath.Join(modelsDir, "some-model", "v9.9.9")
	require.NoError(t, os.Symlink(target, link))
	fake := filepath.Join(modelsDir, "some-model", "v8.0.0")
	require.NoError(t, os.Mkdir(fake, 0o755))
	require.NoError(t, os.Symlink(filepath.Join(target, "v1.0.0"), filepath.Join(fake, "v1.0.0")))
	require.NoError(t, os.Symlink(filepath.Join(target, "v1.0.0", "model.json"), filepath.Join(fake, "model.json")))

	retain, remove, err := planModelVersions(filepath.Join(modelsDir, "some-model"), 1)
	require.NoError(t, err)
	assert.Equal(t, []string{"v1.1.0"}, retain)
	assert.Equal(t, []string{"v1.0.0"}, remove)
	// The symlink itself must still exist - it was never followed or removed.
	_, err = os.Lstat(link)
	assert.NoError(t, err)
}

func TestBuildExcludeSet(t *testing.T) {
	tests := []struct {
		name  string
		extra string
		want  []string
	}{
		{name: "defaults only", extra: "", want: []string{"kubernetes", "meshery-core"}},
		{name: "additions appended, not replacing defaults", extra: "aws-ec2-controller,cilium", want: []string{"kubernetes", "meshery-core", "aws-ec2-controller", "cilium"}},
		{name: "whitespace and empty entries are ignored", extra: " aws-ec2-controller , , cilium ", want: []string{"kubernetes", "meshery-core", "aws-ec2-controller", "cilium"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			set := buildExcludeSet(tt.extra)
			for _, name := range tt.want {
				assert.True(t, set[name], "expected %s to be excluded", name)
			}
			assert.Len(t, set, len(tt.want))
		})
	}
}

func TestBuildPurgePlan(t *testing.T) {
	modelsDir := t.TempDir()
	buildModelDir(t, modelsDir, "kubernetes", []string{"v1.35.0", "v1.35.0-rc.1", "v1.36.0"}, []string{"model_template.json"})
	buildModelDir(t, modelsDir, "meshery-core", []string{"0.7.1", "0.7.2"}, nil)
	buildModelDir(t, modelsDir, "aws-ec2-controller", []string{"v1.18.2"}, []string{".DS_Store"})
	buildModelDir(t, modelsDir, "cilium", []string{"v1.0.0", "v1.1.0", "v1.2.0"}, nil)
	buildModelDir(t, modelsDir, "no-versions-model", nil, []string{"README.md"})
	// A stray file directly under models/ must not be treated as a model.
	require.NoError(t, os.WriteFile(filepath.Join(modelsDir, "NOTES.txt"), []byte("x"), 0o644))

	t.Run("default exclusions honoured, retain=1", func(t *testing.T) {
		plan, err := buildPurgePlan(modelsDir, 1, buildExcludeSet(""))
		require.NoError(t, err)

		assert.ElementsMatch(t, []string{"kubernetes", "meshery-core"}, plan.excludedModels)
		assert.ElementsMatch(t, []string{"no-versions-model"}, plan.noVersionModels)
		assert.NotContains(t, plan.models, "kubernetes")
		assert.NotContains(t, plan.models, "meshery-core")

		require.Contains(t, plan.models, "cilium")
		assert.Equal(t, []string{"v1.2.0"}, plan.models["cilium"].retain)
		assert.ElementsMatch(t, []string{"v1.0.0", "v1.1.0"}, plan.models["cilium"].remove)

		require.Contains(t, plan.models, "aws-ec2-controller")
		assert.Equal(t, []string{"v1.18.2"}, plan.models["aws-ec2-controller"].retain)
		assert.Empty(t, plan.models["aws-ec2-controller"].remove)

		assert.Equal(t, 2, plan.totalToRemove())
	})

	t.Run("retain=2 keeps two most recent", func(t *testing.T) {
		plan, err := buildPurgePlan(modelsDir, 2, buildExcludeSet(""))
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"v1.1.0", "v1.2.0"}, plan.models["cilium"].retain)
		assert.Equal(t, []string{"v1.0.0"}, plan.models["cilium"].remove)
	})

	t.Run("--exclude adds to, not replaces, default exclusions", func(t *testing.T) {
		plan, err := buildPurgePlan(modelsDir, 1, buildExcludeSet("cilium"))
		require.NoError(t, err)
		assert.ElementsMatch(t, []string{"kubernetes", "meshery-core", "cilium"}, plan.excludedModels)
		assert.NotContains(t, plan.models, "cilium")
	})
}

// resetPurgeFlags restores package-level flag state that RunE reads, so
// tests do not leak state into one another.
func resetPurgeFlags(t *testing.T) {
	t.Helper()
	utils.SetupMeshkitLoggerTesting(t, false)
	origRetain, origExclude, origDryRun, origSilent := purgeRetain, purgeExclude, purgeDryRun, utils.SilentFlag
	purgeRetain, purgeExclude, purgeDryRun = 1, "", false
	t.Cleanup(func() {
		purgeRetain, purgeExclude, purgeDryRun, utils.SilentFlag = origRetain, origExclude, origDryRun, origSilent
	})
}

func TestPurgeCmdRunE_DryRunRemovesNothing(t *testing.T) {
	resetPurgeFlags(t)
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	modelsDir := filepath.Join(root, "models")
	buildModelDir(t, modelsDir, "cilium", []string{"v1.0.0", "v1.1.0", "v1.2.0"}, nil)
	chdir(t, root)

	purgeRetain = 1
	purgeDryRun = true
	utils.SilentFlag = false // must not matter: dry-run never prompts

	err = purgeCmd.RunE(purgeCmd, nil)
	require.NoError(t, err)

	for _, v := range []string{"v1.0.0", "v1.1.0", "v1.2.0"} {
		_, err := os.Stat(filepath.Join(modelsDir, "cilium", v))
		assert.NoError(t, err, "dry-run must not remove %s", v)
	}
}

func TestPurgeCmdRunE_RemovesOldVersions(t *testing.T) {
	resetPurgeFlags(t)
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	modelsDir := filepath.Join(root, "models")
	buildModelDir(t, modelsDir, "cilium", []string{"v1.0.0", "v1.1.0", "v1.2.0"}, nil)
	buildModelDir(t, modelsDir, "kubernetes", []string{"v1.35.0", "v1.36.0"}, nil)
	chdir(t, root)

	purgeRetain = 1
	purgeDryRun = false
	utils.SilentFlag = true

	err = purgeCmd.RunE(purgeCmd, nil)
	require.NoError(t, err)

	_, err = os.Stat(filepath.Join(modelsDir, "cilium", "v1.2.0"))
	assert.NoError(t, err, "the retained version must survive")
	for _, v := range []string{"v1.0.0", "v1.1.0"} {
		_, err := os.Stat(filepath.Join(modelsDir, "cilium", v))
		assert.True(t, os.IsNotExist(err), "%s should have been removed", v)
	}

	// kubernetes is always excluded and must be untouched.
	for _, v := range []string{"v1.35.0", "v1.36.0"} {
		_, err := os.Stat(filepath.Join(modelsDir, "kubernetes", v))
		assert.NoError(t, err, "kubernetes is always excluded, %s must survive", v)
	}
}

func TestPurgeCmdRunE_PropagatesRemovalFailures(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permissions, so the removal cannot be made to fail")
	}
	resetPurgeFlags(t)
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	modelsDir := filepath.Join(root, "models")
	buildModelDir(t, modelsDir, "cilium", []string{"v1.0.0", "v1.1.0"}, nil)
	chdir(t, root)

	// Removing a version directory requires write permission on the model
	// directory that holds it.
	modelPath := filepath.Join(modelsDir, "cilium")
	require.NoError(t, os.Chmod(modelPath, 0o555))
	t.Cleanup(func() { _ = os.Chmod(modelPath, 0o755) })

	purgeRetain = 1
	utils.SilentFlag = true

	logOutput := utils.SetupMeshkitLoggerTesting(t, false)
	utils.Log.UpdateErrorLogOutput(logOutput)
	t.Cleanup(func() { utils.Log.UpdateErrorLogOutput(os.Stderr) })

	err = purgeCmd.RunE(purgeCmd, nil)
	require.Error(t, err)
	assert.Equal(t, ErrPurgeRemoveCode, meshkiterrors.GetCode(err), "the structured error code must reach the caller")
	assert.ErrorContains(t, err, filepath.Join(modelPath, "v1.0.0"), "the failing path must reach the caller")
	assert.Contains(t, logOutput.String(), "1 failure")
	assert.NotContains(t, logOutput.String(), "permission denied", "Cobra prints the returned error")
}

func TestPurgeCmdRunE_InvalidRetain(t *testing.T) {
	resetPurgeFlags(t)
	root := t.TempDir()
	chdir(t, root)

	purgeRetain = 0
	err := purgeCmd.RunE(purgeCmd, nil)
	require.Error(t, err)
	utils.AssertMeshkitErrorsEqual(t, err, ErrPurgeInvalidRetain(0))
}

// The remove list is derived from directory names that parsed as semver, so a
// traversal component cannot occur in normal operation. This exercises the
// last-line-of-defense guard in applyPurgePlan directly, since that guard is
// the only thing standing between a corrupted plan and a deletion above
// ./models.
func TestApplyPurgePlanRefusesPathOutsideModelsDir(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	modelsDir := filepath.Join(root, "models")
	buildModelDir(t, modelsDir, "cilium", []string{"v1.0.0", "v1.1.0"}, nil)

	sentinel := filepath.Join(root, "sentinel")
	require.NoError(t, os.MkdirAll(sentinel, 0o755))

	plan := &purgePlan{
		modelsDir: modelsDir,
		models: map[string]modelVersionDirs{
			"cilium": {
				retain: []string{"v1.1.0"},
				// Escapes to root/sentinel once filepath.Join cleans it.
				remove: []string{filepath.Join("..", "..", "sentinel")},
			},
		},
	}

	removed, failed := applyPurgePlan(modelsDir, plan)
	assert.Equal(t, 0, removed)
	require.Len(t, failed, 1)
	utils.AssertMeshkitErrorsEqual(t, failed[0], ErrPurgeUnsafePath(filepath.Join(root, "sentinel"), modelsDir))

	_, err = os.Stat(sentinel)
	assert.NoError(t, err, "a path outside ./models must never be removed")
	_, err = os.Stat(filepath.Join(modelsDir, "cilium", "v1.0.0"))
	assert.NoError(t, err, "the guard must not have removed anything else either")
}

func TestPluralize(t *testing.T) {
	assert.Equal(t, "0 directories", pluralize(0, "directory", "directories"))
	assert.Equal(t, "1 directory", pluralize(1, "directory", "directories"))
	assert.Equal(t, "2 directories", pluralize(2, "directory", "directories"))
}

func TestPurgeCmdRunE_MissingModelsDirDoesNotCrash(t *testing.T) {
	resetPurgeFlags(t)
	root := t.TempDir()
	chdir(t, root)

	purgeRetain = 1
	err := purgeCmd.RunE(purgeCmd, nil)
	assert.NoError(t, err, "a missing ./models directory should warn, not fail")
}

func TestPurgeCmdFlags(t *testing.T) {
	tests := []struct {
		flagName     string
		defaultValue string
		expectedType string
		shorthand    string
	}{
		{flagName: "retain", defaultValue: "1", expectedType: "int"},
		{flagName: "exclude", defaultValue: "", expectedType: "string"},
		{flagName: "dry-run", defaultValue: "false", expectedType: "bool"},
		{flagName: "yes", defaultValue: "false", expectedType: "bool", shorthand: "y"},
	}

	for _, tt := range tests {
		t.Run(tt.flagName, func(t *testing.T) {
			flag := purgeCmd.Flags().Lookup(tt.flagName)
			require.NotNil(t, flag, "flag %s should exist", tt.flagName)
			assert.Equal(t, tt.defaultValue, flag.DefValue)
			assert.Equal(t, tt.expectedType, flag.Value.Type())
			assert.Equal(t, tt.shorthand, flag.Shorthand, "shorthand for --%s", tt.flagName)
		})
	}
}

func TestPurgeCmdArgs(t *testing.T) {
	err := purgeCmd.Args(purgeCmd, []string{"extra-arg"})
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "too many arguments specified")
}
