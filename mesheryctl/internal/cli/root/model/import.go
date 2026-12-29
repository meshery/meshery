package model

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"

	// this import will be kept during the /api/meshmodels deprecation window
	// https://github.com/meshery/schemas/blob/1ff443e239d14d2a4415e4dca2bdfa4e306b52e2/build/lib/config.js#L116
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/encoding"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	meshkitutils "github.com/meshery/meshkit/utils"
	schemav1beta1 "github.com/meshery/schemas/models/v1beta1"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type cmdModelImportFlags struct {
	OutputFormat string `json:"output-format" validate:"omitempty,oneof=json"`
	File         string `json:"file" validate:"omitempty,dirpath|filepath|url"`
}

var modelImportFlags cmdModelImportFlags

var importModelCmd = &cobra.Command{
	Use:   "import",
	Short: "Import models",
	Long: `Import models by specifying the directory, file, or URL. You can also provide a template JSON file and registrant name
Use --output-format json for a single registration summary. Any registration failure results in a nonzero exit after the summary is printed.
Find more information at: https://docs.meshery.io/reference/mesheryctl/model/import`,
	Example: `
// Import model
mesheryctl model import --file [URI]
 
// Import model from a URL to a meshery model
mesheryctl model import --file [URL]

// Import model from an OCI artifact
mesheryctl model import --file [OCI]

// Import model from a tar.gz file
mesheryctl model import --file [path-to-model.tar.gz]

// Import model from a path
mesheryctl model import --file [path-to-model]

// Import model using CSV files
mesheryctl model import --file [path-to-csv-directory]

// Print the registration summary as JSON
mesheryctl model import --file ./model.tar.gz --output-format json
	`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		modelImportFlags.File = strings.TrimSpace(modelImportFlags.File)
		modelImportFlags.OutputFormat = strings.ToLower(strings.TrimSpace(modelImportFlags.OutputFormat))
		return mesheryctlflags.ValidateCmdFlags(cmd, &modelImportFlags)
	},
	Args: func(cmd *cobra.Command, args []string) error {
		modelImportFlags.File = strings.TrimSpace(modelImportFlags.File)
		fileFlagSet := cmd.Flags().Changed("file")
		if (fileFlagSet || modelImportFlags.File != "") && len(args) > 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("cannot specify both a positional argument and the --file flag\n\n%s", errImportUsageMsg))
		}
		if fileFlagSet && modelImportFlags.File == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("file path cannot be empty\n\n%s", errImportUsageMsg))
		}
		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments\n\n%s", errImportUsageMsg))
		}
		if len(args) == 1 {
			args[0] = strings.TrimSpace(args[0])
			if args[0] == "" {
				return utils.ErrInvalidArgument(fmt.Errorf("either --file [ file | filepath | URL ] or an argument must be specified\n\n%s", errImportUsageMsg))
			}
		} else if modelImportFlags.File == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("either --file [ file | filepath | URL ] or an argument must be specified\n\n%s", errImportUsageMsg))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		path := modelImportFlags.File
		// If file flag is not provided, use the argument as the path. Trim
		// here too so the run path does not depend on Args normalizing the
		// argument slice in place.
		if path == "" {
			path = strings.TrimSpace(args[0])
		}

		var jsonOut io.Writer
		if modelImportFlags.OutputFormat == "json" {
			jsonOut = cmd.OutOrStdout()
		}

		if utils.IsValidUrl(path) {
			return registerModel(nil, nil, nil, "", "urlImport", path, "", true, jsonOut)
		}

		hasCSVs := hasCSVs(path)

		if hasCSVs {
			modelcsvpath, componentcsvpath, relationshipcsvpath, err := meshkitRegistryUtils.GetCsv(path)
			if err != nil {
				return err
			} else {
				modelData, err := os.ReadFile(modelcsvpath)
				if err != nil {
					return utils.ErrFileRead(err)
				}
				componentData, err := os.ReadFile(componentcsvpath)
				if err != nil {
					return utils.ErrFileRead(err)
				}
				relationshipData, err := os.ReadFile(relationshipcsvpath)
				if err != nil {
					return utils.ErrFileRead(err)
				}
				err = registerModel(modelData, componentData, relationshipData, "model.csv", "csv", "", "", true, jsonOut)
				if err != nil || jsonOut != nil {
					return err
				}
				locationForModel := utils.MesheryFolder + "/models"
				utils.Log.Info("Model can be accessed from ", locationForModel)
				locationForLogs := utils.MesheryFolder + "/logs/registry"
				utils.Log.Info("Logs for the csv generation can be accessed ", locationForLogs)
				return nil
			}
		}

		// if directory doesn't have CSVs, then process it as a meshery model
		info, err := os.Stat(path)
		if err != nil {
			return utils.ErrFileRead(err)
		}

		var tarData []byte
		var fileName string

		if info.IsDir() {
			var buf bytes.Buffer
			err = meshkitutils.Compress(path, &buf)
			if err != nil {
				return err
			}
			tarData = buf.Bytes()
			fileName = filepath.Base(path) + ".tar.gz"
		} else {
			fileData, err := os.ReadFile(path)
			if err != nil {
				return utils.ErrFileRead(err)
			}
			tarData = fileData
			fileName = filepath.Base(path)
		}

		err = registerModel(tarData, nil, nil, fileName, "file", "", "", true, jsonOut)
		if err != nil {
			return err
		}
		return nil
	},
}

func hasCSVs(path string) bool {
	files, err := os.ReadDir(path)
	if err != nil {
		return false
	}

	for _, f := range files {
		if !f.IsDir() && strings.EqualFold(filepath.Ext(f.Name()), ".csv") {
			return true
		}
	}
	return false
}

func registerModel(data []byte, componentData []byte, relationshipData []byte, filename string, dataType string, sourceURI string, selectedModel string, register bool, jsonOut io.Writer) error {
	urlPath := "api/registry/register"
	var importRequest schemav1beta1.ImportRequest
	importRequest.UploadType = dataType
	switch dataType {
	case "csv":
		importRequest.ImportBody.ModelCsv = "data:text/csv;base64," + base64.StdEncoding.EncodeToString(data)
		importRequest.ImportBody.ComponentCsv = "data:text/csv;base64," + base64.StdEncoding.EncodeToString(componentData)
		importRequest.ImportBody.RelationshipCSV = "data:text/csv;base64," + base64.StdEncoding.EncodeToString(relationshipData)
		importRequest.ImportBody.Model.Model = strings.TrimSpace(selectedModel)
	case "file":
		importRequest.ImportBody.ModelFile = data
	default:
		if data != nil {
			err := encoding.Unmarshal(data, &importRequest.ImportBody.Model)
			if err != nil {
				return utils.ErrUnmarshal(err)
			}
		}
	}
	importRequest.ImportBody.Url = sourceURI
	importRequest.ImportBody.FileName = filename
	importRequest.Register = register
	requestBody, err := json.Marshal(importRequest)
	if err != nil {
		return utils.ErrMarshal(err)
	}

	headers := map[string]string{
		"Content-Type": "application/json",
	}

	req, err := api.Add(urlPath, bytes.NewReader(requestBody), headers)
	if err != nil {
		return err
	}

	if !register {
		// With registration skipped, the server generates the model and
		// answers with an empty body, so there is no registry summary to read.
		_ = req.Body.Close()
		utils.Log.Info("Model generated, registration skipped")
		return nil
	}

	response, err := api.GenerateDataFromBodyResponse[models.RegistryAPIResponse](req)
	if err != nil {
		return err
	}

	if jsonOut == nil {
		displayEntities(response)
	} else {
		if err := json.NewEncoder(jsonOut).Encode(newImportSummary(response)); err != nil {
			return utils.ErrMarshal(err)
		}
		if count := response.EntityCount.TotalErrCount; count != 0 {
			return utils.ErrModelRegistration(count)
		}
	}

	if len(response.EntityTypeSummary.SuccessfulModels) == 0 {
		return utils.ErrInvalidModel()
	}

	return nil
}

func displayEntities(response *models.RegistryAPIResponse) {
	displaySummary(response)
	ok := displayEmptyModel(response)
	if !ok {
		return
	}
	displayEntitiesIfModel(response)
}
func displayEmptyModel(response *models.RegistryAPIResponse) bool {
	if len(response.ModelName) != 0 && response.EntityCount.CompCount == 0 && response.EntityCount.RelCount == 0 {
		if response.EntityCount.TotalErrCount == 0 {
			return false
		}
	}
	return true
}

// TO check the case if we were never able to read the file at first place
func hasExtension(name string) bool {
	extension := filepath.Ext(name)
	return extension != ""
}

func displayEntitiesIfModel(response *models.RegistryAPIResponse) {
	var modelsWithoutExtension []string
	var modelsWithExtension []string

	// Separate models into those with and without extensions
	for _, model := range response.ModelName {
		if model != "" {
			if hasExtension(model) {
				modelsWithExtension = append(modelsWithExtension, model)
			} else {
				modelsWithoutExtension = append(modelsWithoutExtension, model)
			}
		}
	}

	// Function to display models and their components, relationships, and entities
	displayModelInfo := func(model string, hasExtension bool) {
		if !hasExtension {
			boldModel := utils.BoldString("MODEL")
			utils.Log.Infof("\n%s: %s", boldModel, model)
		}
		displaySuccessfulComponents(response, model)
		displaySuccessfulRelationships(response, model)
		displayUnsuccessfulEntities(response, model)
	}

	for _, model := range modelsWithoutExtension {
		displayModelInfo(model, false)
	}
	for _, model := range modelsWithExtension {
		displayModelInfo(model, true)
	}
}

func displaySuccessfulComponents(response *models.RegistryAPIResponse, modelName string) {
	if len(response.EntityTypeSummary.SuccessfulComponents) > 0 {
		header := []string{"Component", "Version"}
		rows := [][]string{}

		for _, comp := range response.EntityTypeSummary.SuccessfulComponents {
			displayName, _ := comp["DisplayName"].(string)
			modelDisplayName, _ := comp["Model"].(string)
			modelVersion, _ := comp["Version"].(string)
			if modelDisplayName == modelName {
				rows = append(rows, []string{displayName, modelVersion})

			}
		}
		if len(rows) > 0 {
			fmt.Println("")
			utils.PrintToTable(header, rows, nil)
		}
	}
}
func displaySuccessfulRelationships(response *models.RegistryAPIResponse, model string) {
	if len(response.EntityTypeSummary.SuccessfulRelationships) > 0 {
		header := []string{"From", "To"}
		seen := make(map[string]bool)
		relationshipMap := make(map[string][][]string)

		for _, rel := range response.EntityTypeSummary.SuccessfulRelationships {
			kind, okKind := rel["Kind"].(string)
			subtype, okSubtype := rel["Subtype"].(string)
			relationshipType, okRelType := rel["RelationshipType"].(string)
			modelName, okModel := rel["Model"].(string)
			if !okKind || !okSubtype || !okRelType || !okModel {
				continue
			}
			if modelName != model {
				continue
			}
			selectors, ok := rel["Selectors"].([]interface{})
			if !ok {
				continue
			}
			for _, selector := range selectors {
				selectorMap, ok := selector.(map[string]interface{})
				if !ok {
					continue
				}
				allow, ok := selectorMap["allow"].(map[string]interface{})
				if !ok {
					continue
				}
				from, okFrom := allow["from"].([]interface{})
				to, okTo := allow["to"].([]interface{})
				if !okFrom || len(from) == 0 || !okTo || len(to) == 0 {
					continue
				}
				fromMap, okFromMap := from[0].(map[string]interface{})
				toMap, okToMap := to[0].(map[string]interface{})
				if !okFromMap || !okToMap {
					continue
				}
				fromKind, _ := fromMap["kind"].(string)
				toKind, _ := toMap["kind"].(string)
				fromComponent := strings.TrimSpace(fromKind)
				toComponent := strings.TrimSpace(toKind)
				if fromComponent == "" || toComponent == "" {
					continue
				}
				key := fmt.Sprintf("%s/%s/%s", kind, subtype, relationshipType)
				if seen[key+fromComponent+toComponent] {
					continue
				}
				seen[key+fromComponent+toComponent] = true
				relationshipMap[key] = append(relationshipMap[key], []string{fromComponent, toComponent})
			}
		}
		for key, rows := range relationshipMap {
			if len(rows) > 0 {
				fmt.Println("")
				boldRelationships := utils.BoldString("RELATIONSHIP:")
				if len(rows) > 1 {
					boldRelationships = utils.BoldString("RELATIONSHIPS:")
				}
				parts := strings.Split(key, "/")
				var k, st, rt string
				if len(parts) > 0 {
					k = parts[0]
				}
				if len(parts) > 1 {
					st = parts[1]
				}
				if len(parts) > 2 {
					rt = parts[2]
				}
				utils.Log.Infof("  %s Kind of %s, sub type %s and type %s", boldRelationships, k, st, rt)
				utils.PrintToTable(header, rows, nil)
			}
		}
	}
}

func displayUnsuccessfulEntities(response *models.RegistryAPIResponse, modelName string) {
	if len(response.EntityTypeSummary.UnsuccessfulEntityNameWithError) > 0 {
		for _, entity := range response.EntityTypeSummary.UnsuccessfulEntityNameWithError {
			entityMap, err := meshkitutils.Cast[map[string]interface{}](entity)
			if err != nil {
				utils.Log.Error(err)
				continue
			}

			names, err := meshkitutils.Cast[[]interface{}](entityMap["name"])
			if err != nil {
				utils.Log.Error(err)
				continue
			}

			entityTypes, err := meshkitutils.Cast[[]interface{}](entityMap["entityType"])
			if err != nil {
				utils.Log.Error(err)
				continue
			}

			errorDetails, err := meshkitutils.Cast[map[string]interface{}](entityMap["error"])
			if err != nil || len(errorDetails) == 0 {
				utils.Log.Error(err)
				continue
			}

			longDescription := buildDescription(errorDetails["LongDescription"], "LongDescription")
			probableCause := buildDescriptionList(errorDetails["ProbableCause"], "ProbableCause")
			suggestedRemediation := buildDescriptionList(errorDetails["SuggestedRemediation"], "SuggestedRemediation")

			EntityTypeLine := buildEntityTypeLine(names, entityTypes, longDescription, probableCause, suggestedRemediation, modelName)
			if EntityTypeLine != "" {
				fmt.Println("")
				utils.Log.Infof("  %s: Import did not occur for%s error: \n  %s", utils.BoldString("ERROR"), EntityTypeLine, longDescription)
			}

		}
	}
}

func buildDescription(descriptionInterface interface{}, descriptionType string) string {
	descriptionSlice, ok := descriptionInterface.([]interface{})
	if !ok {
		utils.Log.Infof("Type assertion to []interface{} failed for %s: %v (type %T)", descriptionType, descriptionInterface, descriptionInterface)
		return ""
	}

	var description string
	for _, item := range descriptionSlice {
		str, ok := item.(string)
		if !ok {
			utils.Log.Infof("Item in %s is not a string: %v (type %T)", descriptionType, item, item)
			continue
		}
		description += str + " "
	}

	return strings.TrimSpace(description)
}

func buildDescriptionList(descriptionInterface interface{}, descriptionType string) string {
	descriptionSlice, ok := descriptionInterface.([]interface{})
	if !ok {
		utils.Log.Infof("Type assertion to []interface{} failed for %s: %v (type %T)", descriptionType, descriptionInterface, descriptionInterface)
		return ""
	}

	var descriptionList string
	for _, item := range descriptionSlice {
		str, ok := item.(string)
		if !ok {
			utils.Log.Infof("Item in %s is not a string: %v (type %T)", descriptionType, item, item)
			continue
		}
		descriptionList += fmt.Sprintf("  - %s\n", str)
	}

	return strings.TrimSpace(descriptionList)
}

func buildEntityTypeLine(names, entityTypes []interface{}, longDescription, probableCause, suggestedRemediation, modelName string) string {
	compCount, relCount := 0, 0
	EntityTypeLine := ""
	for i, name := range names {
		entityType := ""
		if i < len(entityTypes) {
			if et, ok := entityTypes[i].(string); ok {
				entityType = et
			}
		}
		entityType = strings.ToLower(entityType)
		nameStr, ok := name.(string)
		if !ok {
			continue
		}
		if modelName != "" {
			if modelName != nameStr {
				continue
			}
		} else if modelName == "" {
			if entityType != "unknown" {
				continue
			}
		}
		switch entityType {
		case "unknown":
			utils.Log.Infof("\n%s: Error encountered while importing model %s: \n    %s\n\n    Ensure that you are importing an existing model.\n    Create a new model to import or find an existing model in the Meshery \x1b]8;;https://meshery.io/catalog/models\x1b\\catalog\x1b]8;;\x1b\\.", utils.BoldString("ERROR"), nameStr, longDescription)
			if probableCause != "" {
				utils.Log.Infof("\n  %s:\n  %s", utils.BoldString("PROBABLE CAUSE"), probableCause)
			}
			if suggestedRemediation != "" {
				utils.Log.Infof("\n  %s:\n  %s", utils.BoldString("SUGGESTED REMEDIATION"), suggestedRemediation)
			}
		case "component":
			compCount++
		case "relationship":
			relCount++
		}

	}
	if compCount > 0 {
		word := "entity"
		if compCount > 1 {
			word = "entities"
		}
		msg := fmt.Sprintf(" %d %s of type component", compCount, word)
		EntityTypeLine = msg
	}
	if compCount > 0 && relCount > 0 {
		EntityTypeLine = fmt.Sprintf("%s and", EntityTypeLine)
	}
	if relCount > 0 {
		word := "entity"
		if relCount > 1 {
			word = "entities"
		}
		msg := fmt.Sprintf(" %d %s of type relationship", relCount, word)
		EntityTypeLine = fmt.Sprintf("%s%s", EntityTypeLine, msg)
	}
	return EntityTypeLine
}

func displaySummary(response *models.RegistryAPIResponse) {
	if response.EntityCount.ModelCount == 0 {
		return
	}
	boldSummary := utils.BoldString("SUMMARY")
	utils.Log.Infof("%s: %s", boldSummary, response.ErrMsg)
}
func ModelNames(response *models.RegistryAPIResponse) string {
	var builder strings.Builder
	seen := make(map[string]bool)

	for _, model := range response.ModelName {
		if model != "" {
			if !seen[model] {
				if builder.Len() > 0 {
					builder.WriteString(", ")
				}
				builder.WriteString(model)
				seen[model] = true
			}
		}
	}
	return builder.String()
}
func init() {
	importModelCmd.Flags().SetNormalizeFunc(func(f *pflag.FlagSet, name string) pflag.NormalizedName {
		return pflag.NormalizedName(strings.ToLower(name))
	})

	importModelCmd.Flags().StringVarP(&modelImportFlags.OutputFormat, "output-format", "o", "", "Print the registration summary as json")
	importModelCmd.Flags().StringVarP(&modelImportFlags.File, "file", "f", "", "Specify path to the file or directory")

}
