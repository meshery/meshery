package registry

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/api/sheets/v4"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestPublishCmd_PreRunEArgCount(t *testing.T) {
	err := publishCmd.PreRunE(publishCmd, []string{"only-one-arg"})
	assert.Error(t, err, "PreRunE should return error if fewer than 5 arguments are passed")
}

func TestPublishCmd_InvalidCredentials(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	err := publishCmd.RunE(publishCmd, []string{"website", "invalid-token", "some-id", "models", "imgs"})
	assert.Error(t, err, "RunE should return error when credentials are invalid")
}

func TestWebsiteSystem_WriteFailure(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	origOutputFormat := outputFormat
	origModelsOutputPath := modelsOutputPath
	defer func() {
		outputFormat = origOutputFormat
		modelsOutputPath = origModelsOutputPath
	}()

	outputFormat = "js"
	// An invalid path that cannot be written to
	modelsOutputPath = "/nonexistent/invalid/dir/that/cannot/exist"

	err := websiteSystem()
	assert.Error(t, err, "websiteSystem must return an error when data.js cannot be written")
}

func TestSpreadsheetRequestError_Non200Status(t *testing.T) {
	resp := &sheets.Spreadsheet{}
	resp.HTTPStatusCode = 403

	errMsg := spreadsheetRequestError(resp, nil)
	assert.Contains(t, errMsg, "did not succeed")
	assert.Contains(t, errMsg, "403")
}

func TestSpreadsheetRequestError_EmptyResponse(t *testing.T) {
	errMsg := spreadsheetRequestError(nil, nil)
	assert.Contains(t, errMsg, "did not succeed")
	assert.Contains(t, errMsg, "empty response")
}

func TestMesherySystem_Unsupported(t *testing.T) {
	err := mesherySystem()
	assert.Error(t, err, "mesherySystem should return an error as publishing to meshery is unsupported")
	assert.Contains(t, err.Error(), "not supported")
}

func TestErrPublish_MesherySystem(t *testing.T) {
	err := mesherySystem()
	pubErr := ErrPublish(err, "meshery")
	assert.Error(t, pubErr)
	assert.Contains(t, pubErr.Error(), "publishing directly to system 'meshery' is not supported")
}

func TestPublishCmd_PreRunEValidation(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	origFormat := outputFormat
	t.Cleanup(func() {
		outputFormat = origFormat
	})

	tests := []struct {
		name      string
		args      []string
		format    string
		wantError bool
	}{
		{
			name:      "rejects unsupported system before network calls",
			args:      []string{"invalid-system", "cred", "sheet", "models", "imgs"},
			format:    "",
			wantError: true,
		},
		{
			name:      "rejects unsupported meshery system before network calls",
			args:      []string{"meshery", "cred", "sheet", "models", "imgs"},
			format:    "",
			wantError: true,
		},
		{
			name:      "rejects invalid output format for website system",
			args:      []string{"website", "cred", "sheet", "models", "imgs"},
			format:    "yaml",
			wantError: true,
		},
		{
			name:      "accepts website with md output format",
			args:      []string{"website", "cred", "sheet", "models", "imgs"},
			format:    "md",
			wantError: false,
		},
		{
			name:      "accepts remote-provider without output format",
			args:      []string{"remote-provider", "cred", "sheet", "models", "imgs"},
			format:    "",
			wantError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outputFormat = tt.format
			err := publishCmd.PreRunE(publishCmd, tt.args)
			if tt.wantError {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestSheetTitleAndID(t *testing.T) {
	title, id, ok := sheetTitleAndID(nil)
	assert.False(t, ok)
	assert.Empty(t, title)
	assert.Zero(t, id)

	title, id, ok = sheetTitleAndID(&sheets.Sheet{})
	assert.False(t, ok)
	assert.Empty(t, title)
	assert.Zero(t, id)

	title, id, ok = sheetTitleAndID(&sheets.Sheet{
		Properties: &sheets.SheetProperties{
			Title:   "Models",
			SheetId: 42,
		},
	})
	assert.True(t, ok)
	assert.Equal(t, "Models", title)
	assert.Equal(t, int64(42), id)
}

func TestPublishCleanupHelpers(t *testing.T) {
	t.Run("removeFileIfExists removes existing file and ignores missing path", func(t *testing.T) {
		tmpPath := filepath.Join(t.TempDir(), "relationships.csv")
		assert.NoError(t, os.WriteFile(tmpPath, []byte("a,b\n"), 0o600))

		assert.NoError(t, removeFileIfExists(tmpPath))
		_, statErr := os.Stat(tmpPath)
		assert.True(t, os.IsNotExist(statErr))

		assert.NoError(t, removeFileIfExists(tmpPath))
		assert.NoError(t, removeFileIfExists(""))
	})

	t.Run("deferred drainCleanups runs registered cleanups on early return", func(t *testing.T) {
		called := 0
		runWithEarlyExit := func() {
			var cleanups []func() error
			defer func() {
				drainCleanups(cleanups)
			}()
			cleanups = append(cleanups, func() error {
				called++
				return nil
			})
		}
		runWithEarlyExit()
		assert.Equal(t, 1, called)
	})

	t.Run("runPendingCleanups keeps only unrun cleanups on error for deferred drain", func(t *testing.T) {
		var calls []string
		cleanups := []func() error{
			func() error {
				calls = append(calls, "first")
				return nil
			},
			func() error {
				calls = append(calls, "second")
				return errors.New("boom")
			},
			func() error {
				calls = append(calls, "third")
				return nil
			},
		}

		err := runPendingCleanups(&cleanups)
		assert.EqualError(t, err, "boom")
		assert.Equal(t, []string{"first", "second"}, calls)

		drainCleanups(cleanups)
		assert.Equal(t, []string{"first", "second", "third"}, calls)
	})
}
