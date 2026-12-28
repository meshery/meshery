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
	"context"
	// "bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	mutils "github.com/meshery/meshkit/utils"
	"github.com/meshery/meshkit/utils/store"
	comp "github.com/meshery/schemas/models/v1beta3/component"
	"github.com/sirupsen/logrus"

	"github.com/spf13/cobra"
)

var (
	modelLocation            string
	logFile                  *os.File
	sheetGID                 int64
	totalAggregateComponents int
	logDirPath               = filepath.Join(mutils.GetHome(), ".meshery", "logs", "registry")

	syncRelationships      bool
	exportRelationshipsCSV string
	relationshipsCSVPath   string
	updateDryRun           bool
)

// This command updates component metadata from a Google Spreadsheet and can export
// or sync committed relationship definitions from models/ back into the Relationships tab.
// See meshkit's registry.ComponentCSV for the component values fetched.
var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "Update the registry with latest data.",
	Long: `Updates component metadata (SVGs, shapes, styles and other) from a Google Spreadsheet, and can export or sync committed relationship definitions from models/ back into the Relationships tab.
Find more information at: https://docs.meshery.io/reference/mesheryctl/registry/update`,
	Example: `
// Update models from Meshery Integration Spreadsheet
mesheryctl registry update --spreadsheet-id [id] --spreadsheet-cred "$CRED" -i [path to the directory containing models].

// Updating models in the meshery/meshery repository based on the spreadsheet
mesheryctl registry update --spreadsheet-id 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw --spreadsheet-cred "$CRED"

// Updating models and syncing committed relationship definitions into the spreadsheet
mesheryctl registry update --spreadsheet-id 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw --spreadsheet-cred "$CRED" --sync-relationships

// Exporting committed relationship definitions to CSV locally without spreadsheet credentials
mesheryctl registry update --export-relationships-csv /tmp/relationships.csv -i ./models

// Updating models in the meshery/meshery repository based on flag
mesheryctl registry update --spreadsheet-id 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw --spreadsheet-cred "$CRED" --model "[model-name]"
	`,
	// registry update selects a model with --model and takes no positional
	// arguments. Without this, `registry update my-model` would run the full
	// update and silently ignore my-model.
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s) %q: registry update takes no arguments; select a model with --model", args))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {

		err := os.MkdirAll(logDirPath, 0755)
		if err != nil {
			return ErrUpdateRegistry(err, modelLocation)
		}
		utils.Log.SetLevel(logrus.DebugLevel)
		logFilePath := filepath.Join(logDirPath, "registry-update")
		logFile, err = os.Create(logFilePath)
		if err != nil {
			return ErrUpdateRegistry(err, modelLocation)
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		defer closeUpdateLogFile()

		// When the user did not pass --input explicitly, auto-detect the
		// repo-root models directory so the command works whether it is run
		// from the repository root (the documented prerequisite) or from a
		// subdirectory such as mesheryctl/.
		if !cmd.Flags().Changed("input") {
			modelLocation = defaultModelsLocation()
		}

		ctx := context.Background()
		if cmd != nil && cmd.Context() != nil {
			ctx = cmd.Context()
		}
		cwd, _ := os.Getwd()
		resolvedModelsDir := resolveOutputLocation(cwd, modelLocation)
		hasSpreadsheet := spreadsheeetID != "" || spreadsheeetCred != ""
		hasRelCSV := strings.TrimSpace(relationshipsCSVPath) != ""
		hasExportCSV := strings.TrimSpace(exportRelationshipsCSV) != ""

		if hasRelCSV && hasSpreadsheet {
			return utils.ErrInvalidArgument(fmt.Errorf("--relationships-csv cannot be used with --spreadsheet-id or --spreadsheet-cred; omit spreadsheet flags to deduplicate locally against the CSV"))
		}
		if syncRelationships && !updateDryRun && !hasSpreadsheet {
			return ErrUpdateRegistry(fmt.Errorf("--spreadsheet-id and --spreadsheet-cred are required when --sync-relationships is set; pass --dry-run or omit --sync-relationships when exporting CSV offline"), modelLocation)
		}
		if hasRelCSV && !hasExportCSV && (!syncRelationships || !updateDryRun) {
			return utils.ErrInvalidArgument(fmt.Errorf("--relationships-csv requires --export-relationships-csv or --sync-relationships --dry-run"))
		}
		if hasRelCSV && hasExportCSV {
			if err := validateDistinctRelationshipCSVPaths(relationshipsCSVPath, exportRelationshipsCSV); err != nil {
				return err
			}
		}

		if !hasSpreadsheet && (hasExportCSV || (syncRelationships && updateDryRun)) {
			_, err := SyncCommittedRelationships(ctx, relationshipSyncOptions{
				ModelsDir:              resolvedModelsDir,
				ModelFilter:            modelName,
				RelationshipsCSVPath:   relationshipsCSVPath,
				ExportRelationshipsCSV: exportRelationshipsCSV,
				SyncToSheet:            syncRelationships,
				DryRun:                 updateDryRun,
			})
			return err
		}

		srv, err := mutils.NewSheetSRV(spreadsheeetCred)
		if err != nil {
			return ErrUpdateRegistry(err, modelLocation)
		}
		resp, err := srv.Spreadsheets.Get(spreadsheeetID).Fields().Do()
		if err != nil || resp == nil || resp.HTTPStatusCode != 200 {
			if err == nil {
				if resp != nil {
					err = fmt.Errorf("request to Google Spreadsheet returned HTTP status %d", resp.HTTPStatusCode)
				} else {
					err = fmt.Errorf("request to Google Spreadsheet returned empty response")
				}
			}
			return ErrUpdateRegistry(err, modelLocation)
		}

		sheetGID = GetSheetIDFromTitle(resp, "Components")

		if (syncRelationships || hasExportCSV) && GetSheetIDFromTitle(resp, relationshipsSheetTitle) < 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("spreadsheet is missing the required %q tab", relationshipsSheetTitle))
		}

		var sheetIndex *relationshipSheetIndex
		if syncRelationships || hasExportCSV {
			sheetIndex, err = loadExistingRelationshipsFromSheet(ctx, srv, spreadsheeetID, modelName)
			if err != nil {
				return err
			}
			if syncRelationships {
				if err := validateRelationshipSheetIndex(sheetIndex, resolvedModelsDir); err != nil {
					return err
				}
			}
		}

		if updateDryRun {
			if utils.Log != nil {
				utils.Log.Info("Dry-run mode: skipping component updates on disk and Google Spreadsheet writes")
			}
		} else {
			err = InvokeCompUpdate()
			if err != nil {
				utils.Log.Error(err)
				return err
			}
		}

		if syncRelationships || hasExportCSV {
			_, err = SyncCommittedRelationships(ctx, relationshipSyncOptions{
				ModelsDir:              resolvedModelsDir,
				ModelFilter:            modelName,
				SpreadsheetID:          spreadsheeetID,
				ExportRelationshipsCSV: exportRelationshipsCSV,
				SyncToSheet:            syncRelationships,
				DryRun:                 updateDryRun,
				SheetsService:          srv,
				SheetIndex:             sheetIndex,
			})
			if err != nil {
				return err
			}
		}

		return nil
	},
}
var (
	ExcludeDirs = []string{"relationships", "policies"}
)

type compUpdateTracker struct {
	totalComps        int
	totalCompsUpdated int
	version           string
}

func InvokeCompUpdate() (err error) {
	if logFile != nil && utils.Log != nil {
		utils.Log.UpdateLogOutput(logFile)
	}

	defer func() {
		closeUpdateLogFile()

		if err == nil && utils.Log != nil {
			// Additionally log the summary to the terminal
			utils.Log.Info(fmt.Sprintf("Updated %d models and %d components", totalAggregateModel, totalAggregateComponents))
			utils.Log.Info("refer ", logDirPath, " for detailed registry update logs")
		}

		totalAggregateModel = 0
		totalAggregateComponents = 0
	}()
	modelToCompUpdateTracker := store.NewGenericThreadSafeStore[[]compUpdateTracker]()
	updatedCompPaths := map[string]map[string]bool{}

	url := GoogleSpreadSheetURL + spreadsheeetID

	componentCSVHelper, err := meshkitRegistryUtils.NewComponentCSVHelper(url, "Components", sheetGID, componentCSVFilePath)
	if err != nil {
		return err
	}

	err = componentCSVHelper.ParseComponentsSheet(modelName)
	if err != nil {
		err = ErrUpdateRegistry(err, modelLocation)
		return err
	}

	if utils.Log != nil {
		utils.Log.Info("Total Registrants: ", len(componentCSVHelper.Components))
	}

	// Since component update doesn't take long skip doing it concurrently
	// weightedSem := semaphore.NewWeighted(20)
	pwd, _ := os.Getwd()

	// var wg sync.WaitGroup
	for registrant, model := range componentCSVHelper.Components {
		if registrant == "" {
			continue
		}

		// Iterate all models
		for modelName, components := range model {
			modelPath := filepath.Join(pwd, modelLocation, modelName)
			utils.Log.Info("Starting to update components of model ", modelName)

			modelContents, err := os.ReadDir(modelPath)
			if err != nil {
				err = ErrUpdateModel(err, modelName)
				utils.Log.Error(err)
				continue
			}

			// Iterate over all content inside model
			// Comps, relationships, policies
			compUpdateArray := []compUpdateTracker{}
			for _, content := range modelContents {
				availableComponentsPerModelPerVersion := 0

				if content.IsDir() {
					if mutils.FindIndexInSlice(content.Name(), ExcludeDirs) != -1 {
						continue
					}

					// A model can have components with multiple versions
					versionPath := filepath.Join(modelPath, content.Name(), "v1.0.0") // remove the hard coded definition version, add just for testing
					entries, err := os.ReadDir(filepath.Join(versionPath, "components"))
					if err != nil {
						utils.Log.Error(ErrUpdateModel(err, modelName))
						continue
					}
					for _, entry := range entries {
						if !entry.IsDir() && filepath.Ext(entry.Name()) == ".json" {
							availableComponentsPerModelPerVersion++
						}
					}

					utils.Log.Info("Updating component of model ", modelName, " with version: ", content.Name())

					if updatedCompPaths[versionPath] == nil {
						updatedCompPaths[versionPath] = map[string]bool{}
					}
					for _, component := range components {
						compPath := filepath.Join(versionPath, "components", fmt.Sprintf("%s.json", component.Component))
						componentByte, err := os.ReadFile(compPath)
						if err != nil {
							utils.Log.Error(ErrUpdateComponent(err, modelName, component.Component))
							continue
						}
						componentDef := comp.ComponentDefinition{}
						err = json.Unmarshal(componentByte, &componentDef)
						if err != nil {
							utils.Log.Error(ErrUpdateComponent(err, modelName, component.Component))
							continue
						}

						err = component.UpdateCompDefinition(&componentDef)
						if err != nil {
							utils.Log.Error(ErrUpdateComponent(err, modelName, component.Component))
							continue
						}

						utils.Log.Infof("Updating genealogy for component %s...", component.Component)
						componentDef.Metadata.Genealogy = component.Genealogy

						_, err = os.Stat(compPath)

						if err != nil {
							utils.Log.Error(err)
							continue
						}

						err = mutils.WriteJSONToFile[comp.ComponentDefinition](compPath, componentDef)
						if err != nil {
							utils.Log.Error(err)
							continue
						}
						updatedCompPaths[versionPath][compPath] = true
					}

					compUpdateArray = append(compUpdateArray, compUpdateTracker{
						totalComps:        availableComponentsPerModelPerVersion,
						totalCompsUpdated: len(updatedCompPaths[versionPath]),
						version:           content.Name(),
					})
				}
			}
			modelToCompUpdateTracker.Set(modelName, compUpdateArray)
			utils.Log.Info("\n")
		}

	}
	logModelUpdateSummary(modelToCompUpdateTracker)
	return nil
}

func logModelUpdateSummary(modelToCompUpdateTracker *store.GenerticThreadSafeStore[[]compUpdateTracker]) {
	values := modelToCompUpdateTracker.GetAllPairs()
	for key, val := range values { // once per model
		modelUpdated := false
		for _, value := range val { // once per version
			utils.Log.Info(fmt.Sprintf("For model %s-%s, updated %d out of %d components.", key, value.version, value.totalCompsUpdated, value.totalComps))
			totalAggregateComponents += value.totalCompsUpdated
			if value.totalCompsUpdated > 0 {
				modelUpdated = true
			}
		}
		if modelUpdated {
			totalAggregateModel++
		}
	}

	utils.Log.Info(fmt.Sprintf("For %d models updated %d components", totalAggregateModel, totalAggregateComponents))
}

func closeUpdateLogFile() {
	if logFile != nil {
		_ = logFile.Close()
		logFile = nil
		if utils.Log != nil {
			utils.Log.UpdateLogOutput(os.Stdout)
		}
	}
}

func init() {
	updateCmd.PersistentFlags().StringVarP(&modelLocation, "input", "i", "./models", "relative or absolute input path to the models directory; when unset, the repo-root models directory is auto-detected (models from the repo root, ../models from a subdirectory)")
	// NOTE: `input` is intentionally not marked required - it has a default and is
	// auto-detected in RunE. A prior version called MarkPersistentFlagRequired("path")
	// here, which silently no-op'd (the flag is named `input`, not `path`, and the
	// returned error was discarded), so the requirement never took effect. See #18633.

	updateCmd.PersistentFlags().StringVar(&spreadsheeetID, "spreadsheet-id", "", "spreadsheet ID for the integration spreadsheet")
	updateCmd.PersistentFlags().StringVar(&spreadsheeetCred, "spreadsheet-cred", "", "base64 encoded credential to download the spreadsheet")
	updateCmd.PersistentFlags().StringVarP(&modelName, "model", "m", "", "specific model name to be generated")
	updateCmd.PersistentFlags().BoolVar(&syncRelationships, "sync-relationships", false, "sync committed relationship definitions from the models directory into the Relationships tab of the Google Spreadsheet")
	updateCmd.PersistentFlags().StringVar(&exportRelationshipsCSV, "export-relationships-csv", "", "export committed relationship definitions to a CSV file (works without spreadsheet credentials)")
	updateCmd.PersistentFlags().StringVar(&relationshipsCSVPath, "relationships-csv", "", "path to an existing Relationships CSV file to deduplicate against during offline --export-relationships-csv or --sync-relationships --dry-run (cannot be used with --spreadsheet-id/--spreadsheet-cred)")
	updateCmd.PersistentFlags().BoolVar(&updateDryRun, "dry-run", false, "preview relationship sync actions without modifying component files or the Google Spreadsheet")

	updateCmd.MarkFlagsRequiredTogether("spreadsheet-id", "spreadsheet-cred")

}
