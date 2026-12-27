package model

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/viewoutput"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/spf13/cobra"
)

type cmdModelViewFlags struct {
	OutputFormat string `json:"output-format" validate:"oneof=json yaml"`
	Save         bool   `json:"save" validate:"boolean"`
}

var modelViewFlags cmdModelViewFlags

var viewModelCmd = &cobra.Command{
	Use:   "view",
	Short: "View model",
	Long: `View a model queried by its name or ID
Find more information at: https://docs.meshery.io/reference/mesheryctl/model/view`,
	Example: `
// View a specific model from current provider by using [model-name] or [model-id] in default format yaml
mesheryctl model view [model-name]

// View a specific model in specified format
mesheryctl model view [model-name] --output-format [json|yaml]

// View a specific model in specified format and save it as a file
mesheryctl model view [model-name] --output-format [json|yaml] --save
`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		// The output format is case-insensitive, as in the rest of the CLI;
		// the oneof tag below is not, so normalize the value first.
		modelViewFlags.OutputFormat = strings.ToLower(strings.TrimSpace(modelViewFlags.OutputFormat))
		return mesheryctlflags.ValidateCmdFlags(cmd, &modelViewFlags)
	},
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
			return utils.ErrInvalidArgument(errors.New(errInvalidArg))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		modelNameOrId := strings.TrimSpace(args[0])

		var selectedModel *model.ModelDefinition
		var err error

		if !utils.IsUUID(modelNameOrId) {
			selectedModel, err = promptModelSelection(modelNameOrId, modelsApiPath, nil)
		} else {
			queryParams := url.Values{}
			queryParams.Add("id", modelNameOrId)
			modelViewApiPath := fmt.Sprintf("%s?%s", modelsApiPath, queryParams.Encode())
			selectedModel, err = promptModelSelection("", modelViewApiPath, nil)
		}

		if err != nil {
			return err
		}

		if selectedModel == nil {
			utils.Log.Infof("No model found with name or ID: %s", modelNameOrId)
			return nil
		}

		savePath := ""

		if modelViewFlags.Save {
			modelString := utils.SanitizeFileName(fmt.Sprintf("%v", selectedModel.DisplayName))
			if modelString == "" {
				modelString = utils.SanitizeFileName(selectedModel.Name)
			}
			if modelString == "" {
				modelString = utils.SanitizeFileName(selectedModel.ID.String())
			}
			if modelString == "" {
				modelString = "unknown"
			}
			release := utils.SanitizeFileName(selectedModel.Model.Version)
			if release != "" {
				modelString = modelString + "_" + release
			}
			version := utils.SanitizeFileName(selectedModel.Version)
			if version != "" {
				modelString = modelString + "_" + version
			}

			savePath = filepath.Join(
				utils.MesheryFolder,
				fmt.Sprintf("model_%s.%s", modelString, modelViewFlags.OutputFormat),
			)
		}

		return viewoutput.HandleViewOutput(
			strings.ToLower(modelViewFlags.OutputFormat),
			selectedModel,
			cmd.OutOrStdout(),
			savePath,
		)
	},
}

func getModelViewUrlPath(modelNameOrId string) string {
	queryParams := url.Values{}

	if !utils.IsUUID(modelNameOrId) {
		queryParams.Add("search", modelNameOrId)
	} else {
		queryParams.Add("id", modelNameOrId)
	}

	return fmt.Sprintf("%s?%s", modelsApiPath, queryParams.Encode())
}

func init() {
	viewModelCmd.Flags().StringVarP(&modelViewFlags.OutputFormat, "output-format", "o", "yaml", "(optional) format to display in [json|yaml]")
	viewModelCmd.Flags().BoolVarP(&modelViewFlags.Save, "save", "s", false, "(optional) save output as a JSON/YAML file")
}
