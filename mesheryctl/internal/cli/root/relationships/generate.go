package relationships

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	relpkg "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/relationships"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkit "github.com/meshery/meshkit/utils"
	"github.com/spf13/cobra"
	"google.golang.org/api/sheets/v4"
)

type cmdRelationshipGenerateFlag struct {
	SpreadsheetID   string `json:"spreadsheet-id" validate:"omitempty"`
	SpreadsheetCred string `json:"spreadsheet-cred" validate:"omitempty"`
	File            string `json:"file" validate:"omitempty,filepath"`
	ModelsDir       string `json:"models-dir" validate:"omitempty"`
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
	Long: `Generate relationships documents from the repository models directory, a CSV file, or a Google Spreadsheet.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/relationship/generate`,
	Example: `
// Generate relationships documents from the repository models directory
mesheryctl relationship generate --models-dir ./models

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

		if relationshipGenerateFlag.ModelsDir != "" {
			data, err := generateRelationshipsFromRepo(relationshipGenerateFlag.ModelsDir)
			if err != nil {
				return err
			}
			return saveRelationshipsJSON(data, outputPath)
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

		if len(resp.Values) <= 1 || (len(resp.Values) == 2 && len(buildRelationshipGeneratorColIndex(interfaceRowToStrings(resp.Values[0]))) == 0) {
			return ErrEmptySheetData(fmt.Errorf("no relationship data found in sheet"))
		}

		return processSheetData(resp, outputPath)
	},
}

func init() {
	generateCmd.Flags().StringVarP(&relationshipGenerateFlag.File, "file", "f", "", "path to the relationships CSV file")
	generateCmd.Flags().StringVarP(&relationshipGenerateFlag.ModelsDir, "models-dir", "d", "", "path to the repository models directory containing relationship definitions")
	generateCmd.Flags().StringVar(&relationshipGenerateFlag.SpreadsheetID, "spreadsheet-id", "", "spreadsheet ID for the integration spreadsheet")
	generateCmd.Flags().StringVar(&relationshipGenerateFlag.SpreadsheetCred, "spreadsheet-cred", "", "base64 encoded credential to download the spreadsheet")
	generateCmd.Flags().StringVarP(&relationshipGenerateFlag.Output, "output", "o", "", "path to the output JSON file (default: docs/data/RelationshipsData.json in the repository root)")

	generateCmd.MarkFlagsOneRequired("spreadsheet-id", "file", "models-dir")
	generateCmd.MarkFlagsMutuallyExclusive("spreadsheet-id", "file", "models-dir")
	generateCmd.MarkFlagsRequiredTogether("spreadsheet-id", "spreadsheet-cred")
}

func generateRelationshipsFromRepo(modelsDir string) ([]CustomValueRange, error) {
	records, err := relpkg.LoadLatestCommittedRelationships(modelsDir, "")
	if err != nil {
		return nil, utils.ErrFileRead(err)
	}
	if len(records) == 0 {
		return nil, ErrEmptyCSVData(fmt.Errorf("no valid relationship definitions found in models directory: %s", modelsDir))
	}

	customResp := make([]CustomValueRange, 0, len(records))
	for _, rec := range records {
		if strings.EqualFold(strings.TrimSpace(rec.PublishToRegistry), "false") {
			continue
		}
		customResp = append(customResp, CustomValueRange{
			Model:               rec.Model,
			Version:             rec.Version,
			Kind:                rec.Kind,
			Type:                rec.Type,
			SubType:             rec.SubType,
			MetadataDescription: rec.Description,
			MetadataStyles:      rec.Styles,
			EvalPolicy:          rec.EvalPolicy,
			SelectorsDenyFrom:   rec.SelectorsDenyFrom,
			SelectorsDenyTo:     rec.SelectorsDenyTo,
			SelectorsAllowFrom:  rec.SelectorsAllowFrom,
			SelectorsAllowTo:    rec.SelectorsAllowTo,
			CompleteDefinition:  rec.CompleteDefinition,
		})
	}
	if len(customResp) == 0 {
		return nil, ErrEmptyCSVData(fmt.Errorf("no publishable relationship definitions found in models directory: %s", modelsDir))
	}
	return customResp, nil
}

func generateRelationshipsFromCSV(filePath string) ([]CustomValueRange, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, utils.ErrFileRead(err)
	}
	defer func() {
		_ = f.Close()
	}()

	reader := utils.NewCSVReader(f)
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		return nil, utils.ErrFileRead(err)
	}

	// Allow single-header CSVs starting at row 0; otherwise require two header rows.
	headerIdx, _ := detectRelationshipGeneratorHeader(records)
	if len(records) <= 1 || (headerIdx != 0 && len(records) <= 2) {
		return nil, ErrEmptyCSVData(fmt.Errorf("no relationship data found in CSV file: %s. CSV must contain a header row followed by at least one data row", filePath))
	}

	customResp := parseCustomValueRanges(records)

	if len(customResp) == 0 {
		return nil, ErrEmptyCSVData(fmt.Errorf("no valid relationship rows found in CSV file: %s", filePath))
	}

	return customResp, nil
}

func parseCustomValueRanges(records [][]string) []CustomValueRange {
	// Check row 0 first so an actual header row wins over a header-like data row
	// at row 1; otherwise fall back to row 1 for notes-plus-header tables, and
	// to legacy positional parsing starting at row 2 when no header row exists.
	headerIdx, colIndex := detectRelationshipGeneratorHeader(records)

	var customResp []CustomValueRange
	if len(colIndex) > 0 {
		if len(records) <= headerIdx+1 {
			return nil
		}
		getCell := func(row []string, keys ...string) string {
			for _, key := range keys {
				if idx, ok := colIndex[key]; ok && idx < len(row) {
					return row[idx]
				}
			}
			return ""
		}
		// A row must reach every identity column that the header maps. The
		// Sheets API drops trailing empty cells, so later columns may be missing,
		// but a row that ends before kind, type or subType is incomplete.
		minCols := 0
		for _, key := range []string{"model", "version", "kind", "type", "subtype"} {
			if idx, ok := colIndex[key]; ok && idx+1 > minCols {
				minCols = idx + 1
			}
		}
		for _, row := range records[headerIdx+1:] {
			if len(row) < minCols {
				continue
			}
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
				MetadataDescription:  getCell(row, "metadata.description"),
				Docs:                 getCell(row, "docs"),
				MetadataStyles:       getCell(row, "metadata.styles"),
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

	if len(records) <= 2 {
		return nil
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

func detectRelationshipGeneratorHeader(records [][]string) (int, map[string]int) {
	if len(records) > 0 {
		if colIndex := buildRelationshipGeneratorColIndex(records[0]); len(colIndex) > 0 {
			return 0, colIndex
		}
	}
	if len(records) > 1 {
		if colIndex := buildRelationshipGeneratorColIndex(records[1]); len(colIndex) > 0 {
			return 1, colIndex
		}
	}
	return -1, nil
}

func interfaceRowToStrings(rawRow []interface{}) []string {
	strRow := make([]string, len(rawRow))
	for j, cell := range rawRow {
		strRow[j] = cellToString(cell)
	}
	return strRow
}

func processSheetData(resp *sheets.ValueRange, jsonFilePath string) error {
	rows := make([][]string, len(resp.Values))
	for i, rawRow := range resp.Values {
		rows[i] = interfaceRowToStrings(rawRow)
	}
	if headerIdx, _ := detectRelationshipGeneratorHeader(rows); headerIdx < 0 {
		// The Sheets API leaves out trailing empty cells, so a row with an empty
		// VisualizationExample arrives one cell short in positional mode.
		for i := 2; i < len(rows); i++ {
			if len(rows[i]) == minRelationshipCSVColumns-1 {
				rows[i] = append(rows[i], "")
			}
		}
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
