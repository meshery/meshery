package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	mutils "github.com/meshery/meshkit/utils"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	"google.golang.org/api/sheets/v4"
)

var (
	auditInputLocation   string
	auditModelName       string
	auditLatestOnly      bool
	auditModelTimeout    time.Duration
	auditModelCSV        string
	auditComponentCSV    string
	auditRelationshipCSV string
	auditDirectory       string
	auditSpreadsheetID   string
	auditSpreadsheetCred string
)

type auditResult struct {
	Missing []string `json:"missing,omitempty" yaml:"missing,omitempty"`
	Extra   []string `json:"extra,omitempty" yaml:"extra,omitempty"`
	Changed []string `json:"changed,omitempty" yaml:"changed,omitempty"`
}

func (r auditResult) hasDrift() bool {
	return len(r.Missing) > 0 || len(r.Extra) > 0 || len(r.Changed) > 0
}

var auditCmd = &cobra.Command{
	Use:   "audit",
	Short: "Audit registry models against spreadsheet/CSV source definitions",
	Long:  "Compare spreadsheet-backed model definitions in the local models directory against the source spreadsheet or CSV files and report drift.\nFind more information at: https://docs.meshery.io/reference/mesheryctl/registry/audit",
	Example: `
// Audit local models against a Google Spreadsheet source
mesheryctl registry audit --spreadsheet-id "1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw" --spreadsheet-cred "$CRED"

// Audit a specific model
mesheryctl registry audit --spreadsheet-id "1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw" --spreadsheet-cred "$CRED" --model "[model-name]"

// Audit using local CSV files
mesheryctl registry audit --directory ./templates/meshery-models

// Audit using individual CSV files
mesheryctl registry audit --model-csv ./models.csv --component-csv ./components.csv --relationship-csv ./relationships.csv
`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		if err := os.MkdirAll(logDirPath, 0755); err != nil {
			return ErrUpdateRegistry(err, auditInputLocation)
		}
		utils.Log.SetLevel(logrus.DebugLevel)
		logFilePath := filepath.Join(logDirPath, "registry-audit")
		var err error
		logFile, err = os.Create(logFilePath)
		if err != nil {
			return ErrUpdateRegistry(err, auditInputLocation)
		}

		spreadsheetIdFlag, _ := cmd.Flags().GetString("spreadsheet-id")
		registrantDefFlag, _ := cmd.Flags().GetString("registrant-def")
		directory, _ := cmd.Flags().GetString("directory")
		modelCSV, _ := cmd.Flags().GetString("model-csv")
		componentCSV, _ := cmd.Flags().GetString("component-csv")
		hasIndividualCSVs := modelCSV != "" && componentCSV != ""

		if spreadsheetIdFlag == "" && registrantDefFlag == "" && directory == "" && !hasIndividualCSVs {
			return errors.New(utils.RegistryError("[ Spreadsheet ID | Registrant Connection Definition Path | Local Directory | Individual CSV files ] isn't specified\n\nUsage: \nmesheryctl registry audit --spreadsheet-id [Spreadsheet ID] --spreadsheet-cred $CRED\nmesheryctl registry audit --directory [local-csv-directory]\nRun 'mesheryctl registry audit --help' to see detailed help message", "audit"))
		}
		spreadsheetCredFlag, _ := cmd.Flags().GetString("spreadsheet-cred")
		if spreadsheetIdFlag != "" && spreadsheetCredFlag == "" {
			return errors.New(utils.RegistryError("Spreadsheet Credentials is required\n\nUsage: mesheryctl registry audit --spreadsheet-id [Spreadsheet ID] --spreadsheet-cred $CRED\nRun 'mesheryctl registry audit --help'", "audit"))
		}
		if hasIndividualCSVs {
			if _, err := os.Stat(modelCSV); os.IsNotExist(err) {
				return errors.New(utils.RegistryError(fmt.Sprintf("Model CSV file not found: %s", modelCSV), "audit"))
			}
			if _, err := os.Stat(componentCSV); os.IsNotExist(err) {
				return errors.New(utils.RegistryError(fmt.Sprintf("Component CSV file not found: %s", componentCSV), "audit"))
			}
			rel, _ := cmd.Flags().GetString("relationship-csv")
			if rel != "" {
				if _, err := os.Stat(rel); os.IsNotExist(err) {
					return errors.New(utils.RegistryError(fmt.Sprintf("Relationship CSV file not found: %s", rel), "audit"))
				}
			}
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := verifyRegistryPrerequisites(); err != nil {
			return err
		}
		cwd, _ := os.Getwd()
		if !cmd.Flags().Changed("input") {
			auditInputLocation = defaultModelsLocation()
		}
		actualLocation := resolveOutputLocation(cwd, auditInputLocation)

		tmpDir, err := os.MkdirTemp("", "meshery-registry-audit-*")
		if err != nil {
			return ErrUpdateRegistry(err, actualLocation)
		}
		defer func() { _ = os.RemoveAll(tmpDir) }()

		if err := runAuditGeneration(cmd, tmpDir); err != nil {
			return err
		}

		res, err := compareModelDirs(tmpDir, actualLocation, auditModelName)
		if err != nil {
			return ErrUpdateRegistry(err, actualLocation)
		}

		printAuditResult(res, actualLocation, tmpDir)
		if res.hasDrift() {
			return fmt.Errorf("registry audit found drift: %d missing, %d extra, %d changed", len(res.Missing), len(res.Extra), len(res.Changed))
		}
		utils.Log.Info("No drift detected between source definitions and local models.")
		return nil
	},
}

func runAuditGeneration(cmd *cobra.Command, outDir string) error {
	var wg sync.WaitGroup
	registryLocation = outDir

	spreadsheetIdFlag, _ := cmd.Flags().GetString("spreadsheet-id")
	registrantDefFlag, _ := cmd.Flags().GetString("registrant-def")
	if registrantDefFlag != "" {
		utils.Log.Info("Model generation from Registrant definitions not yet supported.")
		return nil
	}

	genOpts := meshkitRegistryUtils.GenerationOptions{
		ModelTimeout:      auditModelTimeout,
		LatestVersionOnly: auditLatestOnly,
	}

	modelCSVPath := auditModelCSV
	componentCSVPath := auditComponentCSV
	relationshipCSVPath := auditRelationshipCSV
	spreadsheetCred := ""
	var srv *sheets.Service

	if modelCSVPath != "" && componentCSVPath != "" {
		// individual CSV files provided
	} else if auditDirectory == "" {
		var err error
		spreadsheetCred, _ = cmd.Flags().GetString("spreadsheet-cred")
		srv, err = mutils.NewSheetSRV(spreadsheetCred)
		if err != nil {
			return errors.New(utils.RegistryError("Invalid JWT Token: Ensure the provided token is a base64-encoded, valid Google Spreadsheets API token.", "audit"))
		}
		resp, err := srv.Spreadsheets.Get(spreadsheetIdFlag).Fields().Do()
		if err != nil || resp.HTTPStatusCode != 200 {
			if err == nil {
				err = fmt.Errorf("spreadsheet request failed with status %d", resp.HTTPStatusCode)
			}
			return ErrUpdateRegistry(err, outDir)
		}
		tabs, err := requiredGenerationTabIDs(resp)
		if err != nil {
			return err
		}
		sheetGID = tabs.models
		componentSpredsheetGID = tabs.components
		relationshipSpredsheetGID = tabs.relationships
	} else {
		var err error
		modelCSVPath, componentCSVPath, relationshipCSVPath, err = meshkitRegistryUtils.GetCsv(auditDirectory)
		if err != nil {
			return fmt.Errorf("error reading the directory: %v", err)
		}
		if modelCSVPath == "" || componentCSVPath == "" {
			return fmt.Errorf("ModelCSV and ComponentCSV files must be present in the directory")
		}
	}

	return meshkitRegistryUtils.InvokeGenerationFromSheetWithOptions(&wg, outDir, sheetGID, componentSpredsheetGID, spreadsheetIdFlag, auditModelName, modelCSVPath, componentCSVPath, spreadsheetCred, relationshipCSVPath, relationshipSpredsheetGID, srv, genOpts)
}

func compareModelDirs(expectedDir, actualDir, modelFilter string) (auditResult, error) {
	res := auditResult{}
	expectedFiles, err := collectJSONFiles(expectedDir, modelFilter)
	if err != nil {
		return res, err
	}
	actualFiles, err := collectJSONFiles(actualDir, modelFilter)
	if err != nil {
		return res, err
	}

	for rel, expPath := range expectedFiles {
		actPath, ok := actualFiles[rel]
		if !ok {
			res.Missing = append(res.Missing, rel)
			continue
		}
		same, err := jsonFilesEqual(expPath, actPath)
		if err != nil {
			return res, err
		}
		if !same {
			res.Changed = append(res.Changed, rel)
		}
	}
	for rel := range actualFiles {
		if _, ok := expectedFiles[rel]; !ok {
			// Only flag extras inside models that were generated (expected) to avoid noise
			if modelFilter != "" || modelGenerated(expectedDir, rel) {
				res.Extra = append(res.Extra, rel)
			}
		}
	}

	sort.Strings(res.Missing)
	sort.Strings(res.Extra)
	sort.Strings(res.Changed)
	return res, nil
}

func modelGenerated(expectedDir, rel string) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) == 0 {
		return false
	}
	model := parts[0]
	_, err := os.Stat(filepath.Join(expectedDir, model))
	return err == nil
}

func collectJSONFiles(root, modelFilter string) (map[string]string, error) {
	files := map[string]string{}
	root = filepath.Clean(root)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.ToLower(filepath.Ext(d.Name())) != ".json" {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if modelFilter != "" {
			parts := strings.Split(rel, "/")
			if len(parts) == 0 || parts[0] != modelFilter {
				return nil
			}
		}
		files[rel] = path
		return nil
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return files, nil
		}
		return nil, err
	}
	return files, nil
}

func jsonFilesEqual(a, b string) (bool, error) {
	ab, err := os.ReadFile(a)
	if err != nil {
		return false, err
	}
	bb, err := os.ReadFile(b)
	if err != nil {
		return false, err
	}
	na, err := normalizeJSON(ab)
	if err != nil {
		// fall back to normalized whitespace text compare
		return bytes.Equal(bytes.TrimSpace(ab), bytes.TrimSpace(bb)), nil
	}
	nb, err := normalizeJSON(bb)
	if err != nil {
		return bytes.Equal(bytes.TrimSpace(ab), bytes.TrimSpace(bb)), nil
	}
	return bytes.Equal(na, nb), nil
}

func normalizeJSON(b []byte) ([]byte, error) {
	var v interface{}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func printAuditResult(res auditResult, actualDir, expectedDir string) {
	utils.Log.Info(fmt.Sprintf("Registry audit: actual=%s expected(source-generated)=%s", actualDir, expectedDir))
	if len(res.Missing) > 0 {
		utils.Log.Info(fmt.Sprintf("Missing in local models (%d):", len(res.Missing)))
		for _, p := range res.Missing {
			utils.Log.Info("  - " + p)
		}
	}
	if len(res.Changed) > 0 {
		utils.Log.Info(fmt.Sprintf("Changed (%d):", len(res.Changed)))
		for _, p := range res.Changed {
			utils.Log.Info("  - " + p)
		}
	}
	if len(res.Extra) > 0 {
		utils.Log.Info(fmt.Sprintf("Extra in local models (not in source) (%d):", len(res.Extra)))
		for _, p := range res.Extra {
			utils.Log.Info("  - " + p)
		}
	}
}

func init() {
	auditCmd.PersistentFlags().StringVarP(&auditInputLocation, "input", "i", "./models", "relative or absolute input path to the local models directory; when unset, the repo-root models directory is auto-detected")
	auditCmd.PersistentFlags().StringVar(&auditSpreadsheetID, "spreadsheet-id", "", "spreadsheet ID for the integration spreadsheet")
	auditCmd.PersistentFlags().StringVar(&auditSpreadsheetCred, "spreadsheet-cred", "", "base64 encoded credential to download the spreadsheet")
	auditCmd.MarkFlagsRequiredTogether("spreadsheet-id", "spreadsheet-cred")
	auditCmd.PersistentFlags().StringVar(&pathToRegistrantConnDefinition, "registrant-def", "", "path pointing to the registrant connection definition")
	auditCmd.PersistentFlags().StringVar(&pathToRegistrantCredDefinition, "registrant-cred", "", "path pointing to the registrant credential definition")
	auditCmd.MarkFlagsRequiredTogether("registrant-def", "registrant-cred")
	auditCmd.MarkFlagsMutuallyExclusive("spreadsheet-id", "registrant-def")
	auditCmd.MarkFlagsMutuallyExclusive("spreadsheet-cred", "registrant-cred")
	auditCmd.PersistentFlags().StringVarP(&auditModelName, "model", "m", "", "specific model name to audit")
	auditCmd.PersistentFlags().StringVarP(&auditDirectory, "directory", "d", "", "Directory containing the Model and Component CSV files")
	auditCmd.PersistentFlags().StringVar(&auditModelCSV, "model-csv", "", "Path to the models CSV file")
	auditCmd.PersistentFlags().StringVar(&auditComponentCSV, "component-csv", "", "Path to the components CSV file")
	auditCmd.PersistentFlags().StringVar(&auditRelationshipCSV, "relationship-csv", "", "Path to the relationships CSV file")
	auditCmd.MarkFlagsRequiredTogether("model-csv", "component-csv")
	auditCmd.MarkFlagsMutuallyExclusive("spreadsheet-id", "directory", "model-csv")
	auditCmd.PersistentFlags().DurationVar(&auditModelTimeout, "timeout", 5*time.Minute, "Timeout for generating each model (e.g., 5m, 10m, 1h)")
	auditCmd.PersistentFlags().BoolVar(&auditLatestOnly, "latest-only", false, "Only generate/check latest version of each model")
}
