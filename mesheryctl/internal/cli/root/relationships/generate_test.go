package relationships

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/google/go-cmp/cmp"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/sheets/v4"
)

func TestGenerateErrorOutput(t *testing.T) {
	// setup current context
	utils.SetupContextEnv(t)

	// test scenarios for fetching data
	tests := []struct {
		Name           string
		Args           []string
		ExpectError    bool
		ErrorSubstring string
		ExpectedError  error
	}{
		{
			Name:           "Given no input flags, when generate runs, then it errors with missing required flag",
			Args:           []string{"generate"},
			ExpectError:    true,
			ErrorSubstring: "at least one of the flags",
		},
		{
			Name:           "Given only spreadsheet-id, when generate runs, then it errors with missing spreadsheet-cred",
			Args:           []string{"generate", "--spreadsheet-id", "1"},
			ExpectError:    true,
			ErrorSubstring: "spreadsheet-cred",
		},
		{
			Name:           "Given nonexistent CSV file path, when generate runs, then it errors with file read error",
			Args:           []string{"generate", "--file", "/nonexistent/file.csv"},
			ExpectError:    true,
			ErrorSubstring: "File read error",
		},
		{
			Name:           "Given both file and spreadsheet-id, when generate runs, then it errors with mutually exclusive flags",
			Args:           []string{"generate", "--file", "test.csv", "--spreadsheet-id", "1", "--spreadsheet-cred", "cred"},
			ExpectError:    true,
			ErrorSubstring: "if any flags in the group",
		},
	}

	// run tests
	for _, tt := range tests {
		tt := tt
		t.Run(tt.Name, func(t *testing.T) {
			defer utils.ResetCommandFlags(RelationshipCmd, t)
			defer utils.ResetCommandFlags(generateCmd, t)
			relationshipGenerateFlag = cmdRelationshipGenerateFlag{}

			generateCmd.Flags().VisitAll(func(f *pflag.Flag) {
				f.Changed = false
			})
			mesheryctlflags.InitValidators(RelationshipCmd)
			RelationshipCmd.SetArgs(tt.Args)
			err := RelationshipCmd.Execute()

			if err != nil {
				if tt.ExpectError {
					if tt.ExpectedError != nil {
						utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
					}
					if tt.ErrorSubstring != "" {
						assert.Contains(t, err.Error(), tt.ErrorSubstring)
					}
					return
				}
				t.Fatal(err)
			}

			if tt.ExpectError {
				t.Fatalf("expected an error but command succeeded")
			}
		})
	}
}

func TestGenerateDataOutput(t *testing.T) {
	// setup current context
	utils.SetupContextEnv(t)

	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	// test scenarios for fetching data
	tests := []struct {
		Name             string
		Args             []string
		Fixture          string
		ExpectedResponse string
		ExpectError      bool
		IsOutputGolden   bool
		ExpectedError    error
	}{
		{
			Name:             "Generate registered relationships",
			Args:             []string{"generate", "--spreadsheet-cred", "$CRED", "--spreadsheet-id", "1"},
			Fixture:          "generate.relationship.sheet.data.golden",
			ExpectedResponse: "generate.relationship.output.golden",
			IsOutputGolden:   true,
			ExpectError:      false,
		},
	}

	// run tests
	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {

			defer utils.ResetCommandFlags(RelationshipCmd, t)

			fixturesDir := filepath.Join(currDir, "fixtures")

			originalStdout := os.Stdout
			b := utils.SetupMeshkitLoggerTesting(t, false)
			defer func() {
				os.Stdout = originalStdout
			}()

			originalPath := relationshipsOutputPath
			defer func() { relationshipsOutputPath = originalPath }()
			relationshipsOutputPath = "./testdata/generate.relationship.json.output.golden"

			originalFetch := fetchSheetValues
			defer func() { fetchSheetValues = originalFetch }()

			golden := utils.NewGoldenFile(t, tt.Fixture, fixturesDir)
			sheetData := golden.Load()

			var sheetDataParsed map[string]interface{}
			if err := json.Unmarshal([]byte(sheetData), &sheetDataParsed); err != nil {
				t.Fatal("Error parsing golden sheet data:", err)
			}

			fetchSheetValues = func(id, cred string) (*sheets.ValueRange, error) {
				return &sheets.ValueRange{
					ServerResponse: googleapi.ServerResponse{
						HTTPStatusCode: 200,
					},
					MajorDimension: "ROWS",
					Range:          "Relationships!A1:O1000",
					Values: [][]interface{}{
						{},
						{},
						sheetDataParsed["ROW3"].([]interface{}),
					},
				}, nil
			}

			mesheryctlflags.InitValidators(RelationshipCmd)
			RelationshipCmd.SetArgs(tt.Args)
			RelationshipCmd.SetOut(originalStdout)
			err := RelationshipCmd.Execute()

			// to validate the expected errors
			if err != nil {
				if tt.ExpectError {

					utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
					return
				}

				t.Fatal(err)
			}

			if tt.ExpectError {
				t.Fatalf("expected an error but command succeeded")
			}

			actualResponse := b.String()

			testdataDir := filepath.Join(currDir, "testdata")
			golden = utils.NewGoldenFile(t, tt.ExpectedResponse, testdataDir)

			if *update {
				golden.Write(actualResponse)
			}
			expectedResponse := golden.Load()

			cleanedActualResponse := utils.CleanStringFromHandlePagination(actualResponse)
			cleanedExceptedResponse := utils.CleanStringFromHandlePagination(expectedResponse)

			utils.Equals(t, cleanedExceptedResponse, cleanedActualResponse)

			// Validate generated json file
			relationshipData, err := os.ReadFile(relationshipsOutputPath)
			if err != nil {
				t.Fatal("Error in reading file 'relationships-data-test.json': ", err)
			}

			jsonFilePath := "./testdata/relationships-data-test.json"
			expectedRelationshipData, err := os.ReadFile(jsonFilePath)
			if err != nil {
				t.Fatal("Error in reading file 'generate.relationship.json.output.golden': ", err)
			}
			assert.JSONEqf(t, string(expectedRelationshipData), string(relationshipData), "Generated JSON data does not match expected data.\n Difference: %s", cmp.Diff(relationshipData, expectedRelationshipData))

		})
		t.Log("Generate experimental relationship test for sheetdata validation has passed")
	}
}

func TestGenerateCSVDataOutput(t *testing.T) {
	// setup current context
	utils.SetupContextEnv(t)

	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	tests := []struct {
		Name        string
		CSVFixture  string
		ExpectError bool
	}{
		{
			Name:        "Generate relationships from CSV file",
			CSVFixture:  "generate.relationship.csv.data.golden",
			ExpectError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			defer utils.ResetCommandFlags(RelationshipCmd, t)

			fixturesDir := filepath.Join(currDir, "fixtures")
			csvPath := filepath.Join(fixturesDir, tt.CSVFixture)

			outputPath := filepath.Join(t.TempDir(), "output.json")

			originalStdout := os.Stdout
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			defer func() {
				os.Stdout = originalStdout
			}()

			mesheryctlflags.InitValidators(RelationshipCmd)
			RelationshipCmd.SetArgs([]string{"generate", "--file", csvPath, "--output", outputPath})
			RelationshipCmd.SetOut(originalStdout)
			err := RelationshipCmd.Execute()

			if err != nil {
				if tt.ExpectError {
					return
				}
				t.Fatal(err)
			}

			if tt.ExpectError {
				t.Fatalf("expected an error but command succeeded")
			}

			// Validate generated json file matches expected output
			relationshipData, err := os.ReadFile(outputPath)
			if err != nil {
				t.Fatal("Error reading generated JSON file:", err)
			}

			jsonFilePath := "./testdata/relationships-data-csv-test.json"
			expectedRelationshipData, err := os.ReadFile(jsonFilePath)
			if err != nil {
				t.Fatal("Error reading expected JSON file:", err)
			}
			assert.JSONEqf(t, string(expectedRelationshipData), string(relationshipData), "Generated JSON data from CSV does not match expected data.\n Difference: %s", cmp.Diff(relationshipData, expectedRelationshipData))
		})
		t.Log("Generate CSV relationship test passed")
	}
}

func TestCellToString(t *testing.T) {
	tests := []struct {
		name     string
		input    interface{}
		expected string
	}{
		{
			name:     "nil value returns empty string",
			input:    nil,
			expected: "",
		},
		{
			name:     "string value returned as-is",
			input:    "relationship-model",
			expected: "relationship-model",
		},
		{
			name:     "float64 formatted as string",
			input:    float64(1.5),
			expected: "1.5",
		},
		{
			name:     "int formatted as string",
			input:    int(42),
			expected: "42",
		},
		{
			name:     "boolean true formatted as string",
			input:    true,
			expected: "true",
		},
		{
			name:     "boolean false formatted as string",
			input:    false,
			expected: "false",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := cellToString(tt.input)
			assert.Equal(t, tt.expected, res)
		})
	}
}

func TestGenerateCmd_SheetNilAndHTTPErrorHandling(t *testing.T) {
	tests := []struct {
		name        string
		mockResp    *sheets.ValueRange
		mockErr     error
		expectCode  string
		containDiag string
	}{
		{
			name:        "Nil response returns ErrEmptySheetData with empty response diagnostic",
			mockResp:    nil,
			mockErr:     nil,
			expectCode:  ErrEmptySheetDataCode,
			containDiag: "empty response",
		},
		{
			name: "Non-200 HTTP 403 status returns ErrEmptySheetData with status code diagnostic",
			mockResp: func() *sheets.ValueRange {
				r := &sheets.ValueRange{}
				r.HTTPStatusCode = 403
				return r
			}(),
			mockErr:     nil,
			expectCode:  ErrEmptySheetDataCode,
			containDiag: "HTTP status 403",
		},
		{
			name: "Non-200 HTTP 404 status returns ErrEmptySheetData with status code diagnostic",
			mockResp: func() *sheets.ValueRange {
				r := &sheets.ValueRange{}
				r.HTTPStatusCode = 404
				return r
			}(),
			mockErr:     nil,
			expectCode:  ErrEmptySheetDataCode,
			containDiag: "HTTP status 404",
		},
		{
			name: "Response with 2 or fewer rows returns ErrEmptySheetData with no relationship data diagnostic",
			mockResp: func() *sheets.ValueRange {
				r := &sheets.ValueRange{
					Values: [][]interface{}{
						{"header1"},
						{"header2"},
					},
				}
				r.HTTPStatusCode = 200
				return r
			}(),
			mockErr:     nil,
			expectCode:  ErrEmptySheetDataCode,
			containDiag: "no relationship data found in sheet",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origFetch := fetchSheetValues
			defer func() { fetchSheetValues = origFetch }()

			fetchSheetValues = func(id, cred string) (*sheets.ValueRange, error) {
				return tt.mockResp, tt.mockErr
			}

			relationshipGenerateFlag = cmdRelationshipGenerateFlag{
				SpreadsheetID:   "test-id",
				SpreadsheetCred: "test-cred",
			}
			defer func() { relationshipGenerateFlag = cmdRelationshipGenerateFlag{} }()

			err := generateCmd.RunE(generateCmd, []string{})
			assert.Error(t, err)
			assert.Equal(t, tt.expectCode, meshkiterrors.GetCode(err))
			assert.Contains(t, err.Error(), tt.containDiag)
		})
	}
}

func TestProcessSheetData_MixedTypesAndEmpty(t *testing.T) {
	prevLog := utils.Log
	t.Cleanup(func() { utils.Log = prevLog })
	utils.SetupMeshkitLoggerTesting(t, false)

	tmpDir := t.TempDir()
	outputPath := filepath.Join(tmpDir, "test_output.json")

	t.Run("Mixed cell types (float, int, bool, nil) do not panic and generate valid JSON", func(t *testing.T) {
		sheet := &sheets.ValueRange{
			Values: [][]interface{}{
				{"header1"},
				{"header2"},
				{
					"modelA",
					float64(1.0), // version as float64 from Google Sheets
					"edge",
					"network",
					"Mount",
					"metadata description",
					"https://docs.meshery.io",
					nil,  // nil style
					true, // boolean evalPolicy
					"denyFrom",
					"denyTo",
					"allowFrom",
					"allowTo",
					int(123), // int definition
					false,    // bool visualization
				},
			},
		}

		err := processSheetData(sheet, outputPath)
		assert.NoError(t, err)

		content, err := os.ReadFile(outputPath)
		assert.NoError(t, err)

		var parsed []CustomValueRange
		err = json.Unmarshal(content, &parsed)
		assert.NoError(t, err)
		assert.Len(t, parsed, 1)
		assert.Equal(t, "modelA", parsed[0].Model)
		assert.Equal(t, "1", parsed[0].Version)
		assert.Equal(t, "edge", parsed[0].Kind)
		assert.Equal(t, "", parsed[0].MetadataStyles)
		assert.Equal(t, "true", parsed[0].EvalPolicy)
		assert.Equal(t, "123", parsed[0].CompleteDefinition)
		assert.Equal(t, "false", parsed[0].VisualizationExample)
	})

	t.Run("Sheet with only invalid/short rows returns ErrEmptySheetData", func(t *testing.T) {
		sheet := &sheets.ValueRange{
			Values: [][]interface{}{
				{"header1"},
				{"header2"},
				{"modelA", "v1"}, // fewer than 15 columns
				{"", "v2"},       // empty model
			},
		}

		err := processSheetData(sheet, outputPath)
		assert.Error(t, err)
		assert.Equal(t, ErrEmptySheetDataCode, meshkiterrors.GetCode(err))
		assert.Contains(t, err.Error(), "no valid relationship rows found in sheet")
	})
}

func TestRelationshipsErrors_NilErrorPanicGuards(t *testing.T) {
	t.Run("ErrEmptySheetData with nil error does not panic", func(t *testing.T) {
		assert.NotPanics(t, func() {
			err := ErrEmptySheetData(nil)
			assert.Error(t, err)
			assert.Equal(t, ErrEmptySheetDataCode, meshkiterrors.GetCode(err))
		})
	})

	t.Run("ErrEmptyCSVData with nil error does not panic", func(t *testing.T) {
		assert.NotPanics(t, func() {
			err := ErrEmptyCSVData(nil)
			assert.Error(t, err)
			assert.Equal(t, ErrEmptyCSVDataCode, meshkiterrors.GetCode(err))
		})
	})
}

func TestProcessSheetDataSafety(t *testing.T) {
	origLog := utils.Log
	utils.SetupMeshkitLoggerTesting(t, false)
	t.Cleanup(func() {
		utils.Log = origLog
	})

	outputPath := filepath.Join(t.TempDir(), "relationships.json")

	t.Run("nil ValueRange returns ErrEmptySheetData without panicking", func(t *testing.T) {
		err := processSheetData(nil, outputPath)
		assert.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrEmptySheetData(fmt.Errorf("no relationship data found in sheet")))
	})

	t.Run("sheet with fewer than 3 rows returns ErrEmptySheetData without panicking", func(t *testing.T) {
		err := processSheetData(&sheets.ValueRange{Values: [][]interface{}{{"header1"}}}, outputPath)
		assert.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrEmptySheetData(fmt.Errorf("no relationship data found in sheet")))
	})

	t.Run("non-string and nil cells do not panic", func(t *testing.T) {
		resp := &sheets.ValueRange{
			Values: [][]interface{}{
				{"header1"},
				{"header2"},
				// Row with nil first cell should be skipped safely
				{nil, "v1", "Pod", "edge", "mount", "desc", "docs", "styles", "eval", "", "", "", "", "", ""},
				// Row with numeric/boolean/nil cells should convert safely without exponent notation
				{"k8s", float64(1234567), "Pod", "edge", "mount", nil, "docs", true, "eval", "", "", "", "", "", ""},
			},
		}

		err := processSheetData(resp, outputPath)
		assert.NoError(t, err)

		raw, err := os.ReadFile(outputPath)
		assert.NoError(t, err)

		var parsed []CustomValueRange
		assert.NoError(t, json.Unmarshal(raw, &parsed))
		assert.Len(t, parsed, 1)
		assert.Equal(t, "k8s", parsed[0].Model)
		assert.Equal(t, "1234567", parsed[0].Version)
		assert.Equal(t, "", parsed[0].MetadataDescription)
		assert.Equal(t, "true", parsed[0].MetadataStyles)
	})

	t.Run("sheet where all data rows are filtered out returns ErrEmptySheetData", func(t *testing.T) {
		filteredOutputPath := filepath.Join(t.TempDir(), "filtered-relationships.json")
		resp := &sheets.ValueRange{
			Values: [][]interface{}{
				{"header1"},
				{"header2"},
				{"k8s", "v1"},
				{nil, "v1", "Pod", "edge", "mount", "desc", "docs", "styles", "eval", "", "", "", "", "", ""},
				{"", "v1", "Pod", "edge", "mount", "desc", "docs", "styles", "eval", "", "", "", "", "", ""},
			},
		}

		err := processSheetData(resp, filteredOutputPath)
		assert.Error(t, err)
		utils.AssertMeshkitErrorsEqual(t, err, ErrEmptySheetData(fmt.Errorf("no valid relationship rows found in sheet")))
		_, statErr := os.Stat(filteredOutputPath)
		assert.True(t, os.IsNotExist(statErr))
	})
}
