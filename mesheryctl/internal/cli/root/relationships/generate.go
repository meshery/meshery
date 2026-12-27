package relationships

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
// when falling back to positional parsing (no recognizable relationship header row).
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

// defaultRelationshipsOutputPath returns the path used when --output is not
// given. It supports running from the repository root and from a directory next
// to docs/, such as mesheryctl/.
func defaultRelationshipsOutputPath() string {
	rootPath := filepath.Join("docs", "data", "RelationshipsData.json")
	if info, err := os.Stat(filepath.Dir(rootPath)); err == nil && info.IsDir() {
		return rootPath
	}
	return relationshipsOutputPath
}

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
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			errMsg := "Usage: mesheryctl relationship generate [flags]\nRun 'mesheryctl relationship generate --help' to see detailed help message"
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", errMsg))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		return mesheryctlflags.ValidateCmdFlags(cmd, &relationshipGenerateFlag)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		outputPath := relationshipGenerateFlag.Output
		if outputPath == "" {
			outputPath = defaultRelationshipsOutputPath()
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
	generateCmd.Flags().StringVarP(&relationshipGenerateFlag.Output, "output", "o", "", "path to the output JSON file (default: docs/data/RelationshipsData.json in the repository root)")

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

	customResp := parseCustomValueRanges(records)

	if len(customResp) == 0 {
		return nil, ErrEmptyCSVData(fmt.Errorf("no valid relationship rows found in CSV file: %s", filePath))
	}

	return customResp, nil
}

func parseCustomValueRanges(records [][]string) []CustomValueRange {
	if len(records) <= 2 {
		return nil
	}

	// Resolve by header name when row 1 is a recognizable relationship header row
	// so CSVs with extra columns (such as schemaVersion, allow.from.kind, selector,
	// filename) map accurately without shifting fixed positional indices.
	colIndex := buildRelationshipGeneratorColIndex(records[1])

	var customResp []CustomValueRange
	if len(colIndex) > 0 {
		getCell := func(row []string, keys ...string) string {
			for _, key := range keys {
				if idx, ok := colIndex[key]; ok && idx < len(row) {
					return row[idx]
				}
			}
			return ""
		}
		for _, row := range records[2:] {
			model := getCell(row, "model")
			if strings.TrimSpace(model) == "" {
				continue
			}
			customResp = append(customResp, CustomValueRange{
				Model:                model,
				Version:              getCell(row, "version"),
				Kind:                 getCell(row, "kind"),
				Type:                 getCell(row, "type"),
				SubType:              getCell(row, "subtype"),
				MetadataDescription:  getCell(row, "metadata.description", "metadatadescription"),
				Docs:                 getCell(row, "docs"),
				MetadataStyles:       getCell(row, "metadata.styles", "metadatastyles"),
				EvalPolicy:           getCell(row, "evalpolicy"),
				SelectorsDenyFrom:    getCell(row, "selectors.deny.from"),
				SelectorsDenyTo:      getCell(row, "selectors.deny.to"),
				SelectorsAllowFrom:   getCell(row, "selectors.allow.from"),
				SelectorsAllowTo:     getCell(row, "selectors.allow.to"),
				CompleteDefinition:   getCell(row, "complete definition", "completedefinition"),
				VisualizationExample: getCell(row, "visualization example", "visualizationexample"),
			})
		}
		return customResp
	}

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
	return customResp
}

func buildRelationshipGeneratorColIndex(headerRow []string) map[string]int {
	hasModel := false
	hasSecondary := false
	colIndex := make(map[string]int, len(headerRow))
	for i, cell := range headerRow {
		norm := strings.ToLower(strings.TrimSpace(cell))
		if norm == "" {
			continue
		}
		if _, exists := colIndex[norm]; !exists {
			colIndex[norm] = i
		}
		switch norm {
		case "model":
			hasModel = true
		case "version", "kind", "type", "subtype", "metadata.description", "complete definition", "completedefinition":
			hasSecondary = true
		}
	}
	if !hasModel || !hasSecondary {
		return nil
	}
	return colIndex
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
	rows := make([][]string, len(resp.Values))
	for i, rawRow := range resp.Values {
		strRow := make([]string, len(rawRow))
		for j, cell := range rawRow {
			strRow[j] = cellToString(cell)
		}
		// The Sheets API leaves out trailing empty cells, so a row with an empty
		// VisualizationExample arrives one cell short in positional mode.
		if i >= 2 && len(strRow) == minRelationshipCSVColumns-1 {
			strRow = append(strRow, "")
		}
		rows[i] = strRow
	}

	customResp := parseCustomValueRanges(rows)

	if len(customResp) == 0 {
		return ErrEmptySheetData(fmt.Errorf("no valid relationship rows found in sheet"))
	}

	return saveRelationshipsJSON(customResp, jsonFilePath)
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
