package relationships

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
			Name:          "rejects positional arguments before processing the CSV",
			Args:          []string{"generate", "extra", "--file", "relationships.csv"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("too many arguments specified\n\nUsage: mesheryctl relationship generate [flags]\nRun 'mesheryctl relationship generate --help' to see detailed help message")),
		},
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

func TestGenerateDefaultOutputPath(t *testing.T) {
	header := strings.Repeat("column,", 14) + "column\n"
	csvData := header + header + "aws" + strings.Repeat(",value", 14) + "\n"

	for _, dir := range []string{".", "mesheryctl"} {
		t.Run("run from "+dir, func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(root, "docs", "data"), 0o755))
			require.NoError(t, os.MkdirAll(filepath.Join(root, "mesheryctl"), 0o755))
			csvPath := filepath.Join(root, "relationships.csv")
			require.NoError(t, os.WriteFile(csvPath, []byte(csvData), 0o600))

			t.Chdir(filepath.Join(root, dir))
			utils.SetupMeshkitLoggerTesting(t, false)
			utils.ResetCommandFlags(RelationshipCmd, t)
			defer utils.ResetCommandFlags(RelationshipCmd, t)
			mesheryctlflags.InitValidators(RelationshipCmd)
			RelationshipCmd.SetArgs([]string{"generate", "--file", csvPath})
			require.NoError(t, RelationshipCmd.Execute())

			data, err := os.ReadFile(filepath.Join(root, "docs", "data", "RelationshipsData.json"))
			require.NoError(t, err)
			assert.Contains(t, string(data), `"aws"`)
		})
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

	t.Run("Row with an empty last column is kept", func(t *testing.T) {
		sheet := &sheets.ValueRange{
			Values: [][]interface{}{
				{"header1"},
				{"header2"},
				{"modelA", "v1", "edge", "binding", "mount", "desc", "docs", "", "", "", "", "from", "to", "definitionA"},
				{"modelB", "v1", "edge", "binding", "mount", "desc", "docs", "", "", "", "", "from", "to", "definitionB", "example"},
			},
		}

		outputPath := filepath.Join(t.TempDir(), "relationships.json")
		assert.NoError(t, processSheetData(sheet, outputPath))

		data, err := os.ReadFile(outputPath)
		assert.NoError(t, err)
		var parsed []CustomValueRange
		assert.NoError(t, json.Unmarshal(data, &parsed))
		if assert.Len(t, parsed, 2) {
			assert.Equal(t, "modelA", parsed[0].Model)
			assert.Equal(t, "definitionA", parsed[0].CompleteDefinition)
			assert.Empty(t, parsed[0].VisualizationExample)
			assert.Equal(t, "example", parsed[1].VisualizationExample)
		}
	})

	header := []interface{}{
		"Model", "Version", "kind", "type", "metadata.description", "docs", "metadata.styles", "evalPolicy",
		"selectors.deny.from", "selectors.deny.to", "selectors.allow.from", "selectors.allow.to",
		"Complete Definition", "Visualization Example", "subType",
	}
	short := []interface{}{"short", "v1", "edge", "binding", 13: "example"}
	empty := []interface{}{"complete", "v1", "edge", "binding", 13: "example", ""}
	for _, tc := range []struct {
		name string
		rows [][]interface{}
	}{
		{"header after notes", [][]interface{}{{"Notes"}, header, short, empty}},
		{"header on row zero", [][]interface{}{header, empty, short}},
	} {
		t.Run(tc.name+" skips missing subType but keeps an empty cell", func(t *testing.T) {
			outputPath := filepath.Join(t.TempDir(), "relationships.json")
			require.NoError(t, processSheetData(&sheets.ValueRange{Values: tc.rows}, outputPath))

			data, err := os.ReadFile(outputPath)
			require.NoError(t, err)
			var parsed []CustomValueRange
			require.NoError(t, json.Unmarshal(data, &parsed))
			require.Len(t, parsed, 1)
			assert.Equal(t, "complete", parsed[0].Model)
			assert.Empty(t, parsed[0].SubType)
		})
	}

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

func TestGenerateRelationshipsFromCSV_ResolvesExtraColumnsByHeaderName(t *testing.T) {
	csvPath := filepath.Join(t.TempDir(), "exported-relationships.csv")
	csvContent := strings.Join([]string{
		"Meshery Relationship Definitions,Notes,,,,,,,,,,,,,,,,,,,,",
		"Model,Version,kind,type,subType,schemaVersion,allow.from.kind,allow.to.kind,metadata.description,docs,metadata.styles,evalPolicy,selectors.deny.from,selectors.deny.to,selectors.allow.from,selectors.allow.to,selector,filename,Complete Definition,metadata.isAnnotation,status,PublishToRegistry",
		`kubernetes,v1.31.0,edge,binding,mount,relationships.meshery.io/v1beta2,Pod,PersistentVolumeClaim,Pod mounts PVC,,"{""lineColor"":""#00D3A9""}",mount_eval,,,podAllow,pvcAllow,selectorsJSON,edge-binding-mount-pvc.json,fullDefJSON,false,enabled,true`,
	}, "\n") + "\n"
	require.NoError(t, os.WriteFile(csvPath, []byte(csvContent), 0o600))

	got, err := generateRelationshipsFromCSV(csvPath)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "kubernetes", got[0].Model)
	assert.Equal(t, "v1.31.0", got[0].Version)
	assert.Equal(t, "Pod mounts PVC", got[0].MetadataDescription)
	assert.Equal(t, `{"lineColor":"#00D3A9"}`, got[0].MetadataStyles)
	assert.Equal(t, "mount_eval", got[0].EvalPolicy)
	assert.Equal(t, "podAllow", got[0].SelectorsAllowFrom)
	assert.Equal(t, "pvcAllow", got[0].SelectorsAllowTo)
	assert.Equal(t, "fullDefJSON", got[0].CompleteDefinition)
}

func TestGenerateRelationshipsFromCSV_StripsUTF8BOM(t *testing.T) {
	csvContent := "\ufeff" + strings.Join([]string{
		"Model,Version,kind,type,subType,metadata.description,docs,metadata.styles,evalPolicy,selectors.deny.from,selectors.deny.to,selectors.allow.from,selectors.allow.to,Complete Definition,Visualization Example",
		"kubernetes,v1.31.0,edge,binding,mount,Pod mounts PVC,,{},mount_eval,,,fromSel,toSel,defJSON,vizExample",
	}, "\n") + "\n"

	csvPath := filepath.Join(t.TempDir(), "bom.csv")
	require.NoError(t, os.WriteFile(csvPath, []byte(csvContent), 0o600))

	got, err := generateRelationshipsFromCSV(csvPath)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "kubernetes", got[0].Model)
	assert.Equal(t, "v1.31.0", got[0].Version)
	assert.Equal(t, "Pod mounts PVC", got[0].MetadataDescription)
	assert.Equal(t, "defJSON", got[0].CompleteDefinition)
}

func TestGenerateRelationshipsFromCSV_ShortAndBOMOnlyFilesKeepEmptyDataError(t *testing.T) {
	cases := []struct {
		name    string
		content string
	}{
		{name: "empty file", content: ""},
		{name: "1-byte file", content: "x"},
		{name: "2-byte file", content: "xy"},
		{name: "BOM-only file", content: "\ufeff"},
		{name: "BOM plus 1 byte", content: "\ufeffx"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			csvPath := filepath.Join(t.TempDir(), "short.csv")
			require.NoError(t, os.WriteFile(csvPath, []byte(tc.content), 0o600))

			got, err := generateRelationshipsFromCSV(csvPath)
			require.Error(t, err)
			assert.Nil(t, got)
			assert.Equal(t, ErrEmptyCSVDataCode, meshkiterrors.GetCode(err))
		})
	}
}

func TestGenerateRelationshipsFromCSV_Row0Header(t *testing.T) {
	t.Run("two-line CSV with header on row 0", func(t *testing.T) {
		csvPath := filepath.Join(t.TempDir(), "row0.csv")
		csvContent := strings.Join([]string{
			"Model,Version,kind,type,subType,metadata.description,docs,metadata.styles,evalPolicy,selectors.deny.from,selectors.deny.to,selectors.allow.from,selectors.allow.to,Complete Definition,Visualization Example",
			"kubernetes,v1.31.0,edge,binding,mount,Pod mounts PVC,,{},mount_eval,,,fromSel,toSel,defJSON,vizExample",
		}, "\n") + "\n"
		require.NoError(t, os.WriteFile(csvPath, []byte(csvContent), 0o600))

		got, err := generateRelationshipsFromCSV(csvPath)
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "kubernetes", got[0].Model)
		assert.Equal(t, "v1.31.0", got[0].Version)
		assert.Equal(t, "Pod mounts PVC", got[0].MetadataDescription)
		assert.Equal(t, "mount_eval", got[0].EvalPolicy)
		assert.Equal(t, "defJSON", got[0].CompleteDefinition)
		assert.Equal(t, "vizExample", got[0].VisualizationExample)
	})

	t.Run("row 0 header wins over header-like row 1 data", func(t *testing.T) {
		csvPath := filepath.Join(t.TempDir(), "row0-header-like-data.csv")
		csvContent := strings.Join([]string{
			"Model,Version,kind,type,subType,metadata.description,docs,metadata.styles,evalPolicy,selectors.deny.from,selectors.deny.to,selectors.allow.from,selectors.allow.to,Complete Definition,Visualization Example",
			"model,version,edge,binding,mount,first row desc,,{},eval1,,,f1,t1,def1,viz1",
			"istio,v1.22.0,edge,network,firewall,second row desc,,{},eval2,,,f2,t2,def2,viz2",
		}, "\n") + "\n"
		require.NoError(t, os.WriteFile(csvPath, []byte(csvContent), 0o600))

		got, err := generateRelationshipsFromCSV(csvPath)
		require.NoError(t, err)
		require.Len(t, got, 2)
		assert.Equal(t, "model", got[0].Model)
		assert.Equal(t, "version", got[0].Version)
		assert.Equal(t, "first row desc", got[0].MetadataDescription)
		assert.Equal(t, "istio", got[1].Model)
		assert.Equal(t, "v1.22.0", got[1].Version)
	})

	t.Run("sheet with header on row 0 and single data row", func(t *testing.T) {
		origFetch := fetchSheetValues
		defer func() { fetchSheetValues = origFetch }()

		outputPath := filepath.Join(t.TempDir(), "sheet-row0.json")
		fetchSheetValues = func(id, cred string) (*sheets.ValueRange, error) {
			r := &sheets.ValueRange{
				Values: [][]interface{}{
					{"Model", "Version", "kind", "type", "subType", "metadata.description"},
					{"kubernetes", "v1.31.0", "edge", "binding", "mount", "row0 sheet desc"},
				},
			}
			r.HTTPStatusCode = 200
			return r, nil
		}

		origFlags := relationshipGenerateFlag
		defer func() { relationshipGenerateFlag = origFlags }()
		relationshipGenerateFlag = cmdRelationshipGenerateFlag{
			SpreadsheetID:   "test-id",
			SpreadsheetCred: "test-cred",
			Output:          outputPath,
		}

		require.NoError(t, generateCmd.RunE(generateCmd, []string{}))
		data, err := os.ReadFile(outputPath)
		require.NoError(t, err)
		var parsed []CustomValueRange
		require.NoError(t, json.Unmarshal(data, &parsed))
		require.Len(t, parsed, 1)
		assert.Equal(t, "kubernetes", parsed[0].Model)
		assert.Equal(t, "v1.31.0", parsed[0].Version)
		assert.Equal(t, "row0 sheet desc", parsed[0].MetadataDescription)
	})
}

func TestParseCustomValueRanges_HeaderModeSkipsIncompleteRows(t *testing.T) {
	records := [][]string{
		{"Meshery Relationship Definitions"},
		{"Model", "Version", "kind", "type", "subType", "metadata.description"},
		{"kubernetes", "v1.31.0", "edge", "binding", "mount"},
		{"kubernetes", "v1.31.0", "edge"},
		{"kubernetes", "v1.31.0", "hierarchical", "", "inventory", "empty type cell"},
	}

	got := parseCustomValueRanges(records)

	require.Len(t, got, 2)
	assert.Equal(t, "mount", got[0].SubType)
	assert.Equal(t, "inventory", got[1].SubType)
	assert.Empty(t, got[1].Type)
}

func TestGenerateRelationshipsFromRepo(t *testing.T) {
	utils.SetupMeshkitLoggerTesting(t, false)
	modelsDir := t.TempDir()
	oldRel := filepath.Join(modelsDir, "kubernetes", "v1.28.0", "v1.0.0", "relationships", "old.json")
	newRel := filepath.Join(modelsDir, "kubernetes", "v1.31.0", "v1.0.0", "relationships", "mount.json")
	disabledRel := filepath.Join(modelsDir, "kubernetes", "v1.31.0", "v1.0.0", "relationships", "disabled.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(oldRel), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Dir(newRel), 0o755))

	require.NoError(t, os.WriteFile(oldRel, []byte(`{"kind":"edge","type":"binding","subType":"mount","model":{"name":"kubernetes","model":{"version":"v1.28.0"}},"metadata":{"description":"old mount"}}`), 0o600))
	require.NoError(t, os.WriteFile(newRel, []byte(`{
		"kind":"edge",
		"type":"binding",
		"subType":"mount",
		"status":"approved",
		"evaluationQuery":"edge_mount_policy",
		"model":{"name":"kubernetes","model":{"version":"v1.31.0"}},
		"metadata":{"description":"latest mount","styles":{"primaryColor":"#00B39F"}},
		"selectors":[{"allow":{"from":[{"kind":"Pod"}],"to":[{"kind":"PersistentVolumeClaim"}]}}]
	}`), 0o600))
	require.NoError(t, os.WriteFile(disabledRel, []byte(`{"kind":"edge","type":"binding","subType":"network","status":"disabled","model":{"name":"kubernetes","model":{"version":"v1.31.0"}},"metadata":{"description":"disabled rel"}}`), 0o600))

	outFile := filepath.Join(t.TempDir(), "RelationshipsData.json")

	origFlags := relationshipGenerateFlag
	t.Cleanup(func() {
		utils.ResetCommandFlags(generateCmd, t)
		relationshipGenerateFlag = origFlags
	})

	mesheryctlflags.InitValidators(RelationshipCmd)
	RelationshipCmd.SetArgs([]string{"generate", "--models-dir", modelsDir, "--output", outFile})
	require.NoError(t, RelationshipCmd.Execute())

	raw, err := os.ReadFile(outFile)
	require.NoError(t, err)

	var parsed []CustomValueRange
	require.NoError(t, json.Unmarshal(raw, &parsed))
	require.Len(t, parsed, 1, "only newest version per model should be emitted")
	assert.Equal(t, "kubernetes", parsed[0].Model)
	assert.Equal(t, "v1.31.0", parsed[0].Version)
	assert.Equal(t, "edge", parsed[0].Kind)
	assert.Equal(t, "binding", parsed[0].Type)
	assert.Equal(t, "mount", parsed[0].SubType)
	assert.Equal(t, "latest mount", parsed[0].MetadataDescription)
	assert.Equal(t, "edge_mount_policy", parsed[0].EvalPolicy)
	assert.Equal(t, `{"primaryColor":"#00B39F"}`, parsed[0].MetadataStyles)
	assert.Equal(t, `[{"kind":"Pod"}]`, parsed[0].SelectorsAllowFrom)
	assert.Equal(t, `[{"kind":"PersistentVolumeClaim"}]`, parsed[0].SelectorsAllowTo)
	assert.NotEmpty(t, parsed[0].CompleteDefinition)
}

func TestGenerateRelationshipsFromRepo_EmptyDirReturnsError(t *testing.T) {
	_, err := generateRelationshipsFromRepo(t.TempDir())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no valid relationship definitions found")
}
