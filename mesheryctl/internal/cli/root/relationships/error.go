package relationships

import (
	"github.com/meshery/meshkit/errors"
)

var (
	ErrEmptySheetDataCode = "mesheryctl-1204"
	ErrEmptyCSVDataCode   = "mesheryctl-1246"
)

const (
	errInvalidArg = "only one argument must be provided and needs to be enclosed by double quotes if it contains spaces (eg. \"model name\", modelName)"
)

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func ErrEmptySheetData(err error) error {
	return errors.New(
		ErrEmptySheetDataCode,
		errors.Alert,
		[]string{"Invalid or empty spreadsheet provided"},
		[]string{errString(err)},
		[]string{"The spreadsheet must contain valid relationship entries with the required headers."},
		[]string{"Ensure the spreadsheet contains at least two headers and corresponding values for it's headers. Refer to the Meshery relationship csv for the expected spreadsheet format \"https://github.com/meshery/meshery/blob/master/mesheryctl/templates/template-csvs/Relationships.csv\""},
	)
}

func ErrEmptyCSVData(err error) error {
	return errors.New(
		ErrEmptyCSVDataCode,
		errors.Alert,
		[]string{"Invalid or empty CSV file provided"},
		[]string{errString(err)},
		[]string{"The CSV file must contain valid relationship entries with the required headers."},
		[]string{"Ensure the CSV file contains two header rows and at least one data row with a minimum of 15 columns. Refer to the Meshery relationship CSV template: \"https://github.com/meshery/meshery/blob/master/mesheryctl/templates/template-csvs/Relationships.csv\""},
	)
}
