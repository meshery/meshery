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
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"google.golang.org/api/sheets/v4"

	relpkg "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/relationships"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	meshkitUtils "github.com/meshery/meshkit/utils"
)

var (
	system                string
	googleSheetCredential string
	sheetID               string
	modelsOutputPath      string
	imgsOutputPath        string
	models                = []meshkitRegistryUtils.ModelCSV{}
	components            = map[string]map[string][]meshkitRegistryUtils.ComponentCSV{}
	relationships         = []meshkitRegistryUtils.RelationshipCSV{}
	outputFormat          string
	publishDryRun         bool
	publishPrune          bool
	publishModelsDir      string
)

// Example publishing to meshery docs
// cd docs;
// mesheryctl registry publish website $CRED 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw docs/pages/integrations docs/assets/img/integrations -o md

// Example publishing to mesheryio docs
// mesheryctl registry publish website $CRED 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw meshery.io/integrations meshery.io/assets/images/integration -o js

// Example publishing to remove provider docs
// mesheryctl registry publish website $CRED 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw /src/collections/integrations /src/collections/integrations -o mdx

// publishCmd represents the publish command to publish Meshery Models to Websites, Remote Provider
var publishCmd = &cobra.Command{
	Use:   "publish [system] [google-sheet-credential] [sheet-id] [models-output-path] [imgs-output-path]",
	Short: "Publish Meshery Models to Websites or Remote Provider",
	Long: `Publishes metadata about Meshery Models to Websites or Remote Provider, including model and component icons by reading from a Google Spreadsheet and outputting to markdown or json format.

Each non-dry-run publish writes a .published-models.json manifest containing the sorted list of model slugs published by this command. For website -o js and absolute remote-provider paths, the manifest is written in [models-output-path]; for website -o md/mdx and relative remote-provider paths, it is resolved relative to the parent directory (../[models-output-path]).

When --prune is set, only models recorded in .published-models.json that are no longer present in the source spreadsheet are removed (along with their generated icon directories). Hand-authored pages that are not tracked in .published-models.json are preserved. On a first run when .published-models.json does not yet exist, the command seeds the manifest without deleting any existing files; pruning takes effect on subsequent runs. When --prune is omitted, previously tracked models removed from the source remain in .published-models.json so a later --prune run can still remove them.

When --dry-run is set, the command previews the models to add, update, and (with --prune) remove without writing files, deleting directories, or updating .published-models.json.
Find more information at: https://docs.meshery.io/reference/mesheryctl/registry/publish`,
	Example: `
// Publish To System
mesheryctl registry publish [system] [google-sheet-credential] [sheet-id] [models-output-path] [imgs-output-path] -o [output-format]

// Publish To Remote Provider
mesheryctl registry publish remote-provider GoogleCredential GoogleSheetID [repo]/meshmodels/models [repo]/ui/public/img/meshmodels

// Publish To Website
mesheryctl registry publish website GoogleCredential GoogleSheetID [repo]/integrations [repo]/ui/public/img/meshmodels

// Publishing to meshery docs
cd docs;
mesheryctl registry publish website "$CRED" 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw docs/pages/integrations docs/assets/img/integrations -o md

// Publishing to mesheryio site
mesheryctl registry publish website "$CRED" 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw meshery.io/integrations meshery.io/assets/images/integration -o js

// Publishing to any website
mesheryctl registry publish website "$CRED" 1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw path/to/models path/to/icons -o mdx
	`,
	PreRunE: func(cmd *cobra.Command, args []string) error {

		if len(args) != 5 {
			return errors.New(utils.RegistryError("[ system, google sheet credential, sheet-id, models output path, imgs output path] are required\n\nUsage: \nmesheryctl registry publish [system] [google-sheet-credential] [sheet-id] [models-output-path] [imgs-output-path]\nmesheryctl registry publish [system] [google-sheet-credential] [sheet-id] [models-output-path] [imgs-output-path] -o [output-format]\nRun 'mesheryctl registry publish --help'", "publish"))
		}

		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {

		system = args[0]
		googleSheetCredential = args[1]
		sheetID = args[2]
		modelsOutputPath = args[3]
		imgsOutputPath = args[4]

		srv, err := meshkitUtils.NewSheetSRV(googleSheetCredential)
		if err != nil {
			return ErrSheetCredential(err)
		}
		resp, err := srv.Spreadsheets.Get(sheetID).Fields().Do()
		if err != nil || resp == nil || resp.HTTPStatusCode != 200 {
			return errors.New(utils.RegistryError(spreadsheetRequestError(resp, err), "publish"))
		}

		modelCSVHelper := &meshkitRegistryUtils.ModelCSVHelper{}
		componentCSVHelper := &meshkitRegistryUtils.ComponentCSVHelper{}
		url := GoogleSpreadSheetURL + sheetID
		parsedModelsSheet := false

		var dryRunTempDir string
		if publishDryRun {
			dryRunTempDir, err = os.MkdirTemp("", "mesheryctl-publish-dryrun-*")
			if err != nil {
				return ErrPublish(err, system)
			}
			defer func() {
				_ = os.RemoveAll(dryRunTempDir)
			}()
		}

		for _, v := range resp.Sheets {
			switch v.Properties.Title {
			case "Models":
				localModelsCSV := modelCSVFilePath
				sheetURL := url
				if publishDryRun && localModelsCSV == "" {
					localModelsCSV = filepath.Join(dryRunTempDir, "models.csv")
					sheetURL, err = meshkitRegistryUtils.DownloadCSVAndGetDownloadURL(url, localModelsCSV, v.Properties.SheetId)
					if err != nil {
						return ErrPublish(err, system)
					}
				}
				modelCSVHelper, err = meshkitRegistryUtils.NewModelCSVHelper(sheetURL, v.Properties.Title, v.Properties.SheetId, localModelsCSV)
				if err != nil {
					return ErrPublish(err, system)
				}
				err = modelCSVHelper.ParseModelsSheet(true, modelName)
				if err != nil {
					return ErrPublish(err, system)
				}
				parsedModelsSheet = true
			case "Components":
				if publishDryRun {
					continue
				}
				componentCSVHelper, err = meshkitRegistryUtils.NewComponentCSVHelper(url, v.Properties.Title, v.Properties.SheetId, componentCSVFilePath)
				if err != nil {
					return ErrPublish(err, system)
				}
				err = componentCSVHelper.ParseComponentsSheet(modelName)
				if err != nil {
					return ErrPublish(err, system)
				}
			}
		}

		models = modelCSVHelper.Models
		components = componentCSVHelper.Components
		if !publishDryRun && publishUsesRelationships(system, outputFormat) {
			modelsDir := publishModelsDir
			if !cmd.Flags().Changed("models-dir") {
				modelsDir = defaultModelsLocation()
			}
			relationships, err = loadPublishRelationships(modelsDir, modelName)
			if err != nil {
				return ErrPublish(err, system)
			}
		} else {
			relationships = nil
		}

		if publishPrune && !parsedModelsSheet {
			return ErrPublish(fmt.Errorf("refusing to prune: spreadsheet has no %q sheet", "Models"), system)
		}

		switch system {
		case "meshery":
			err = mesherySystem()
		case "remote-provider":
			err = remoteProviderSystem()
		case "website":
			if outputFormat != "md" && outputFormat != "mdx" && outputFormat != "js" {
				return errors.New(utils.RegistryError(fmt.Sprintf("invalid output format: %s", outputFormat), "publish"))
			}
			err = websiteSystem()
		default:
			return ErrPublish(fmt.Errorf("invalid system: %s", system), system)
		}

		if err != nil {
			return ErrPublish(err, system)
		}

		if !publishDryRun {
			err = modelCSVHelper.Cleanup()
			if err != nil {
				return ErrPublish(err, system)
			}

			err = componentCSVHelper.Cleanup()
			if err != nil {
				return ErrPublish(err, system)
			}
		}

		return nil
	},
}

// spreadsheetRequestError builds the error reported when a request to the
// Google Spreadsheet API does not succeed, preserving the underlying cause.
func spreadsheetRequestError(resp *sheets.Spreadsheet, err error) string {
	if err == nil {
		if resp != nil {
			err = fmt.Errorf("HTTP status %d", resp.HTTPStatusCode)
		} else {
			err = fmt.Errorf("empty response")
		}
	}
	return fmt.Sprintf("Request to Google Spreadsheet did not succeed.\n\nReturned error: %s", err.Error())
}

// publishUsesRelationships reports whether the target system and output format
// consume repository relationships during publish.
func publishUsesRelationships(targetSystem, format string) bool {
	return targetSystem == "website" && (format == "md" || format == "js")
}

// loadPublishRelationships loads publishable relationships from the newest
// version of each model in modelsDir so website/docs publishing reads from the
// repository rather than the spreadsheet Relationships tab.
func loadPublishRelationships(modelsDir, modelFilter string) ([]meshkitRegistryUtils.RelationshipCSV, error) {
	if !isDirectory(modelsDir) {
		return nil, fmt.Errorf("models directory %q does not exist or is not a directory; specify the repository models directory with --models-dir", modelsDir)
	}

	records, err := relpkg.LoadLatestCommittedRelationships(modelsDir, modelFilter)
	if err != nil {
		return nil, err
	}

	out := make([]meshkitRegistryUtils.RelationshipCSV, 0, len(records))
	for _, rec := range records {
		if strings.EqualFold(strings.TrimSpace(rec.PublishToRegistry), "false") {
			continue
		}
		out = append(out, rec.ToRelationshipCSV())
	}
	return out, nil
}

// mesherySystem handles publishing to the meshery system target.
// Publishing directly to meshery server via registry publish is currently unsupported.
func mesherySystem() error {
	return fmt.Errorf("publishing directly to system 'meshery' is not supported; use 'remote-provider' or 'website'")
}

// Create models definitions to remote provider path
// and add models icons to image output path
func remoteProviderSystem() error {
	layout, err := resolvePublishLayout("remote-provider", "", modelsOutputPath, imgsOutputPath)
	if err != nil {
		return err
	}
	slugs, err := collectPublishSlugs("remote-provider", models)
	if err != nil {
		return err
	}
	plan, err := buildPublishPlan(layout, slugs, publishPrune)
	if err != nil {
		return err
	}
	if publishDryRun {
		logPublishPlan(plan, publishPrune)
		return nil
	}

	// Construct absolute path to store models
	var modelDir string
	if filepath.IsAbs(modelsOutputPath) {
		modelDir = filepath.Clean(modelsOutputPath)
	} else {
		outputPath, err := filepath.Abs(filepath.Join("../", modelsOutputPath))
		if err != nil {
			return fmt.Errorf("resolving models output path %q: %w", modelsOutputPath, err)
		}
		modelDir = outputPath
	}
	totalModelsPublished := 0
	for _, model := range models {
		registrantComps, ok := components[model.Registrant]
		if !ok {
			utils.Log.Debug("no components found for ", model.Model)
			comps = []meshkitRegistryUtils.ComponentCSV{}
		} else {
			comps, ok = registrantComps[model.Model]
			if !ok {
				utils.Log.Debug("no components found for ", model.Model)
				comps = []meshkitRegistryUtils.ComponentCSV{}
			}
		}

		err := utils.GenerateIcons(model, comps, imgsOutputPath)
		if err != nil {
			utils.Log.Debug(utils.ErrGeneratingIcons(err, imgsOutputPath))
			utils.Log.Fatalf("Error generating icons for model %s: %v", model.Model, err.Error())
		}

		_, _, err = WriteModelDefToFileSystem(&model, "", modelDir)
		if err != nil {
			return ErrGenerateModel(err, model.Model)
		}
		totalModelsPublished++
	}
	utils.Log.Info("Total model published: ", totalModelsPublished)
	return finalizePublishState(layout, plan, publishPrune)
}

func websiteSystem() error {
	layout, err := resolvePublishLayout("website", outputFormat, modelsOutputPath, imgsOutputPath)
	if err != nil {
		return err
	}
	slugs, err := collectPublishSlugs("website", models)
	if err != nil {
		return err
	}
	plan, err := buildPublishPlan(layout, slugs, publishPrune)
	if err != nil {
		return err
	}
	if publishDryRun {
		logPublishPlan(plan, publishPrune)
		return nil
	}

	relationshipMap := make(map[string][]meshkitRegistryUtils.RelationshipCSV)
	for _, rel := range relationships {
		relationshipMap[rel.Model] = append(relationshipMap[rel.Model], rel)
	}
	docsJSON := "const data = ["
	for _, model := range models {
		registrantComps, ok := components[model.Registrant]
		if !ok {
			utils.Log.Debug("no components found for ", model.Model)
			comps = []meshkitRegistryUtils.ComponentCSV{}
		} else {
			comps, ok = registrantComps[model.Model]
			if !ok {
				utils.Log.Debug("no components found for ", model.Model)
				comps = []meshkitRegistryUtils.ComponentCSV{}
			}
		}

		relnships, ok := relationshipMap[model.Model]
		if !ok || len(relnships) == 0 {
			utils.Log.Debug("no relationships found for ", model.Model)
			relnships = []meshkitRegistryUtils.RelationshipCSV{}
		}
		switch outputFormat {
		case "mdx":
			err := utils.GenerateMDXStyleDocs(model, comps, modelsOutputPath, imgsOutputPath) // creates mdx file
			if err != nil {
				utils.Log.Fatalf("Error generating remote provider docs for model %s: %v", model.Model, err.Error())
			}
		case "md":
			err := utils.GenerateMDStyleDocs(model, comps, relnships, modelsOutputPath, imgsOutputPath) // creates md file
			if err != nil {
				utils.Log.Fatalf("Error generating meshery docs for model %s: %v\n", model.Model, err.Error())
			}
		case "js":
			docsJSON, err = utils.GenerateJSStyleDocs(model, docsJSON, comps, relnships, modelsOutputPath, imgsOutputPath) // json file
			if err != nil {
				utils.Log.Fatalf("Error generating mesheryio docs for model %s: %v\n", model.Model, err.Error())
			}
		}

	}

	if outputFormat == "js" {
		docsJSON = strings.TrimSuffix(docsJSON, ",")
		docsJSON += "]; export default data"
		mOut, _ := filepath.Abs(filepath.Join(modelsOutputPath, "data.js"))
		if err := meshkitUtils.WriteToFile(mOut, docsJSON); err != nil {
			return err
		}
	}

	return finalizePublishState(layout, plan, publishPrune)
}

func init() {
	// these flags are making the command too long. So currently using args instead of flags @theBeginner86

	// publishCmd.Flags().StringVarP(&system, "system", "s", "", "system to publish to")
	// publishCmd.Flags().StringVarP(&googleSheetCredential, "google-sheet-credential", "g", "", "google sheet credential")
	// publishCmd.Flags().StringVarP(&sheetID, "sheet-id", "i", "", "sheet id")
	// publishCmd.Flags().StringVarP(&modelsOutputPath, "models-output-path", "m", "", "models output path")
	// publishCmd.Flags().StringVarP(&imgsOutputPath, "imgs-output-path", "p", "", "images output path")

	publishCmd.Flags().StringVarP(&outputFormat, "output-format", "o", "", "output format [md | mdx | js]")
	publishCmd.Flags().BoolVar(&publishDryRun, "dry-run", false, "preview models to add, update, and remove without writing or deleting files")
	publishCmd.Flags().BoolVar(&publishPrune, "prune", false, "delete previously published model pages and icons that are no longer in the source data")
	publishCmd.Flags().StringVar(&publishModelsDir, "models-dir", "", "path to the repository models directory used to load relationships (default: auto-detected repo models directory)")

	// publishCmd.MarkFlagRequired("system")
	// publishCmd.MarkFlagRequired("google-sheet-credential")
	// publishCmd.MarkFlagRequired("sheet-id")
	// publishCmd.MarkFlagRequired("models-output-path")
	// publishCmd.MarkFlagRequired("imgs-output-path")
}

func WriteModelDefToFileSystem(model *meshkitRegistryUtils.ModelCSV, version string, location string) (string, *model.ModelDefinition, error) {
	modelDef := model.CreateModelDefinition(version, defVersion)
	modelDefPath := filepath.Join(location, modelDef.Name)
	err := modelDef.WriteModelDefinition(modelDefPath+"/model.json", "json")
	if err != nil {
		return "", nil, err
	}

	return modelDefPath, &modelDef, nil
}
