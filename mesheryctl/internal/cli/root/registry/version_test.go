package registry

import (
	"os"
	"path/filepath"
	"testing"

	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsModelVersion(t *testing.T) {
	tests := []struct {
		name    string
		version string
		want    bool
	}{
		{
			name:    "v prefixed version",
			version: "v1.0.0",
			want:    true,
		},
		{
			name:    "bare version",
			version: "1.0.0",
			want:    true,
		},
		{
			name:    "version with prerelease",
			version: "v1.35.0-alpha.1",
			want:    true,
		},
		{
			name:    "version with prerelease and build metadata",
			version: "v1.35.0-rc.1+build.7",
			want:    true,
		},
		{
			name:    "release channel prefix",
			version: "edge-26.11.1",
			want:    true,
		},
		{
			name:    "stable channel prefix",
			version: "stable-v1.2.3",
			want:    true,
		},
		{
			name:    "release prefix is rejected",
			version: "release-v1.7.6-rc1",
			want:    false,
		},
		{
			name:    "release asset name is rejected",
			version: "azureserviceoperator_customresourcedefinitions_v2.14.0.yaml",
			want:    false,
		},
		{
			name:    "chart name prefix is rejected",
			version: "datadog-7.0.0",
			want:    false,
		},
		{
			name:    "stacked channel prefixes are rejected",
			version: "edge-stable-v1.2.3",
			want:    false,
		},
		{
			name:    "empty version",
			version: "",
			want:    false,
		},
		{
			name:    "model name used as version",
			version: "metrics-server",
			want:    false,
		},
		{
			name:    "branch name used as version",
			version: "master",
			want:    false,
		},
		{
			name:    "latest tag used as version",
			version: "latest",
			want:    false,
		},
		{
			name:    "single number is not a full version",
			version: "v1",
			want:    false,
		},
		{
			name:    "two number version is not a full version",
			version: "v1.2",
			want:    false,
		},
		{
			name:    "arbitrary text",
			version: "not-a-version",
			want:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, IsModelVersion(tt.version), "IsModelVersion(%q)", tt.version)
		})
	}
}

func TestModelVersionDirs(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{
		filepath.Join("model-a", "v1.0.0"),
		filepath.Join("model-a", "metrics-server"),
		filepath.Join("model-b", "edge-26.11.1"),
	} {
		require.NoError(t, os.MkdirAll(filepath.Join(root, dir), 0o755))
	}
	// Files are not model version directories.
	require.NoError(t, os.WriteFile(filepath.Join(root, "model-a", "README.md"), []byte("x"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes.txt"), []byte("x"), 0o644))

	got, err := snapshotModelVersionDirs(root)
	require.NoError(t, err)
	assert.Len(t, got, 3)
	for _, want := range []modelVersion{
		{Model: "model-a", Version: "v1.0.0"},
		{Model: "model-a", Version: "metrics-server"},
		{Model: "model-b", Version: "edge-26.11.1"},
	} {
		assert.Contains(t, got, want)
	}

	fingerprint := got[modelVersion{Model: "model-a", Version: "v1.0.0"}]
	again, err := snapshotModelVersionDirs(root)
	require.NoError(t, err)
	assert.Equal(t, fingerprint, again[modelVersion{Model: "model-a", Version: "v1.0.0"}], "an untouched directory keeps its fingerprint")

	require.NoError(t, os.WriteFile(filepath.Join(root, "model-a", "v1.0.0", "model.json"), []byte("{}"), 0o644))
	afterWrite, err := snapshotModelVersionDirs(root)
	require.NoError(t, err)
	assert.NotEqual(t, fingerprint, afterWrite[modelVersion{Model: "model-a", Version: "v1.0.0"}], "a written directory changes its fingerprint")

	t.Run("missing root has no versions", func(t *testing.T) {
		got, err := snapshotModelVersionDirs(filepath.Join(root, "does-not-exist"))
		require.NoError(t, err)
		assert.Empty(t, got)
	})

	t.Run("root that is a file is an error", func(t *testing.T) {
		_, err := snapshotModelVersionDirs(filepath.Join(root, "notes.txt"))
		assert.Error(t, err)
	})
}

func TestInvalidGeneratedModelVersions(t *testing.T) {
	tests := []struct {
		name   string
		before modelVersionSnapshot
		after  modelVersionSnapshot
		want   []modelVersion
	}{
		{
			name:   "new valid version",
			before: modelVersionSnapshot{},
			after:  modelVersionSnapshot{{Model: "model-a", Version: "v1.0.0"}: "fp"},
			want:   nil,
		},
		{
			name:   "new version with channel prefix",
			before: modelVersionSnapshot{},
			after:  modelVersionSnapshot{{Model: "linkerd", Version: "edge-26.11.1"}: "fp"},
			want:   nil,
		},
		{
			name:   "new version named after the model",
			before: modelVersionSnapshot{},
			after:  modelVersionSnapshot{{Model: "metrics-server", Version: "metrics-server"}: "fp"},
			want:   []modelVersion{{Model: "metrics-server", Version: "metrics-server"}},
		},
		{
			name:   "pre-existing invalid version is not reported when untouched",
			before: modelVersionSnapshot{{Model: "model-a", Version: "not-a-version"}: "fp"},
			after: modelVersionSnapshot{
				{Model: "model-a", Version: "not-a-version"}: "fp",
				{Model: "model-b", Version: "v2.0.0"}:        "fp",
			},
			want: nil,
		},
		{
			name:   "pre-existing invalid version is reported when rewritten",
			before: modelVersionSnapshot{{Model: "metrics-server", Version: "metrics-server"}: "before"},
			after:  modelVersionSnapshot{{Model: "metrics-server", Version: "metrics-server"}: "after"},
			want:   []modelVersion{{Model: "metrics-server", Version: "metrics-server"}},
		},
		{
			name:   "pre-existing valid version is not reported when rewritten",
			before: modelVersionSnapshot{{Model: "model-a", Version: "v1.0.0"}: "before"},
			after:  modelVersionSnapshot{{Model: "model-a", Version: "v1.0.0"}: "after"},
			want:   nil,
		},
		{
			name:   "several invalid versions are sorted",
			before: modelVersionSnapshot{},
			after: modelVersionSnapshot{
				{Model: "model-z", Version: "z-branch"}: "fp",
				{Model: "model-a", Version: "a-branch"}: "fp",
				{Model: "model-b", Version: "v1.0.0"}:   "fp",
			},
			want: []modelVersion{
				{Model: "model-a", Version: "a-branch"},
				{Model: "model-z", Version: "z-branch"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, invalidGeneratedModelVersions(tt.before, tt.after))
		})
	}
}

func TestModelsWithoutVersionDirs(t *testing.T) {
	versions := modelVersionSnapshot{
		{Model: "model-a", Version: "v1.0.0"}:       "fp",
		{Model: "model-b", Version: "edge-26.11.1"}: "fp",
	}
	attempted := map[string]struct{}{
		"model-a":        {},
		"model-b":        {},
		"model-c":        {},
		"metrics-server": {},
	}

	assert.Equal(t, []string{"metrics-server", "model-c"}, modelsWithoutVersionDirs(versions, attempted))
	assert.Empty(t, modelsWithoutVersionDirs(versions, nil))
}

func TestValidateGeneratedModelVersions(t *testing.T) {
	t.Run("new valid version", func(t *testing.T) {
		root := t.TempDir()
		before, err := snapshotModelVersionDirs(root)
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Join(root, "model-a", "v1.0.0"), 0o755))

		require.NoError(t, validateGeneratedModelVersions(root, before, map[string]struct{}{"model-a": {}}))
	})

	t.Run("new invalid version", func(t *testing.T) {
		root := t.TempDir()
		before, err := snapshotModelVersionDirs(root)
		require.NoError(t, err)
		invalidDir := filepath.Join(root, "metrics-server", "metrics-server")
		require.NoError(t, os.MkdirAll(invalidDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(invalidDir, "model.json"), []byte("{}"), 0o644))

		err = validateGeneratedModelVersions(root, before, map[string]struct{}{"metrics-server": {}})
		require.Error(t, err)
		assert.Equal(t, ErrGenerateInvalidModelVersionsCode, meshkiterrors.GetCode(err))
		assert.Contains(t, meshkiterrors.GetSDescription(err), "Invalid model version generated")
		assert.Contains(t, meshkiterrors.GetCause(err), `"metrics-server" (model "metrics-server")`)
		assert.NotEmpty(t, meshkiterrors.GetRemedy(err))
		_, statErr := os.Stat(invalidDir)
		assert.ErrorIs(t, statErr, os.ErrNotExist, "the invalid directory is removed before returning")
	})

	t.Run("retry after invalid version is rejected again", func(t *testing.T) {
		root := t.TempDir()
		invalidDir := filepath.Join(root, "metrics-server", "metrics-server")
		write := func() {
			require.NoError(t, os.MkdirAll(invalidDir, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(invalidDir, "model.json"), []byte("{}"), 0o644))
		}

		before, err := snapshotModelVersionDirs(root)
		require.NoError(t, err)
		write()
		err = validateGeneratedModelVersions(root, before, map[string]struct{}{"metrics-server": {}})
		require.Error(t, err)
		assert.Equal(t, ErrGenerateInvalidModelVersionsCode, meshkiterrors.GetCode(err))

		// A retry writes the same directory and contents again; it must still
		// be rejected instead of passing as an untouched legacy directory.
		before, err = snapshotModelVersionDirs(root)
		require.NoError(t, err)
		write()
		err = validateGeneratedModelVersions(root, before, map[string]struct{}{"metrics-server": {}})
		require.Error(t, err)
		assert.Equal(t, ErrGenerateInvalidModelVersionsCode, meshkiterrors.GetCode(err))
	})

	t.Run("attempted model wrote no version directory", func(t *testing.T) {
		root := t.TempDir()
		before, err := snapshotModelVersionDirs(root)
		require.NoError(t, err)

		// MeshKit rejects a model with zero components before writing any
		// directory and still reports the overall generation as successful.
		err = validateGeneratedModelVersions(root, before, map[string]struct{}{"metrics-server": {}})
		require.Error(t, err)
		assert.Equal(t, ErrModelGenerationFailedCode, meshkiterrors.GetCode(err))
		assert.Contains(t, meshkiterrors.GetSDescription(err), "metrics-server")
	})

	t.Run("skipped model that already has a version directory", func(t *testing.T) {
		root := t.TempDir()
		versionDir := filepath.Join(root, "model-a", "v1.0.0", "v1.0.0")
		require.NoError(t, os.MkdirAll(versionDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(versionDir, "model.json"), []byte("{}"), 0o644))
		before, err := snapshotModelVersionDirs(root)
		require.NoError(t, err)

		// LatestVersionOnly skips the model, so the directory is not rewritten.
		require.NoError(t, validateGeneratedModelVersions(root, before, map[string]struct{}{"model-a": {}}))
	})

	t.Run("rewritten pre-existing invalid version", func(t *testing.T) {
		root := t.TempDir()
		versionDir := filepath.Join(root, "metrics-server", "metrics-server", "v1.0.0")
		require.NoError(t, os.MkdirAll(versionDir, 0o755))
		// An earlier run left an invalid version directory behind after it
		// reported the error.
		require.NoError(t, os.WriteFile(filepath.Join(versionDir, "model.json"), []byte("invalid"), 0o644))
		before, err := snapshotModelVersionDirs(root)
		require.NoError(t, err)

		// A retry rewrites the same directory instead of creating a new one.
		require.NoError(t, os.WriteFile(filepath.Join(versionDir, "model.json"), []byte("invalid, rewritten"), 0o644))

		err = validateGeneratedModelVersions(root, before, map[string]struct{}{"metrics-server": {}})
		require.Error(t, err)
		assert.Equal(t, ErrGenerateInvalidModelVersionsCode, meshkiterrors.GetCode(err))
		_, statErr := os.Stat(filepath.Join(root, "metrics-server", "metrics-server"))
		assert.ErrorIs(t, statErr, os.ErrNotExist, "the rewritten invalid directory is removed")
	})

	t.Run("untouched invalid legacy version", func(t *testing.T) {
		root := t.TempDir()
		versionDir := filepath.Join(root, "legacy-model", "branch-name", "v1.0.0")
		require.NoError(t, os.MkdirAll(versionDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(versionDir, "model.json"), []byte("{}"), 0o644))
		before, err := snapshotModelVersionDirs(root)
		require.NoError(t, err)

		// The directory predates this run and was not written by it, so it is
		// exempt from validation even though its version name is invalid.
		require.NoError(t, validateGeneratedModelVersions(root, before, nil))
	})

	t.Run("unreadable models root is a structured error", func(t *testing.T) {
		root := t.TempDir()
		filePath := filepath.Join(root, "models.txt")
		require.NoError(t, os.WriteFile(filePath, []byte("x"), 0o644))

		before, err := snapshotModelVersionDirs(root)
		require.NoError(t, err)
		err = validateGeneratedModelVersions(filePath, before, nil)
		require.Error(t, err)
		assert.Equal(t, ErrGenerateModelVersionSnapshotCode, meshkiterrors.GetCode(err))
	})
}

func TestErrGenerateModelVersionSnapshot(t *testing.T) {
	err := ErrGenerateModelVersionSnapshot(os.ErrPermission)
	require.Error(t, err)
	assert.Equal(t, ErrGenerateModelVersionSnapshotCode, meshkiterrors.GetCode(err))
	assert.Contains(t, meshkiterrors.GetSDescription(err), "Unable to inspect generated model versions")
	assert.Contains(t, meshkiterrors.GetLDescription(err), "permission denied")
	assert.NotEmpty(t, meshkiterrors.GetRemedy(err))
}

func TestErrGenerateInvalidModelVersions(t *testing.T) {
	err := ErrGenerateInvalidModelVersions([]modelVersion{
		{Model: "model-a", Version: "branch-a"},
		{Model: "model-b", Version: "v1.2"},
	})
	require.Error(t, err)

	assert.Equal(t, ErrGenerateInvalidModelVersionsCode, meshkiterrors.GetCode(err))
	assert.Contains(t, meshkiterrors.GetCause(err), `"branch-a" (model "model-a")`)
	assert.Contains(t, meshkiterrors.GetCause(err), `"v1.2" (model "model-b")`)
	assert.Contains(t, meshkiterrors.GetRemedy(err), "git://github.com/<owner>/<repo>/<branch>/<path>")
}
