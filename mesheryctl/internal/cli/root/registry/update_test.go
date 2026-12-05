package registry

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
)

func TestInvokeCompUpdate_ComponentsSheetError(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	// Backup original state
	origSpreadsheetID := spreadsheeetID
	origSheetGID := sheetGID
	origCompCSVPath := componentCSVFilePath
	origModelName := modelName
	origModelLocation := modelLocation
	origLogFile := logFile

	defer func() {
		spreadsheeetID = origSpreadsheetID
		sheetGID = origSheetGID
		componentCSVFilePath = origCompCSVPath
		modelName = origModelName
		modelLocation = origModelLocation
		logFile = origLogFile
	}()

	// Use a missing local file so the components sheet read fails without
	// making a network request to Google Sheets.
	spreadsheeetID = "invalid-spreadsheet-id"
	sheetGID = 0
	componentCSVFilePath = filepath.Join(t.TempDir(), "missing-components.csv")
	modelName = ""
	modelLocation = "./models"
	logFile = nil

	err := InvokeCompUpdate()
	assert.Error(t, err, "InvokeCompUpdate must return an error when the Components sheet cannot be read")
}

func TestUpdateCmd_InvalidCredentials(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	origCred := spreadsheeetCred
	origID := spreadsheeetID
	defer func() {
		spreadsheeetCred = origCred
		spreadsheeetID = origID
	}()

	spreadsheeetCred = "invalid-token"
	spreadsheeetID = "some-id"

	err := updateCmd.RunE(updateCmd, []string{})
	assert.Error(t, err, "updateCmd.RunE must return an error when credentials are invalid")
}

func TestErrUpdateRegistry_WithNon200Status(t *testing.T) {
	err := fmt.Errorf("request to Google Spreadsheet returned HTTP status 404")
	registryErr := ErrUpdateRegistry(err, "./models")
	assert.NotNil(t, registryErr)
	assert.Contains(t, registryErr.Error(), "404")
}

func TestUpdateCmd_UnexpectedArgs(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)

	origLogDirPath := logDirPath
	tempLogDir := filepath.Join(t.TempDir(), "logs", "registry")
	logDirPath = tempLogDir
	t.Cleanup(func() {
		logDirPath = origLogDirPath
		RegistryCmd.SetArgs(nil)
	})

	RegistryCmd.SetArgs([]string{"update", "unexpected-arg"})
	err := RegistryCmd.Execute()
	assert.Error(t, err)
	assert.Equal(t, utils.ErrInvalidArgumentCode, meshkiterrors.GetCode(err))
	assert.Contains(t, err.Error(), "too many arguments specified")
	assert.Contains(t, err.Error(), "Usage: mesheryctl registry update [flags]\nRun 'mesheryctl registry update --help' to see detailed help message")

	_, statErr := os.Stat(tempLogDir)
	assert.True(t, os.IsNotExist(statErr), "PreRunE must not create log directory when positional args are rejected")
}
