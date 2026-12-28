// # Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package registry

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	mutils "github.com/meshery/meshkit/utils"
	"github.com/spf13/cobra"
	"google.golang.org/api/sheets/v4"
)

const (
	auditKindModel        = "model"
	auditKindComponent    = "component"
	auditKindRelationship = "relationship"

	auditStatusInSync           = "in-sync"
	auditStatusOutOfSync        = "out-of-sync"
	auditStatusMissingInRepo    = "missing-in-repo"
	auditStatusNotInSpreadsheet = "not-in-spreadsheet"

	auditFormatText = "text"
	auditFormatJSON = "json"

	auditSyncModeGitHubToSpreadsheet = "github-to-spreadsheet"
	auditMissingValue                = "(missing)"
	auditDisplayValueMaxLen          = 160
)

const auditUsageMsg = "Usage: mesheryctl registry audit --spreadsheet-id [spreadsheet-id] --spreadsheet-cred [credential]\n" +
	"       mesheryctl registry audit --directory [csv-directory]\n" +
	"Run 'mesheryctl registry audit --help' to see detailed help message"

// auditFieldDiff describes one field that differs between a repository
// definition and the value derived from the registry spreadsheet.
type auditFieldDiff struct {
	Field string `json:"field"`
	Repo  string `json:"repo"`
	Sheet string `json:"sheet"`
}

// auditEntry is the result of auditing one spreadsheet-backed definition or
// one file changed in a pull request.
type auditEntry struct {
	Kind        string           `json:"kind"`
	Model       string           `json:"model"`
	Version     string           `json:"version,omitempty"`
	Name        string           `json:"name,omitempty"`
	Path        string           `json:"path,omitempty"`
	SheetRow    int              `json:"sheetRow,omitempty"`
	Status      string           `json:"status"`
	Differences []auditFieldDiff `json:"differences,omitempty"`
	Message     string           `json:"message,omitempty"`
}

func (e auditEntry) isDrift() bool {
	return e.Status != "" && e.Status != auditStatusInSync
}

type auditSummary struct {
	Scanned          int `json:"scanned"`
	InSync           int `json:"inSync"`
	OutOfSync        int `json:"outOfSync"`
	MissingInRepo    int `json:"missingInRepo"`
	NotInSpreadsheet int `json:"notInSpreadsheet"`
}

// auditSyncUpdate is one spreadsheet cell that --sync will update from the
// repository value.
type auditSyncUpdate struct {
	Kind    string `json:"kind"`
	Model   string `json:"model"`
	Name    string `json:"name,omitempty"`
	Sheet   string `json:"sheet"`
	Row     int    `json:"row"`
	Column  string `json:"column"`
	Cell    string `json:"cell"`
	Field   string `json:"field"`
	Current string `json:"current"`
	New     string `json:"new"`

	colIndex    int
	columnName  string
	snapshotRow []string
}

// auditSyncSkip records a drift entry that --sync cannot resolve on its own.
type auditSyncSkip struct {
	Kind   string `json:"kind"`
	Model  string `json:"model"`
	Name   string `json:"name,omitempty"`
	Row    int    `json:"row,omitempty"`
	Field  string `json:"field,omitempty"`
	Reason string `json:"reason"`
}

type auditSyncResult struct {
	Mode       string            `json:"mode"`
	Applied    bool              `json:"applied"`
	Updates    []auditSyncUpdate `json:"updates"`
	Skipped    []auditSyncSkip   `json:"skipped,omitempty"`
	Unresolved int               `json:"unresolved"`
}

type auditReport struct {
	Source       string           `json:"source"`
	ModelsDir    string           `json:"modelsDir"`
	ChangedFiles bool             `json:"changedFiles,omitempty"`
	Summary      auditSummary     `json:"summary"`
	Entries      []auditEntry     `json:"entries"`
	Sync         *auditSyncResult `json:"sync,omitempty"`
}

func (r *auditReport) hasDrift() bool {
	if r == nil {
		return false
	}
	for _, e := range r.Entries {
		if e.isDrift() {
			return true
		}
	}
	return false
}

// unresolvedDrift reports whether drift remains after an optional sync.
func (r *auditReport) unresolvedDrift() bool {
	if !r.hasDrift() {
		return false
	}
	if r.Sync == nil || !r.Sync.Applied {
		return true
	}
	return r.Sync.Unresolved > 0
}

// unresolvedCount reports how many drift entries remain after an optional sync.
func (r *auditReport) unresolvedCount() int {
	if r == nil {
		return 0
	}
	if r.Sync != nil && r.Sync.Applied {
		return r.Sync.Unresolved
	}
	count := 0
	for _, entry := range r.Entries {
		if entry.isDrift() {
			count++
		}
	}
	return count
}

type auditOptions struct {
	SpreadsheetID   string
	SpreadsheetCred string
	Directory       string
	Model           string
	Input           string
	Format          string
	ChangedFiles    string
	Sync            bool
}

var auditCmd = &cobra.Command{
	Use:   "audit",
	Short: "Audit registry definitions for drift from the spreadsheet",
	Long: `Compare spreadsheet-backed models, components, and relationships in the
repository with their source definitions in the Meshery Integrations spreadsheet.

The audit normalizes JSON formatting (whitespace and key order) before comparing.
It reports entries that are out of sync, expected definitions missing from the
repository, and repository files that changed without a matching spreadsheet row.

Run with --changed-files in CI to audit only the files changed by a pull request.
Pass --sync to apply a one-way GitHub-to-spreadsheet update for existing rows;
sync never modifies repository files and never creates or deletes spreadsheet rows.
Find more information at: https://docs.meshery.io/reference/mesheryctl/registry/audit`,
	Example: `
// Audit the repository against the Meshery Integrations spreadsheet
mesheryctl registry audit --spreadsheet-id "1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw" --spreadsheet-cred "$CRED"

// Audit only the files changed by a pull request
git -c core.quotePath=false diff --no-renames --name-only origin/master...HEAD -- models > changed.txt
mesheryctl registry audit --spreadsheet-id "1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw" --spreadsheet-cred "$CRED" --changed-files changed.txt

// Audit against locally exported spreadsheet CSVs without network access
mesheryctl registry audit --directory ./sheet-csv

// Apply the repository values to existing rows of the spreadsheet (one-way sync)
mesheryctl registry audit --spreadsheet-id "1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw" --spreadsheet-cred "$CRED" --sync
	`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s) %q: registry audit takes no arguments", args))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, _ []string) error {
		opts, err := auditOptionsFromCmd(cmd)
		if err != nil {
			return err
		}
		ctx := cmd.Context()
		if ctx == nil {
			ctx = context.Background()
		}
		auditRouteRegistryLogs()
		report, err := runAudit(ctx, opts, cmd.OutOrStdout(), auditDeps{})
		if err != nil {
			return err
		}
		if report.unresolvedDrift() {
			return ErrAuditDrift(report.Summary, report.unresolvedCount())
		}
		return nil
	},
}

// auditRouteRegistryLogs sends registry/config loggers to stderr. The parent
// registry command tees the registry logger to stdout for generation progress,
// but the audit report on stdout must stay clean (and valid JSON with --format json).
func auditRouteRegistryLogs() {
	if meshkitRegistryUtils.Log != nil {
		meshkitRegistryUtils.Log.UpdateLogOutput(os.Stderr)
	}
	if utils.Log != nil {
		utils.Log.UpdateLogOutput(os.Stderr)
	}
}

func init() {
	auditCmd.Flags().String("spreadsheet-id", "", "Google Spreadsheet ID of the registry spreadsheet")
	auditCmd.Flags().String("spreadsheet-cred", "", "base64-encoded Google service account credential with access to the spreadsheet")
	auditCmd.Flags().StringP("directory", "d", "", "directory containing Models, Components, and Relationships CSV exports")
	auditCmd.Flags().StringP("model", "m", "", "audit only the named model")
	auditCmd.Flags().StringP("input", "i", "", "path to the models directory (default: repository models directory)")
	auditCmd.Flags().String("format", auditFormatText, "output format: text or json")
	auditCmd.Flags().String("changed-files", "", "file containing repo-relative changed paths (one per line) to scope the audit")
	auditCmd.Flags().Bool("sync", false, "apply one-way GitHub-to-spreadsheet updates for drift entries (requires spreadsheet credentials)")
}

func auditOptionsFromCmd(cmd *cobra.Command) (auditOptions, error) {
	flags := cmd.Flags()
	opts := auditOptions{}
	opts.SpreadsheetID, _ = flags.GetString("spreadsheet-id")
	opts.SpreadsheetCred, _ = flags.GetString("spreadsheet-cred")
	opts.Directory, _ = flags.GetString("directory")
	opts.Model, _ = flags.GetString("model")
	opts.Input, _ = flags.GetString("input")
	if !flags.Changed("input") {
		opts.Input = defaultModelsLocation()
	}
	opts.Format, _ = flags.GetString("format")
	opts.ChangedFiles, _ = flags.GetString("changed-files")
	opts.Sync, _ = flags.GetBool("sync")
	opts.SpreadsheetID = strings.TrimSpace(opts.SpreadsheetID)
	opts.Directory = strings.TrimSpace(opts.Directory)
	opts.Model = strings.TrimSpace(opts.Model)
	opts.ChangedFiles = strings.TrimSpace(opts.ChangedFiles)
	if err := opts.validate(); err != nil {
		return opts, err
	}
	return opts, nil
}

func (o auditOptions) normalizedFormat() string {
	format := strings.ToLower(strings.TrimSpace(o.Format))
	if format == "" {
		return auditFormatText
	}
	return format
}

func (o auditOptions) validate() error {
	hasSpreadsheet := strings.TrimSpace(o.SpreadsheetID) != ""
	hasDirectory := strings.TrimSpace(o.Directory) != ""
	if hasSpreadsheet == hasDirectory {
		return utils.ErrInvalidArgument(fmt.Errorf("specify exactly one registry source: --spreadsheet-id with --spreadsheet-cred, or --directory\n\n%s", auditUsageMsg))
	}
	if hasSpreadsheet && strings.TrimSpace(o.SpreadsheetCred) == "" {
		return utils.ErrInvalidArgument(fmt.Errorf("--spreadsheet-cred is required with --spreadsheet-id\n\n%s", auditUsageMsg))
	}
	if o.Sync && hasDirectory {
		return utils.ErrInvalidArgument(fmt.Errorf("--sync requires a Google Spreadsheet source and cannot be used with --directory"))
	}
	format := o.normalizedFormat()
	if format != auditFormatText && format != auditFormatJSON {
		return utils.ErrInvalidArgument(fmt.Errorf("invalid --format %q: supported formats are %q and %q", o.Format, auditFormatText, auditFormatJSON))
	}
	if changed := strings.TrimSpace(o.ChangedFiles); changed != "" {
		info, err := os.Stat(changed)
		if err != nil {
			return utils.ErrInvalidArgument(fmt.Errorf("cannot read --changed-files %q: %w", changed, err))
		}
		if info.IsDir() {
			return utils.ErrInvalidArgument(fmt.Errorf("--changed-files %q is a directory; pass a file listing changed paths", changed))
		}
	}
	return nil
}

// auditDeps allows tests to supply a local source without network access.
type auditDeps struct {
	loadSource func(context.Context, auditOptions) (*auditSource, error)
}

// auditSheetWriter abstracts the Google Sheets batch update call so sync
// planning and one-way behavior can be tested without network access.
type auditSheetWriter interface {
	UpdateCells(ctx context.Context, spreadsheetID string, updates []auditSyncUpdate) error
}

type sheetsAuditWriter struct {
	srv *sheets.Service
}

func (w *sheetsAuditWriter) UpdateCells(ctx context.Context, spreadsheetID string, updates []auditSyncUpdate) error {
	if w == nil || w.srv == nil {
		return errors.New("google sheets service is not initialized")
	}
	data := make([]*sheets.ValueRange, 0, len(updates))
	for _, update := range updates {
		data = append(data, &sheets.ValueRange{
			Range:          update.Cell,
			MajorDimension: "ROWS",
			Values:         [][]interface{}{{update.New}},
		})
	}
	_, err := w.srv.Spreadsheets.Values.BatchUpdate(spreadsheetID, &sheets.BatchUpdateValuesRequest{
		ValueInputOption: "RAW",
		Data:             data,
	}).Context(ctx).Do()
	return err
}

// auditSource holds the parsed spreadsheet (or local CSV) rows and repository
// row indexes needed for comparison and sync planning.
type auditSource struct {
	origin        string
	spreadsheetID string
	writer        auditSheetWriter

	models        []meshkitRegistryUtils.ModelCSV
	components    map[string]map[string][]meshkitRegistryUtils.ComponentCSV
	relationships []meshkitRegistryUtils.RelationshipCSV

	modelSheet        *auditSheet
	componentSheet    *auditSheet
	relationshipSheet *auditSheet

	modelRows        *auditRowIndex
	componentRows    *auditRowIndex
	relationshipRows *auditRowIndex

	modelLookup        map[string]meshkitRegistryUtils.ModelCSV
	componentLookup    map[string]meshkitRegistryUtils.ComponentCSV
	relationshipLookup map[string]meshkitRegistryUtils.RelationshipCSV

	// readSheetValues re-reads a live spreadsheet tab immediately before sync
	// writes so updates are bound to the audited rows and cell values.
	readSheetValues func(ctx context.Context, sheetName string) ([][]string, error)
}

func (s *auditSource) sheetFor(kind string) *auditSheet {
	switch kind {
	case auditKindModel:
		return s.modelSheet
	case auditKindComponent:
		return s.componentSheet
	case auditKindRelationship:
		return s.relationshipSheet
	default:
		return nil
	}
}

func (s *auditSource) rowIndexFor(kind string) *auditRowIndex {
	switch kind {
	case auditKindModel:
		return s.modelRows
	case auditKindComponent:
		return s.componentRows
	case auditKindRelationship:
		return s.relationshipRows
	default:
		return nil
	}
}

// auditSheet is a CSV export of one spreadsheet tab. The spreadsheet row
// number is tracked so sync updates can target the exact cell.
type auditSheet struct {
	Name   string
	Header []string
	Cols   map[string]int
	Rows   []*auditSheetRow
}

type auditSheetRow struct {
	Row   int
	Cells []string
}

func (s *auditSheet) Column(name string) (int, bool) {
	if s == nil {
		return 0, false
	}
	col, ok := s.Cols[normalizeAuditHeader(name)]
	return col, ok
}

func (s *auditSheet) HasColumn(name string) bool {
	_, ok := s.Column(name)
	return ok
}

func (s *auditSheet) rowValue(row *auditSheetRow, name string) string {
	if s == nil || row == nil {
		return ""
	}
	col, ok := s.Column(name)
	if !ok || col >= len(row.Cells) {
		return ""
	}
	return row.Cells[col]
}

// auditSheetValue returns the cell value for name on row, or an empty string
// when the column or cell is absent.
func auditSheetValue(sheet *auditSheet, row *auditSheetRow, name string) string {
	return sheet.rowValue(row, name)
}

// normalizeAuditHeader mirrors the case-insensitive, whitespace-tolerant header
// lookup used when mapping CSV columns to meshkit fields, while also ignoring
// underscore differences used by different sheet tabs.
func normalizeAuditHeader(header string) string {
	header = strings.TrimSpace(strings.TrimPrefix(header, "\ufeff"))
	header = strings.Join(strings.Fields(header), "")
	header = strings.ToLower(header)
	return strings.ReplaceAll(header, "_", "")
}

// parseAuditSheetCSV reads a Google Sheets CSV export. Sheet rows are 1-based;
// row 1 contains notes, row 2 contains headers, and data starts at row 3.
func parseAuditSheetCSV(name, path string) (*auditSheet, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening %s CSV: %w", name, err)
	}
	defer func() { _ = file.Close() }()

	reader := csv.NewReader(file)
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true

	// Row 1: notes.
	if _, err := reader.Read(); err != nil {
		return nil, fmt.Errorf("reading %s CSV note row: %w", name, err)
	}
	// Row 2: header.
	headerRecord, err := reader.Read()
	if err != nil {
		return nil, fmt.Errorf("reading %s CSV header row: %w", name, err)
	}

	sheet := &auditSheet{
		Name:   name,
		Header: make([]string, len(headerRecord)),
		Cols:   make(map[string]int, len(headerRecord)),
	}
	for i, header := range headerRecord {
		normalized := normalizeAuditHeader(header)
		sheet.Header[i] = normalized
		if normalized == "" {
			continue
		}
		// Matching meshkit's CSV parser, later duplicate headers win.
		sheet.Cols[normalized] = i
	}

	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading %s CSV row %d: %w", name, len(sheet.Rows)+3, err)
		}
		sheet.Rows = append(sheet.Rows, &auditSheetRow{
			Row:   len(sheet.Rows) + 3,
			Cells: record,
		})
	}
	return sheet, nil
}

// auditRowIndex indexes raw spreadsheet rows by their natural key. The next
// cursor is used during full audits so duplicate rows are paired in CSV order
// with the rows produced by meshkit's parser.
type auditRowIndex struct {
	byKey map[string][]*auditSheetRow
	used  map[string]int
}

func newAuditRowIndex() *auditRowIndex {
	return &auditRowIndex{
		byKey: make(map[string][]*auditSheetRow),
		used:  make(map[string]int),
	}
}

func (idx *auditRowIndex) add(key string, row *auditSheetRow) {
	if idx == nil || key == "" || row == nil {
		return
	}
	idx.byKey[key] = append(idx.byKey[key], row)
}

func (idx *auditRowIndex) all(key string) []*auditSheetRow {
	if idx == nil {
		return nil
	}
	return idx.byKey[key]
}

func (idx *auditRowIndex) next(key string) *auditSheetRow {
	if idx == nil {
		return nil
	}
	rows := idx.byKey[key]
	position := idx.used[key]
	if position >= len(rows) {
		return nil
	}
	idx.used[key] = position + 1
	return rows[position]
}

func auditModelKey(model string) string {
	return strings.TrimSpace(model)
}

func auditComponentKey(model, component string) string {
	return strings.TrimSpace(model) + "\x00" + strings.TrimSpace(component)
}

func auditRelationshipKey(model, filename string) string {
	return strings.TrimSpace(model) + "\x00" + strings.TrimSpace(filename)
}

func buildAuditRowIndex(sheet *auditSheet, keyFn func(*auditSheetRow) string) *auditRowIndex {
	idx := newAuditRowIndex()
	if sheet == nil {
		return idx
	}
	for _, row := range sheet.Rows {
		idx.add(keyFn(row), row)
	}
	return idx
}

func auditRowNumber(row *auditSheetRow) int {
	if row == nil {
		return 0
	}
	return row.Row
}

func auditColumnLetters(index int) string {
	if index < 0 {
		return ""
	}
	n := index + 1
	var letters []byte
	for n > 0 {
		n--
		letters = append([]byte{byte('A' + n%26)}, letters...)
		n /= 26
	}
	return string(letters)
}

func auditCellReference(sheetName string, row, colIndex int) string {
	return fmt.Sprintf("'%s'!%s%d", sheetName, auditColumnLetters(colIndex), row)
}

func auditRepoPath(modelsDir, absPath string) string {
	rel, err := filepath.Rel(modelsDir, absPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(absPath)
	}
	base := filepath.Base(filepath.Clean(modelsDir))
	if rel == "." {
		return base
	}
	return filepath.ToSlash(filepath.Join(base, rel))
}

func auditFileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func loadAuditSource(ctx context.Context, opts auditOptions) (*auditSource, error) {
	if strings.TrimSpace(opts.Directory) != "" {
		return loadAuditSourceFromDirectory(opts.Directory, opts.Model)
	}
	return loadAuditSourceFromSpreadsheet(ctx, opts)
}

func loadAuditSourceFromDirectory(directory, modelFilter string) (*auditSource, error) {
	modelPath, componentPath, relationshipPath, err := meshkitRegistryUtils.GetCsv(directory)
	if err != nil {
		return nil, ErrAudit(err, fmt.Sprintf("reading CSV files from %s", directory))
	}
	absDirectory, absErr := filepath.Abs(directory)
	if absErr != nil {
		absDirectory = directory
	}
	origin := "directory:" + filepath.ToSlash(absDirectory)
	return loadAuditSourceFromCSVPaths(origin, "", nil, modelPath, componentPath, relationshipPath, modelFilter)
}

func fetchSpreadsheetTabValues(ctx context.Context, srv *sheets.Service, spreadsheetID, tab string) ([][]string, error) {
	resp, err := srv.Spreadsheets.Values.Get(spreadsheetID, tab).Context(ctx).Do()
	if err != nil {
		return nil, err
	}
	values := make([][]string, len(resp.Values))
	for i, row := range resp.Values {
		record := make([]string, len(row))
		for j, cell := range row {
			record[j] = fmt.Sprint(cell)
		}
		values[i] = record
	}
	return values, nil
}

func downloadSpreadsheetTabCSV(ctx context.Context, srv *sheets.Service, spreadsheetID, tab string) (string, error) {
	values, err := fetchSpreadsheetTabValues(ctx, srv, spreadsheetID, tab)
	if err != nil {
		return "", err
	}
	file, err := os.CreateTemp("", "meshery-audit-"+strings.ToLower(tab)+"-*.csv")
	if err != nil {
		return "", err
	}
	path := file.Name()
	w := csv.NewWriter(file)
	for _, record := range values {
		if err := w.Write(record); err != nil {
			_ = file.Close()
			_ = os.Remove(path)
			return "", err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func loadAuditSourceFromSpreadsheet(ctx context.Context, opts auditOptions) (*auditSource, error) {
	srv, err := mutils.NewSheetSRV(opts.SpreadsheetCred)
	if err != nil {
		return nil, ErrSheetCredential(err)
	}

	resp, err := srv.Spreadsheets.Get(opts.SpreadsheetID).Fields("sheets(properties(sheetId,title))").Context(ctx).Do()
	if err != nil || resp == nil || resp.HTTPStatusCode != 200 {
		if err == nil {
			if resp != nil {
				err = fmt.Errorf("request to Google Spreadsheet returned HTTP status %d", resp.HTTPStatusCode)
			} else {
				err = errors.New("request to Google Spreadsheet returned an empty response")
			}
		}
		return nil, ErrAudit(err, fmt.Sprintf("reading metadata for spreadsheet %s", opts.SpreadsheetID))
	}

	tabs, err := requiredGenerationTabIDs(resp)
	if err != nil {
		return nil, ErrAudit(err, fmt.Sprintf("spreadsheet %s is missing a required tab", opts.SpreadsheetID))
	}

	sheetURL := GoogleSpreadSheetURL + opts.SpreadsheetID

	modelCSVPath, err := downloadSpreadsheetTabCSV(ctx, srv, opts.SpreadsheetID, "Models")
	if err != nil {
		return nil, ErrAudit(err, "downloading the Models CSV")
	}
	defer func() { _ = os.Remove(modelCSVPath) }()

	modelHelper, err := meshkitRegistryUtils.NewModelCSVHelper(sheetURL, "Models", tabs.models, modelCSVPath)
	if err != nil {
		return nil, ErrAudit(err, "downloading the Models CSV")
	}
	if err := modelHelper.ParseModelsSheet(false, opts.Model); err != nil {
		return nil, ErrAudit(err, "parsing the Models CSV")
	}

	componentHelper, err := meshkitRegistryUtils.NewComponentCSVHelper(sheetURL, "Components", tabs.components, "")
	if err != nil {
		return nil, ErrAudit(err, "downloading the Components CSV")
	}
	if err := componentHelper.ParseComponentsSheet(opts.Model); err != nil {
		return nil, ErrAudit(err, "parsing the Components CSV")
	}

	relationshipHelper, err := meshkitRegistryUtils.NewRelationshipCSVHelper(sheetURL, "Relationships", tabs.relationships, "")
	if err != nil {
		return nil, ErrAudit(err, "downloading the Relationships CSV")
	}
	if err := relationshipHelper.ParseRelationshipsSheet(opts.Model); err != nil {
		return nil, ErrAudit(err, "parsing the Relationships CSV")
	}

	src, err := buildAuditSource(
		"spreadsheet:"+opts.SpreadsheetID,
		opts.SpreadsheetID,
		&sheetsAuditWriter{srv: srv},
		modelHelper.Models,
		componentHelper.Components,
		relationshipHelper.Relationships,
		modelHelper.CSVPath,
		componentHelper.CSVPath,
		relationshipHelper.CSVPath,
	)
	if err != nil {
		return nil, err
	}
	src.readSheetValues = func(ctx context.Context, sheetName string) ([][]string, error) {
		return fetchSpreadsheetTabValues(ctx, srv, opts.SpreadsheetID, sheetName)
	}
	return src, nil
}

func loadAuditSourceFromCSVPaths(origin, spreadsheetID string, writer auditSheetWriter, modelPath, componentPath, relationshipPath, modelFilter string) (*auditSource, error) {
	modelHelper, err := meshkitRegistryUtils.NewModelCSVHelper("", "Models", 0, modelPath)
	if err != nil {
		return nil, ErrAudit(err, "initializing the Models CSV reader")
	}
	if err := modelHelper.ParseModelsSheet(false, modelFilter); err != nil {
		return nil, ErrAudit(err, "parsing the Models CSV")
	}

	componentHelper, err := meshkitRegistryUtils.NewComponentCSVHelper("", "Components", 0, componentPath)
	if err != nil {
		return nil, ErrAudit(err, "initializing the Components CSV reader")
	}
	if err := componentHelper.ParseComponentsSheet(modelFilter); err != nil {
		return nil, ErrAudit(err, "parsing the Components CSV")
	}

	var relationships []meshkitRegistryUtils.RelationshipCSV
	relationshipCSVPath := ""
	if strings.TrimSpace(relationshipPath) != "" {
		relationshipHelper, err := meshkitRegistryUtils.NewRelationshipCSVHelper("", "Relationships", 0, relationshipPath)
		if err != nil {
			return nil, ErrAudit(err, "initializing the Relationships CSV reader")
		}
		if err := relationshipHelper.ParseRelationshipsSheet(modelFilter); err != nil {
			return nil, ErrAudit(err, "parsing the Relationships CSV")
		}
		relationships = relationshipHelper.Relationships
		relationshipCSVPath = relationshipHelper.CSVPath
	}

	return buildAuditSource(origin, spreadsheetID, writer, modelHelper.Models, componentHelper.Components, relationships, modelHelper.CSVPath, componentHelper.CSVPath, relationshipCSVPath)
}

func buildAuditSource(origin, spreadsheetID string, writer auditSheetWriter, models []meshkitRegistryUtils.ModelCSV, components map[string]map[string][]meshkitRegistryUtils.ComponentCSV, relationships []meshkitRegistryUtils.RelationshipCSV, modelCSVPath, componentCSVPath, relationshipCSVPath string) (*auditSource, error) {
	src := &auditSource{
		origin:             origin,
		spreadsheetID:      spreadsheetID,
		writer:             writer,
		models:             models,
		components:         components,
		relationships:      relationships,
		modelLookup:        make(map[string]meshkitRegistryUtils.ModelCSV),
		componentLookup:    make(map[string]meshkitRegistryUtils.ComponentCSV),
		relationshipLookup: make(map[string]meshkitRegistryUtils.RelationshipCSV),
	}

	modelSheet, err := parseAuditSheetCSV("Models", modelCSVPath)
	if err != nil {
		return nil, ErrAudit(err, "reading the Models CSV export")
	}
	componentSheet, err := parseAuditSheetCSV("Components", componentCSVPath)
	if err != nil {
		return nil, ErrAudit(err, "reading the Components CSV export")
	}
	relationshipSheet := &auditSheet{Name: "Relationships", Cols: map[string]int{}}
	if strings.TrimSpace(relationshipCSVPath) != "" {
		relationshipSheet, err = parseAuditSheetCSV("Relationships", relationshipCSVPath)
		if err != nil {
			return nil, ErrAudit(err, "reading the Relationships CSV export")
		}
	}
	src.modelSheet = modelSheet
	src.componentSheet = componentSheet
	src.relationshipSheet = relationshipSheet

	src.modelRows = buildAuditRowIndex(modelSheet, func(row *auditSheetRow) string {
		return auditModelKey(modelSheet.rowValue(row, "model"))
	})
	src.componentRows = buildAuditRowIndex(componentSheet, func(row *auditSheetRow) string {
		return auditComponentKey(componentSheet.rowValue(row, "model"), componentSheet.rowValue(row, "component"))
	})
	src.relationshipRows = buildAuditRowIndex(relationshipSheet, func(row *auditSheetRow) string {
		filename := auditRelationshipFilename(relationshipSheet.rowValue(row, "filename"))
		if filename == "" {
			return ""
		}
		return auditRelationshipKey(relationshipSheet.rowValue(row, "model"), filename)
	})

	for _, m := range models {
		key := auditModelKey(m.Model)
		if key == "" {
			continue
		}
		if _, ok := src.modelLookup[key]; !ok {
			src.modelLookup[key] = m
		}
	}
	registrants := make([]string, 0, len(components))
	for registrant := range components {
		registrants = append(registrants, registrant)
	}
	sort.Strings(registrants)
	for _, registrant := range registrants {
		modelNames := make([]string, 0, len(components[registrant]))
		for modelName := range components[registrant] {
			modelNames = append(modelNames, modelName)
		}
		sort.Strings(modelNames)
		for _, modelName := range modelNames {
			for _, c := range components[registrant][modelName] {
				key := auditComponentKey(c.Model, c.Component)
				if key == "" {
					continue
				}
				existing, ok := src.componentLookup[key]
				if !ok {
					src.componentLookup[key] = c
					continue
				}
				preferred := src.publishedModelRegistrant(c.Model)
				if preferred == "" || auditRegistrantKey(existing.Registrant) == preferred {
					continue
				}
				if auditRegistrantKey(c.Registrant) == preferred {
					src.componentLookup[key] = c
				}
			}
		}
	}
	for _, r := range relationships {
		key := auditRelationshipKey(r.Model, auditRelationshipFilename(r.Filename))
		if key == "" {
			continue
		}
		if _, ok := src.relationshipLookup[key]; !ok {
			src.relationshipLookup[key] = r
		}
	}
	return src, nil
}

func auditRelationshipFilename(filename string) string {
	filename = strings.TrimSpace(filename)
	if filename == "<blank>" {
		return ""
	}
	return filename
}

func auditRelationshipPublishedCSV(r meshkitRegistryUtils.RelationshipCSV) bool {
	return strings.ToLower(strings.Join(strings.Fields(r.PublishToRegistry), "")) != "false"
}

func auditRelationshipRowPublished(sheet *auditSheet, row *auditSheetRow) bool {
	value := auditSheetValue(sheet, row, "publishToRegistry")
	return strings.ToLower(strings.Join(strings.Fields(value), "")) != "false"
}

func readAuditChangedFiles(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var paths []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		line = strings.ReplaceAll(line, "\\", "/")
		line = strings.TrimPrefix(line, "./")
		line = filepath.ToSlash(filepath.Clean(line))
		if !strings.HasPrefix(line, "models/") || seen[line] {
			continue
		}
		seen[line] = true
		paths = append(paths, line)
	}
	sort.Strings(paths)
	return paths, nil
}

func buildAuditReport(src *auditSource, modelsDir string, opts auditOptions) (*auditReport, error) {
	if src == nil {
		return nil, ErrAudit(errors.New("audit source is not initialized"), "building the audit report")
	}
	report := &auditReport{
		Source:    src.origin,
		ModelsDir: filepath.ToSlash(modelsDir),
		Entries:   []auditEntry{},
	}
	if changedFiles := strings.TrimSpace(opts.ChangedFiles); changedFiles != "" {
		changed, err := readAuditChangedFiles(changedFiles)
		if err != nil {
			return nil, ErrAudit(err, fmt.Sprintf("reading changed files from %s", changedFiles))
		}
		report.ChangedFiles = true
		report.Entries = auditChangedFiles(src, modelsDir, changed, opts.Model)
	} else {
		report.Entries = auditFull(src, modelsDir, opts.Model)
	}
	if report.Entries == nil {
		report.Entries = []auditEntry{}
	}
	report.Summary = summarizeAuditEntries(report.Entries)
	return report, nil
}

func summarizeAuditEntries(entries []auditEntry) auditSummary {
	summary := auditSummary{Scanned: len(entries)}
	for _, entry := range entries {
		switch entry.Status {
		case auditStatusInSync:
			summary.InSync++
		case auditStatusOutOfSync:
			summary.OutOfSync++
		case auditStatusMissingInRepo:
			summary.MissingInRepo++
		case auditStatusNotInSpreadsheet:
			summary.NotInSpreadsheet++
		}
	}
	return summary
}

func auditRowChanged(snapshot, live []string) bool {
	length := len(snapshot)
	if len(live) > length {
		length = len(live)
	}
	for i := 0; i < length; i++ {
		var expected, actual string
		if i < len(snapshot) {
			expected = snapshot[i]
		}
		if i < len(live) {
			actual = live[i]
		}
		if expected != actual {
			return true
		}
	}
	return false
}

// verifyAuditSyncPreconditions re-reads every sheet targeted by the sync plan
// immediately before writing and refuses to proceed when a column moved, a row
// shifted or disappeared, or any cell on a target row changed since the audit
// snapshot. The Google Sheets values API has no conditional cell writes, so
// this check narrows the window in which concurrent edits could be overwritten.
func verifyAuditSyncPreconditions(ctx context.Context, src *auditSource, updates []auditSyncUpdate) error {
	if src == nil || src.readSheetValues == nil || len(updates) == 0 {
		return nil
	}
	updatesBySheet := make(map[string][]auditSyncUpdate)
	var sheetOrder []string
	for _, update := range updates {
		if _, seen := updatesBySheet[update.Sheet]; !seen {
			sheetOrder = append(sheetOrder, update.Sheet)
		}
		updatesBySheet[update.Sheet] = append(updatesBySheet[update.Sheet], update)
	}
	for _, sheetName := range sheetOrder {
		rows, err := src.readSheetValues(ctx, sheetName)
		if err != nil {
			return fmt.Errorf("re-reading the %s sheet: %w", sheetName, err)
		}
		if len(rows) < 2 {
			return fmt.Errorf("the %s sheet no longer has a header row; refusing to apply updates", sheetName)
		}
		header := rows[1]
		for _, update := range updatesBySheet[sheetName] {
			if update.colIndex < 0 || update.colIndex >= len(header) || normalizeAuditHeader(header[update.colIndex]) != normalizeAuditHeader(update.columnName) {
				return fmt.Errorf("column %s in the %s sheet moved or changed since the audit; refusing to write %s", update.Column, sheetName, update.Cell)
			}
			if update.Row < 3 || update.Row > len(rows) {
				return fmt.Errorf("row %d in the %s sheet no longer exists; refusing to write %s", update.Row, sheetName, update.Cell)
			}
			liveRow := rows[update.Row-1]
			if !auditRowChanged(update.snapshotRow, liveRow) {
				continue
			}
			current := ""
			if update.colIndex < len(liveRow) {
				current = liveRow[update.colIndex]
			}
			if current != update.Current {
				return fmt.Errorf("cell %s changed from %q to %q since the audit; refusing to overwrite concurrent edits; re-run the audit", update.Cell, update.Current, current)
			}
			return fmt.Errorf("row %d in the %s sheet changed since the audit; refusing to overwrite concurrent edits in %s; re-run the audit", update.Row, sheetName, update.Cell)
		}
	}
	return nil
}

func auditReportOutputError(err error, report *auditReport) error {
	if err == nil {
		return nil
	}
	if report == nil || report.Sync == nil || !report.Sync.Applied {
		return err
	}
	record, marshalErr := json.Marshal(report.Sync)
	if marshalErr != nil {
		return fmt.Errorf("%w (spreadsheet updates were already applied: %d cell update(s))", err, len(report.Sync.Updates))
	}
	return fmt.Errorf("%w (spreadsheet updates were already applied; committed sync result: %s)", err, record)
}

func runAudit(ctx context.Context, opts auditOptions, out io.Writer, deps auditDeps) (*auditReport, error) {
	if err := opts.validate(); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if out == nil {
		out = io.Discard
	}

	loader := deps.loadSource
	if loader == nil {
		loader = loadAuditSource
	}
	src, err := loader(ctx, opts)
	if err != nil {
		return nil, err
	}

	cwd, cwdErr := os.Getwd()
	if cwdErr != nil {
		cwd = "."
	}
	input := strings.TrimSpace(opts.Input)
	if input == "" {
		input = defaultModelsLocation()
	}
	modelsDir := resolveOutputLocation(cwd, input)
	if info, err := os.Stat(modelsDir); err != nil || !info.IsDir() {
		if err == nil {
			err = fmt.Errorf("%s is not a directory", modelsDir)
		}
		return nil, ErrAudit(err, fmt.Sprintf("reading models directory %s", modelsDir))
	}

	report, err := buildAuditReport(src, modelsDir, opts)
	if err != nil {
		return nil, err
	}

	if opts.Sync {
		if src.writer == nil || strings.TrimSpace(src.spreadsheetID) == "" {
			return nil, ErrAudit(errors.New("spreadsheet sync requires a Google Spreadsheet source with credentials"), "preparing sync")
		}
		plan := planAuditSync(src, report.Entries, modelsDir)
		if len(plan.Updates) > 0 {
			if err := verifyAuditSyncPreconditions(ctx, src, plan.Updates); err != nil {
				return nil, ErrAudit(err, fmt.Sprintf("verifying spreadsheet state before applying %d cell update(s) to %s", len(plan.Updates), src.spreadsheetID))
			}
			if err := src.writer.UpdateCells(ctx, src.spreadsheetID, plan.Updates); err != nil {
				return nil, ErrAudit(err, fmt.Sprintf("applying %d cell update(s) to spreadsheet %s", len(plan.Updates), src.spreadsheetID))
			}
		}
		report.Sync = &auditSyncResult{
			Mode:       auditSyncModeGitHubToSpreadsheet,
			Applied:    len(plan.Updates) > 0,
			Updates:    plan.Updates,
			Skipped:    plan.Skipped,
			Unresolved: plan.Unresolved,
		}
	}

	var rendered bytes.Buffer
	if err := renderAuditReport(&rendered, report, opts.normalizedFormat()); err != nil {
		return report, ErrAudit(auditReportOutputError(err, report), "writing the audit report")
	}
	if _, err := out.Write(rendered.Bytes()); err != nil {
		return report, ErrAudit(auditReportOutputError(err, report), "writing the audit report")
	}
	return report, nil
}

func renderAuditReport(out io.Writer, report *auditReport, format string) error {
	if format == auditFormatJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}
	var builder strings.Builder
	fmt.Fprintf(&builder, "Registry audit (%s)\n", report.Source)
	fmt.Fprintf(&builder, "Models directory: %s\n", report.ModelsDir)
	if report.ChangedFiles {
		builder.WriteString("Scope: changed files only\n")
	}
	fmt.Fprintf(&builder, "Scanned %d entries: %d in sync, %d out of sync, %d missing in repo, %d not in spreadsheet\n",
		report.Summary.Scanned, report.Summary.InSync, report.Summary.OutOfSync, report.Summary.MissingInRepo, report.Summary.NotInSpreadsheet)

	for _, entry := range report.Entries {
		if !report.ChangedFiles && !entry.isDrift() {
			continue
		}
		fmt.Fprintf(&builder, "\n[%s] %s", entry.Status, entry.Kind)
		if entry.Model != "" {
			fmt.Fprintf(&builder, " model=%s", entry.Model)
		}
		if entry.Version != "" {
			fmt.Fprintf(&builder, " version=%s", entry.Version)
		}
		if entry.Name != "" {
			fmt.Fprintf(&builder, " name=%s", entry.Name)
		}
		if entry.SheetRow > 0 {
			fmt.Fprintf(&builder, " row=%d", entry.SheetRow)
		}
		if entry.Path != "" {
			fmt.Fprintf(&builder, " path=%s", entry.Path)
		}
		builder.WriteString("\n")
		if entry.Message != "" {
			fmt.Fprintf(&builder, "  message: %s\n", entry.Message)
		}
		for _, diff := range entry.Differences {
			fmt.Fprintf(&builder, "  %s: repo=%s sheet=%s\n", diff.Field, diff.Repo, diff.Sheet)
		}
	}

	if report.Sync != nil {
		fmt.Fprintf(&builder, "\nSync (%s, applied=%t): %d cell update(s), %d skipped, %d unresolved\n",
			report.Sync.Mode, report.Sync.Applied, len(report.Sync.Updates), len(report.Sync.Skipped), report.Sync.Unresolved)
		for _, update := range report.Sync.Updates {
			fmt.Fprintf(&builder, "  update %s field=%s: %q -> %q\n", update.Cell, update.Field, auditTruncate(update.Current, 120), auditTruncate(update.New, 120))
		}
		for _, skip := range report.Sync.Skipped {
			fmt.Fprintf(&builder, "  skip %s model=%s name=%s row=%d field=%s: %s\n", skip.Kind, skip.Model, skip.Name, skip.Row, skip.Field, skip.Reason)
		}
	}

	_, err := io.WriteString(out, builder.String())
	return err
}

func auditTruncate(value string, maxLen int) string {
	if maxLen <= 0 || len(value) <= maxLen {
		return value
	}
	if maxLen <= 3 {
		return value[:maxLen]
	}
	return value[:maxLen-3] + "..."
}
