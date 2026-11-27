package relationships

import (
	"encoding/csv"
	"fmt"
	"os"
	"strconv"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkit "github.com/meshery/meshkit/utils"
	"github.com/spf13/cobra"
	"google.golang.org/api/sheets/v4"
)

type cmdRelationshipGenerateFlag struct {
	SpreadsheetID   string `json:"spreadsheet-id" validate:"omitempty"`
	SpreadsheetCred string `json:"spreadsheet-cred" validate:"omitempty"`
	File            string `json:"file" validate:"omitempty,filepath"`
	Output          string `json:"output" validate:"omitempty"`
}

// minRelationshipCSVColumns defines the minimum number of columns required in a CSV row
// to be considered a valid relationship entry.
// Refer to the Meshery relationship CSV template:
// https://github.com/meshery/meshery/blob/master/mesheryctl/templates/template-csvs/Relationships.csv
const minRelationshipCSVColumns = 15

var relationshipGenerateFlag cmdRelationshipGenerateFlag

var fetchSheetValues = func(id, cred string) (*sheets.ValueRange, error) {
	srv, err := meshkit.NewSheetSRV(cred)
	if err != nil {
		return nil, err
	}
	return srv.Spreadsheets.Values.Get(id, "Relationships").Do()
}

var relationshipsOutputPath = "../docs/data/RelationshipsData.json"

type CustomValueRange struct {
	Model                string `json:"Model"`
	Version              string `json:"Version"`
	Kind                 string `json:"kind"`
	Type                 string `json:"type"`
	SubType              string `json:"subType"`
	MetadataDescription  string `json:"metadataDescription"`
	Docs                 string `json:"docs"`
	MetadataStyles       string `json:"metadataStyles"`
	EvalPolicy           string `json:"evalPolicy"`
	SelectorsDenyFrom    string `json:"selectorsDenyFrom"`
	SelectorsDenyTo      string `json:"selectorsDenyTo"`
	SelectorsAllowFrom   string `json:"selectorsAllowFrom"`
	SelectorsAllowTo     string `json:"selectorsAllowTo"`
	CompleteDefinition   string `json:"CompleteDefinition"`
	VisualizationExample string `json:"VisualizationExample"`
}

var generateCmd = &cobra.Command{
	Use:   "generate",
	Short: "Generate relationships documents",
	Long: `Generate relationships documents from a CSV file or Google Spreadsheet.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/relationship/generate`,
	Example: `
// Generate relationships documents from a CSV file
mesheryctl relationship generate --file <path-to-relationships.csv>

// Generate relationships documents with a custom output path
mesheryctl relationship generate --file <path-to-relationships.csv> --output <path-to-output.json>

// Generate relationships documents from a Google Spreadsheet
mesheryctl relationship generate --spreadsheet-id [Spreadsheet ID] --spreadsheet-cred $CRED
`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		return mesheryctlflags.ValidateCmdFlags(cmd, &relationshipGenerateFlag)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		outputPath := relationshipGenerateFlag.Output
		if outputPath == "" {
			outputPath = relationshipsOutputPath
		}

		if relationshipGenerateFlag.File != "" {
			data, err := generateRelationshipsFromCSV(relationshipGenerateFlag.File)
			if err != nil {
				return err
			}
			return saveRelationshipsJSON(data, outputPath)
		}

		resp, err := fetchSheetValues(relationshipGenerateFlag.SpreadsheetID, relationshipGenerateFlag.SpreadsheetCred)
		if err != nil {
			return err
		}

		if resp == nil {
			return ErrEmptySheetData(fmt.Errorf("request to Google Spreadsheet returned empty response"))
		}

		if resp.HTTPStatusCode != 200 {
			return ErrEmptySheetData(fmt.Errorf("request to Google Spreadsheet returned HTTP status %d", resp.HTTPStatusCode))
		}

		if len(resp.Values) <= 2 {
			return ErrEmptySheetData(fmt.Errorf("no relationship data found in sheet"))
		}

		return processSheetData(resp, outputPath)
	},
}

func init() {
	generateCmd.Flags().StringVarP(&relationshipGenerateFlag.File, "file", "f", "", "path to the relationships CSV file")
	generateCmd.Flags().StringVar(&relationshipGenerateFlag.SpreadsheetID, "spreadsheet-id", "", "spreadsheet ID for the integration spreadsheet")
	generateCmd.Flags().StringVar(&relationshipGenerateFlag.SpreadsheetCred, "spreadsheet-cred", "", "base64 encoded credential to download the spreadsheet")
	generateCmd.Flags().StringVarP(&relationshipGenerateFlag.Output, "output", "o", "", "path to the output JSON file")

	generateCmd.MarkFlagsOneRequired("spreadsheet-id", "file")
	generateCmd.MarkFlagsMutuallyExclusive("spreadsheet-id", "file")
	generateCmd.MarkFlagsRequiredTogether("spreadsheet-id", "spreadsheet-cred")
}

func generateRelationshipsFromCSV(filePath string) ([]CustomValueRange, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, utils.ErrFileRead(err)
	}
	defer func() {
		_ = f.Close()
	}()

	reader := csv.NewReader(f)
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		return nil, utils.ErrFileRead(err)
	}

	// First two rows are headers, data starts at row 3
	if len(records) <= 2 {
		return nil, ErrEmptyCSVData(fmt.Errorf("no relationship data found in CSV file: %s. CSV must contain two header rows followed by at least one data row with a minimum of 15 columns", filePath))
	}

	var customResp []CustomValueRange
	for _, row := range records[2:] {
		if len(row) >= minRelationshipCSVColumns && row[0] != "" {
			customResp = append(customResp, CustomValueRange{
				Model:                row[0],
				Version:              row[1],
				Kind:                 row[2],
				Type:                 row[3],
				SubType:              row[4],
				MetadataDescription:  row[5],
				Docs:                 row[6],
				MetadataStyles:       row[7],
				EvalPolicy:           row[8],
				SelectorsDenyFrom:    row[9],
				SelectorsDenyTo:      row[10],
				SelectorsAllowFrom:   row[11],
				SelectorsAllowTo:     row[12],
				CompleteDefinition:   row[13],
				VisualizationExample: row[14],
			})
		}
	}

	if len(customResp) == 0 {
		return nil, ErrEmptyCSVData(fmt.Errorf("no valid relationship rows found in CSV file: %s", filePath))
	}

	return customResp, nil
}

func cellToString(val interface{}) string {
	if val == nil {
		return ""
	}
	switch v := val.(type) {
	case string:
		return v
	case fmt.Stringer:
		return v.String()
	default:
		return fmt.Sprintf("%v", v)
	}
}

func processSheetData(resp *sheets.ValueRange, jsonFilePath string) error {
	if resp == nil || len(resp.Values) <= 2 {
		return ErrEmptySheetData(fmt.Errorf("no relationship data found in sheet"))
	}

	var customResp []CustomValueRange

	for _, row := range resp.Values[2:] {
<<<<<<< HEAD
		if len(row) >= minRelationshipCSVColumns && cellToString(row[0]) != "" {
			customResp = append(customResp, CustomValueRange{
				Model:                cellToString(row[0]),
				Version:              cellToString(row[1]),
				Kind:                 cellToString(row[2]),
				Type:                 cellToString(row[3]),
				SubType:              cellToString(row[4]),
				MetadataDescription:  cellToString(row[5]),
				Docs:                 cellToString(row[6]),
				MetadataStyles:       cellToString(row[7]),
				EvalPolicy:           cellToString(row[8]),
				SelectorsDenyFrom:    cellToString(row[9]),
				SelectorsDenyTo:      cellToString(row[10]),
				SelectorsAllowFrom:   cellToString(row[11]),
				SelectorsAllowTo:     cellToString(row[12]),
				CompleteDefinition:   cellToString(row[13]),
				VisualizationExample: cellToString(row[14]),
=======
		if len(row) >= minRelationshipCSVColumns && sheetCellString(row[0]) != "" {
			customResp = append(customResp, CustomValueRange{
				Model:                sheetCellString(row[0]),
				Version:              sheetCellString(row[1]),
				Kind:                 sheetCellString(row[2]),
				Type:                 sheetCellString(row[3]),
				SubType:              sheetCellString(row[4]),
				MetadataDescription:  sheetCellString(row[5]),
				Docs:                 sheetCellString(row[6]),
				MetadataStyles:       sheetCellString(row[7]),
				EvalPolicy:           sheetCellString(row[8]),
				SelectorsDenyFrom:    sheetCellString(row[9]),
				SelectorsDenyTo:      sheetCellString(row[10]),
				SelectorsAllowFrom:   sheetCellString(row[11]),
				SelectorsAllowTo:     sheetCellString(row[12]),
				CompleteDefinition:   sheetCellString(row[13]),
				VisualizationExample: sheetCellString(row[14]),
>>>>>>> 3eebda651b6 ([mesheryctl] Prevent nil config panic in version PreRunE and sheet panics in processSheetData)
			})
		}
	}

	if len(customResp) == 0 {
		return ErrEmptySheetData(fmt.Errorf("no valid relationship rows found in sheet"))
	}

	return saveRelationshipsJSON(customResp, jsonFilePath)
}

func sheetCellString(cell interface{}) string {
	if cell == nil {
		return ""
	}
	switch v := cell.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(cell)
	}
}

func saveRelationshipsJSON(data []CustomValueRange, jsonFilePath string) error {
	formatter, ok := display.NewJSONOutputFormatter(data).(*display.JSONOutputFormatter[[]CustomValueRange])
	if !ok || formatter == nil {
		return fmt.Errorf("failed to create JSON output formatter for relationships")
	}
	saver := display.NewJSONOutputFormatterSaver(*formatter)
	return saver.
		WithFilePath(jsonFilePath).
		Save()
}
