package model

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExportModel(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	const modelName = "model-test-0"
	const modelID = "9f8c8e0a-6b1f-4e2c-9a0d-3d0f3a0f6b21"
	const exportUsage = "Usage: mesheryctl model export [model-name | --model-id <model-id>]\nRun 'mesheryctl model export --help' to see detailed help message"

	tests := []utils.MesheryCommandTest{
		{
			Name:          "given no argument when model export then throw error",
			Args:          []string{"export"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("Please provide a model name or --model-id. " + exportUsage)),
		},
		{
			Name:          "given whitespace argument when model export then throw error",
			Args:          []string{"export", "   "},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("Please provide a model name or --model-id. " + exportUsage)),
		},
		{
			Name:          "given too many arguments when model export then throw error",
			Args:          []string{"export", modelName, "extra-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", exportUsage)),
		},
		{
			Name:          "given both a model name and a model id when model export then throw error",
			Args:          []string{"export", modelName, "--model-id", modelID},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("model name and --model-id are mutually exclusive, provide only one. " + exportUsage)),
		},
		{
			Name:          "given an invalid model id when model export then throw error",
			Args:          []string{"export", "--model-id", "not-a-uuid"},
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(errors.New("Invalid value for --model-id 'not-a-uuid': must be a valid UUID")),
		},
		{
			Name:          "given an invalid output format when model export then throw error",
			Args:          []string{"export", modelName, "--output-format", "invalid-format"},
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(errors.New("Invalid value for --output-format 'invalid-format': valid values are json yaml")),
		},
		{
			Name:          "given an invalid output type when model export then throw error",
			Args:          []string{"export", modelName, "--output-type", "invalid-type"},
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(errors.New("Invalid value for --output-type 'invalid-type': valid values are oci tar")),
		},
	}
	for _, version := range []string{"1.0", "vv0.7.2", "01.7.2", "v01.7.2"} {
		tests = append(tests, utils.MesheryCommandTest{
			Name:          "reject malformed export version " + version,
			Args:          []string{"export", modelName, "--version", version},
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --version '%s': version must be in format X.X.X or vX.X.X", version)),
		})
	}

	mesheryctlflags.InitValidators(ModelCmd)
	utils.InvokeMesheryctlTestCommand(t, update, ModelCmd, tests, currDir, "model")
}

// TestExportModelHelpShowsModelName checks that the help synopsis names the
// model argument the command requires. Help short-circuits before argument
// validation and the server request, so no Meshery server is needed.
func TestExportModelHelpShowsModelName(t *testing.T) {
	defer utils.ResetCommandFlags(ModelCmd, t)

	buf := new(bytes.Buffer)
	ModelCmd.SetArgs([]string{"export", "--help"})
	ModelCmd.SetOut(buf)

	err := ModelCmd.Execute()
	assert.NoError(t, err)

	// The test runs under ModelCmd, so the usage line starts at "model".
	output := buf.String()
	assert.Contains(t, output, "Usage:\n  model export [model-name] [flags]\n")
	assert.NotContains(t, output, "model export [flags]")
	// The model can also be selected by ID; the flag is the alternative to
	// the positional name.
	assert.Contains(t, output, "--model-id string")
	assert.Contains(t, output, "mutually exclusive with [model-name]")
}

func TestExportModelToFile(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	oldToken := utils.TokenFlag
	defer func() { utils.TokenFlag = oldToken }()
	utils.TokenFlag = utils.GetToken(t)
	mesheryctlflags.InitValidators(ModelCmd)

	const modelName = "test-model"

	for _, tc := range []struct{ name, version, file string }{
		{"default", "", "test-model.tar"},
		{"bare 0.7.1", "0.7.1", "test-model-0.7.1.tar"},
		{"bare 0.7.2", "0.7.2", "test-model-0.7.2.tar"},
		{"prefixed", "v0.7.2", "test-model-v0.7.2.tar"},
		{"prerelease and build metadata", "0.7.2-rc.1+build.3", "test-model-0.7.2-rc.1+build.3.tar"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer utils.ResetCommandFlags(ModelCmd, t)
			outputDir := t.TempDir()
			// Exporting the same model again replaces its previous archive.
			require.NoError(t, os.WriteFile(filepath.Join(outputDir, tc.file), []byte("old archive"), 0o600))
			args := []string{"export", modelName, "--output-location", outputDir}

			// Must match the URL export.go requests: httpmock answers only an exact match.
			queryParams := url.Values{}
			queryParams.Set("name", modelName)
			queryParams.Set("outputFormat", "yaml")
			queryParams.Set("fileType", "oci")
			queryParams.Set("components", "true")
			queryParams.Set("relationships", "true")

			if tc.version != "" {
				args = append(args, "--version", tc.version)
				queryParams.Set("version", tc.version)
			}
			exportURL := fmt.Sprintf("%s/api/registry/export?%s", testContext.BaseURL, queryParams.Encode())
			exportedContent := []byte("exported-model-archive:" + tc.version)
			httpmock.RegisterResponder("GET", exportURL, httpmock.NewBytesResponder(200, exportedContent))

			buf := utils.SetupMeshkitLoggerTesting(t, false)
			ModelCmd.SetArgs(args)
			ModelCmd.SetOut(buf)
			err := ModelCmd.Execute()

			if refusesArchiveReplacement() {
				require.ErrorContains(t, err, archiveRefusalMessage())
				got, readErr := os.ReadFile(filepath.Join(outputDir, tc.file))
				require.NoError(t, readErr)
				assert.Equal(t, "old archive", string(got))
				return
			}
			require.NoError(t, err)
			got, err := os.ReadFile(filepath.Join(outputDir, tc.file))
			require.NoError(t, err)
			assert.Equal(t, exportedContent, got)
			if runtime.GOOS != "windows" {
				info, err := os.Stat(filepath.Join(outputDir, tc.file))
				require.NoError(t, err)
				assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
			}
			assert.Contains(t, buf.String(), "Exported model to")
		})
	}
}

// TestExportModelByID checks that --model-id is sent as id= and that the
// archive is named after the ID when no model name is given.
func TestExportModelByID(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	oldToken := utils.TokenFlag
	defer func() { utils.TokenFlag = oldToken }()
	utils.TokenFlag = utils.GetToken(t)
	mesheryctlflags.InitValidators(ModelCmd)
	defer utils.ResetCommandFlags(ModelCmd, t)

	const modelID = "9f8c8e0a-6b1f-4e2c-9a0d-3d0f3a0f6b21"
	outputDir := t.TempDir()

	queryParams := url.Values{}
	queryParams.Set("id", modelID)
	queryParams.Set("outputFormat", "yaml")
	queryParams.Set("fileType", "oci")
	queryParams.Set("components", "true")
	queryParams.Set("relationships", "true")

	exportURL := fmt.Sprintf("%s/api/registry/export?%s", testContext.BaseURL, queryParams.Encode())
	exportedContent := []byte("exported-model-by-id")
	httpmock.RegisterResponder("GET", exportURL, httpmock.NewBytesResponder(200, exportedContent))

	buf := utils.SetupMeshkitLoggerTesting(t, false)
	ModelCmd.SetArgs([]string{"export", "--model-id", modelID, "--output-location", outputDir})
	ModelCmd.SetOut(buf)

	require.NoError(t, ModelCmd.Execute())
	got, err := os.ReadFile(filepath.Join(outputDir, modelID+".tar"))
	require.NoError(t, err)
	assert.Equal(t, exportedContent, got)
	assert.Contains(t, buf.String(), "Exported model to")
}

func TestExportModelKeepsEachVersion(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	oldToken := utils.TokenFlag
	defer func() { utils.TokenFlag = oldToken }()
	utils.TokenFlag = utils.GetToken(t)
	mesheryctlflags.InitValidators(ModelCmd)
	defer utils.ResetCommandFlags(ModelCmd, t)

	httpmock.RegisterResponder("GET", fmt.Sprintf("%s/api/registry/export", testContext.BaseURL),
		func(req *http.Request) (*http.Response, error) {
			return httpmock.NewStringResponse(200, req.URL.Query().Get("version")), nil
		})

	outputDir := t.TempDir()
	ModelCmd.SetOut(utils.SetupMeshkitLoggerTesting(t, false))
	for _, version := range []string{"0.7.1", "0.7.2"} {
		ModelCmd.SetArgs([]string{"export", "test-model", "--output-location", outputDir, "--output-type", "tar", "--version", version})
		require.NoError(t, ModelCmd.Execute())
	}

	for file, version := range map[string]string{"test-model-0.7.1.tar.gz": "0.7.1", "test-model-0.7.2.tar.gz": "0.7.2"} {
		got, err := os.ReadFile(filepath.Join(outputDir, file))
		require.NoError(t, err)
		assert.Equal(t, version, string(got))
	}
}

func TestExportModelDeprecatedPageFlag(t *testing.T) {
	defer utils.ResetCommandFlags(ModelCmd, t)
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	oldToken := utils.TokenFlag
	defer func() { utils.TokenFlag = oldToken }()
	utils.TokenFlag = utils.GetToken(t)
	mesheryctlflags.InitValidators(ModelCmd)

	const modelName = "test-model"
	exportedContent := []byte("exported-model-archive-bytes")

	// --page is deprecated and must not be sent: the export API ignores it.
	// httpmock answers only an exact URL match, so a request carrying page=2 would fail.
	queryParams := url.Values{}
	queryParams.Set("name", modelName)
	queryParams.Set("outputFormat", "yaml")
	queryParams.Set("fileType", "oci")
	queryParams.Set("components", "true")
	queryParams.Set("relationships", "true")

	exportURL := fmt.Sprintf("%s/api/registry/export?%s", testContext.BaseURL, queryParams.Encode())
	httpmock.RegisterResponder("GET", exportURL,
		httpmock.NewBytesResponder(200, exportedContent))

	outputDir := t.TempDir()
	buf := utils.SetupMeshkitLoggerTesting(t, false)
	ModelCmd.SetArgs([]string{"export", modelName, "--output-location", outputDir, "--page", "2"})
	ModelCmd.SetOut(buf)

	err := ModelCmd.Execute()
	assert.NoError(t, err)

	got, err := os.ReadFile(filepath.Join(outputDir, modelName+".tar"))
	assert.NoError(t, err)
	assert.Equal(t, exportedContent, got)
	assert.Contains(t, buf.String(), "Flag --page has been deprecated")
}
