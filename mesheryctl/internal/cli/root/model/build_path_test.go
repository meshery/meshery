package model

import (
	archiveTar "archive/tar"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitOci "github.com/meshery/meshkit/models/oci"
	"github.com/stretchr/testify/require"
)

// TestModelBuildModelPathAsVersion covers a path to a model directory, such as models/knative-serving,
// given in place of [model-name]/[model-version]. It used to skip the version check and package
// every version of the model into one archive.
func TestModelBuildModelPathAsVersion(t *testing.T) {
	// quote is the quote the suggested command uses for a word holding a space
	quote := "'"
	if runtime.GOOS == "windows" {
		quote = `"`
	}
	// command returns the suggested command for a --path, from a format with %s for the parent directory
	command := func(format, parent string) func(path string) string {
		return func(path string) string {
			return fmt.Sprintf(format, filepath.Join(path, parent))
		}
	}
	refused := func(arg, version string, suggestion func(path string) string) func(path string) error {
		return func(path string) error {
			return ErrModelBuildFromStrings(errBuildUsage, fmt.Sprintf(
				"\n%s is a path to a model directory, not [model-name]/[model-version]\nTo build model %s, pass its parent directory with --path:\n%s",
				arg, version, suggestion(path),
			))
		}
	}

	tests := []struct {
		Name string
		// Path is the --path to use, relative to the test directory
		Path string
		// Definitions maps each model definition file to create under --path to the model name it declares
		Definitions map[string]string
		// Arg is the build argument
		Arg string
		// ExpectedFile is the only file written to the working directory, empty if an error is expected
		ExpectedFile string
		// ExpectedContent is a path that must exist in the archive
		ExpectedContent string
		// ExpectedError returns the expected error for the given --path
		ExpectedError func(path string) error
	}{
		{
			Name: "given model directory with several versions as model path when model build then throw error",
			Definitions: map[string]string{
				"parent/demo/v1.0.0/model.json": "demo",
				"parent/demo/v2.0.0/model.json": "demo",
			},
			Arg:           "parent/demo",
			ExpectedError: refused("parent/demo", "demo", command("mesheryctl model build demo --path %s", "parent")),
		},
		{
			Name:          "given model directory with one version as model path when model build then throw error",
			Definitions:   map[string]string{"parent/demo/v1.0.0/model.json": "demo"},
			Arg:           "parent/demo",
			ExpectedError: refused("parent/demo", "demo", command("mesheryctl model build demo --path %s", "parent")),
		},
		{
			Name:          "given model directory with yaml definition as model path when model build then throw error",
			Definitions:   map[string]string{"parent/demo/v1.0.0/model.yaml": "demo"},
			Arg:           "parent/demo",
			ExpectedError: refused("parent/demo", "demo", command("mesheryctl model build demo --path %s", "parent")),
		},
		{
			Name:          "given model directory as model path and --path with a space when model build then suggested --path is quoted",
			Path:          "with space",
			Definitions:   map[string]string{"parent/demo/v1.0.0/model.json": "demo"},
			Arg:           "parent/demo",
			ExpectedError: refused("parent/demo", "demo", command("mesheryctl model build demo --path "+quote+"%s"+quote, "parent")),
		},
		{
			Name:          "given model directory with a space in its name as model path when model build then suggested model name is quoted",
			Definitions:   map[string]string{"parent/my model/v1.0.0/model.json": "my model"},
			Arg:           "parent/my model",
			ExpectedError: refused("parent/my model", "my model", command("mesheryctl model build "+quote+"my model"+quote+" --path %s", "parent")),
		},
		{
			Name: "given model directory with several versions one level down as model path when model build then throw error",
			Definitions: map[string]string{
				"models/knative-serving/1.18.1/v1.0.0/model.json":  "knative-serving",
				"models/knative-serving/v1.24.2/v1.0.0/model.json": "knative-serving",
			},
			Arg:           "models/knative-serving",
			ExpectedError: refused("models/knative-serving", "knative-serving", command("mesheryctl model build knative-serving --path %s", "models")),
		},
		{
			Name:          "given model directory with one version one level down as model path when model build then throw error",
			Definitions:   map[string]string{"models/aad-pod-identity/4.1.18/v1.0.0/model.json": "aad-pod-identity"},
			Arg:           "models/aad-pod-identity",
			ExpectedError: refused("models/aad-pod-identity", "aad-pod-identity", command("mesheryctl model build aad-pod-identity --path %s", "models")),
		},
		{
			Name: "given name and version when model build then only that version is built",
			Definitions: map[string]string{
				"demo/v1.0.0/model.json": "demo",
				"demo/v2.0.0/model.json": "demo",
			},
			Arg:             "demo/v1.0.0",
			ExpectedFile:    "demo-v1.0.0.tar",
			ExpectedContent: "model.json",
		},
		{
			Name:            "given name and version with definition one level down when model build then model is built",
			Definitions:     map[string]string{"aad-pod-identity/4.1.18/v1.0.0/model.json": "aad-pod-identity"},
			Arg:             "aad-pod-identity/4.1.18",
			ExpectedFile:    "aad-pod-identity-4.1.18.tar",
			ExpectedContent: "v1.0.0/model.json",
		},
		{
			Name:            "given name and version with unparseable definition one level down when model build then model is built",
			Definitions:     map[string]string{"aad-pod-identity/4.1.18/v1.0.0/model.json": ""},
			Arg:             "aad-pod-identity/4.1.18",
			ExpectedFile:    "aad-pod-identity-4.1.18.tar",
			ExpectedContent: "v1.0.0/model.json",
		},
		{
			Name:            "given name and version with definition two levels down when model build then model is built",
			Definitions:     map[string]string{"deep/v1.0.0/defs/core/model.json": "deep"},
			Arg:             "deep/v1.0.0",
			ExpectedFile:    "deep-v1.0.0.tar",
			ExpectedContent: "defs/core/model.json",
		},
		{
			Name:            "given version named after its model when model build then model is built",
			Definitions:     map[string]string{"foo/foo/v1.0.0/model.json": "foo"},
			Arg:             "foo/foo",
			ExpectedFile:    "foo-foo.tar",
			ExpectedContent: "v1.0.0/model.json",
		},
		{
			Name: "given name only and several versions when model build then throw error",
			Definitions: map[string]string{
				"demo/v1.0.0/model.json": "demo",
				"demo/v2.0.0/model.json": "demo",
			},
			Arg: "demo",
			ExpectedError: func(string) error {
				return ErrModelBuildFromStrings(errBuildUsage, fmt.Sprintf(errBuildMultiVersionNotSupported, "v1.0.0, v2.0.0"))
			},
		},
		{
			Name:        "given name and nonexistent version when model build then throw error",
			Definitions: map[string]string{"demo/v1.0.0/model.json": "demo"},
			Arg:         "demo/v9.9.9",
			ExpectedError: func(path string) error {
				return ErrModelBuildFromStrings(errBuildUsage, fmt.Sprintf(errBuildFolderNotFound, filepath.Join(path, "demo", "v9.9.9")))
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), tc.Path)
			for file, modelName := range tc.Definitions {
				// an empty model name stands for a definition that cannot be parsed
				definition := "{not valid"
				if modelName != "" {
					definition = fmt.Sprintf(`{"schemaVersion": "models.meshery.io/v1beta2", "name": %q, "version": "v1.0.0"}`, modelName)
				}
				path := filepath.Join(root, file)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, []byte(definition), 0o644))
			}

			// archives are written to the working directory
			workDir := t.TempDir()
			t.Chdir(workDir)

			cmd := newModelBuildCommandForTest()
			defer utils.ResetCommandFlags(buildModelCmd, t)
			cmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))
			cmd.SetArgs([]string{"build", tc.Arg, "--path", root})
			err := cmd.Execute()

			written, readErr := os.ReadDir(workDir)
			require.NoError(t, readErr)

			if tc.ExpectedError != nil {
				require.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tc.ExpectedError(root))
				require.Empty(t, written, "no archive must be written when the build is refused")
				return
			}

			require.NoError(t, err)
			require.Len(t, written, 1)
			require.Equal(t, tc.ExpectedFile, written[0].Name())

			extractDir := t.TempDir()
			require.NoError(t, meshkitOci.UnCompressOCIArtifact(tc.ExpectedFile, extractDir))
			require.FileExists(t, filepath.Join(extractDir, tc.ExpectedContent))
		})
	}
}

// archivedDefinitions returns the paths of the model definitions packaged in the archive.
func archivedDefinitions(t *testing.T, archive string) []string {
	t.Helper()
	img, err := tarball.ImageFromPath(archive, nil)
	require.NoError(t, err)
	layers, err := img.Layers()
	require.NoError(t, err)

	definitions := []string{}
	for _, layer := range layers {
		content, err := layer.Uncompressed()
		require.NoError(t, err)
		defer func() { _ = content.Close() }()

		reader := archiveTar.NewReader(content)
		for {
			header, err := reader.Next()
			if err == io.EOF {
				break
			}
			require.NoError(t, err)
			if strings.HasSuffix(header.Name, "model.json") {
				definitions = append(definitions, header.Name)
			}
		}
	}
	return definitions
}

// TestModelBuildArgumentForms covers the forms in which a shell completes, or a user types, the
// build argument. It used to be split on "/" as typed: a leading "./" or a trailing separator
// counted as a part of its own, and on Windows a backslash did not separate anything, so the
// whole path was taken as the model name.
func TestModelBuildArgumentForms(t *testing.T) {
	tests := []struct {
		Name string
		// Arg is the build argument, passed with the path separator of the platform
		Arg string
		// ExpectedArchive is the only archive written, relative to the working directory
		ExpectedArchive string
		// ExpectedDefinition is the only model definition in the archive
		ExpectedDefinition string
		// ExpectedError is set if the argument must be refused
		ExpectedError error
	}{
		{
			Name:               "given name when model build then model is built",
			Arg:                "demo",
			ExpectedArchive:    "demo.tar",
			ExpectedDefinition: "v1.0.0/model.json",
		},
		{
			Name:               "given name with trailing separator when model build then archive is named after the model",
			Arg:                "demo/",
			ExpectedArchive:    "demo.tar",
			ExpectedDefinition: "v1.0.0/model.json",
		},
		{
			Name:               "given name with leading dot when model build then model is built",
			Arg:                "./demo",
			ExpectedArchive:    "demo.tar",
			ExpectedDefinition: "v1.0.0/model.json",
		},
		{
			Name:               "given name and version when model build then version is built",
			Arg:                "demo/v1.0.0",
			ExpectedArchive:    "demo-v1.0.0.tar",
			ExpectedDefinition: "model.json",
		},
		{
			Name:               "given name and version with trailing separator when model build then version is built",
			Arg:                "demo/v1.0.0/",
			ExpectedArchive:    "demo-v1.0.0.tar",
			ExpectedDefinition: "model.json",
		},
		{
			Name:               "given name and version with leading dot when model build then version is built",
			Arg:                "./demo/v1.0.0",
			ExpectedArchive:    "demo-v1.0.0.tar",
			ExpectedDefinition: "model.json",
		},
		{
			Name: "given path to a model directory when model build then throw error",
			Arg:  "models/nested",
			ExpectedError: ErrModelBuildFromStrings(errBuildUsage, fmt.Sprintf(
				errBuildModelPathAsVersion, "models/nested", "nested", "nested", "models",
			)),
		},
		{
			Name:          "given path below a version when model build then throw error",
			Arg:           "demo/v1.0.0/components",
			ExpectedError: ErrModelBuildFromStrings(errBuildUsage),
		},
		{
			Name:          "given current directory when model build then throw error",
			Arg:           ".",
			ExpectedError: ErrModelBuildFromStrings(errBuildUsage),
		},
		{
			Name:          "given name with parent reference when model build then throw error",
			Arg:           "demo/..",
			ExpectedError: ErrModelBuildFromStrings(errBuildUsage),
		},
		{
			Name:          "given name and version with parent reference when model build then throw error",
			Arg:           "demo/v1.0.0/..",
			ExpectedError: ErrModelBuildFromStrings(errBuildUsage),
		},
		{
			Name:          "given path in the parent directory when model build then throw error",
			Arg:           "../demo",
			ExpectedError: ErrModelBuildFromStrings(errBuildUsage),
		},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			workDir := t.TempDir()
			t.Chdir(workDir)
			for dir, modelName := range map[string]string{"demo": "demo", "models/nested": "nested"} {
				versionDir := filepath.Join(dir, "v1.0.0")
				require.NoError(t, os.MkdirAll(filepath.Join(versionDir, "components"), 0o755))
				definition := fmt.Sprintf(`{"name": %q, "version": "v1.0.0"}`, modelName)
				require.NoError(t, os.WriteFile(filepath.Join(versionDir, "model.json"), []byte(definition), 0o644))
			}

			cmd := newModelBuildCommandForTest()
			defer utils.ResetCommandFlags(buildModelCmd, t)
			cmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))
			cmd.SetArgs([]string{"build", filepath.FromSlash(tc.Arg), "--path", "."})
			err := cmd.Execute()

			// look in the model directories too, where a misread argument can leave the archive
			archives := []string{}
			require.NoError(t, filepath.WalkDir(".", func(path string, _ fs.DirEntry, err error) error {
				if filepath.Ext(path) == ".tar" {
					archives = append(archives, filepath.ToSlash(path))
				}
				return err
			}))

			if tc.ExpectedError != nil {
				require.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tc.ExpectedError)
				require.Empty(t, archives, "no archive must be written when the build is refused")
				return
			}

			require.NoError(t, err)
			require.Equal(t, []string{tc.ExpectedArchive}, archives)
			require.Equal(t, []string{tc.ExpectedDefinition}, archivedDefinitions(t, tc.ExpectedArchive))
		})
	}
}

func TestShellQuoteFor(t *testing.T) {
	tests := []struct {
		Name     string
		GOOS     string
		Input    string
		Expected string
	}{
		{Name: "given plain relative path on linux then unchanged", GOOS: "linux", Input: "models", Expected: "models"},
		{Name: "given plain absolute path on linux then unchanged", GOOS: "linux", Input: "/tmp/models-1.0_x", Expected: "/tmp/models-1.0_x"},
		{Name: "given path with a space on linux then single quoted", GOOS: "linux", Input: "with space/parent", Expected: "'with space/parent'"},
		{Name: "given model name with a space on darwin then single quoted", GOOS: "darwin", Input: "my model", Expected: "'my model'"},
		{Name: "given path with shell-special characters on linux then single quoted", GOOS: "linux", Input: "a$b;c", Expected: "'a$b;c'"},
		{Name: "given path with a single quote on linux then quote is escaped", GOOS: "linux", Input: "it's", Expected: `'it'\''s'`},
		{Name: "given empty path on linux then empty quotes", GOOS: "linux", Input: "", Expected: "''"},
		{Name: "given plain windows path on windows then unchanged", GOOS: "windows", Input: `C:\models\parent`, Expected: `C:\models\parent`},
		{Name: "given path with a space on windows then double quoted", GOOS: "windows", Input: `C:\my models\parent`, Expected: `"C:\my models\parent"`},
		{Name: "given model name with a space on windows then double quoted", GOOS: "windows", Input: "my model", Expected: `"my model"`},
		{Name: "given path with a single quote on windows then double quoted", GOOS: "windows", Input: "it's", Expected: `"it's"`},
		{Name: "given empty path on windows then empty quotes", GOOS: "windows", Input: "", Expected: `""`},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			require.Equal(t, tc.Expected, shellQuoteFor(tc.GOOS, tc.Input))
		})
	}
}

func TestDeclaredModelNamesReturnsReadErrors(t *testing.T) {
	t.Run("given missing directory then return error", func(t *testing.T) {
		_, err := declaredModelNames(filepath.Join(t.TempDir(), "missing"))
		require.Error(t, err)
	})

	t.Run("given unreadable model definition then return error", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("file permissions cannot make a file unreadable on Windows")
		}
		if os.Geteuid() == 0 {
			t.Skip("permission checks do not apply when running as root")
		}
		dir := t.TempDir()
		definition := filepath.Join(dir, "model.json")
		require.NoError(t, os.WriteFile(definition, []byte(`{"name": "demo"}`), 0o644))
		require.NoError(t, os.Chmod(definition, 0o000))

		_, err := declaredModelNames(dir)
		require.ErrorIs(t, err, os.ErrPermission)
	})
}
