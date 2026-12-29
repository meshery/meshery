package model

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/outputfile"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
)

type exportModelFlags struct {
	DiscardComponents    bool   `json:"discard-components" validate:"boolean"`
	DiscardRelationships bool   `json:"discard-relationships" validate:"boolean"`
	ModelID              string `json:"model-id" validate:"omitempty,uuid"`
	OutputFormat         string `json:"output-format" validate:"required,oneof=json yaml"`
	OutputLocation       string `json:"output-location" validate:"required,dirpath"`
	OutputType           string `json:"output-type" validate:"required,oneof=oci tar"`
	Page                 int    `json:"page" validate:"omitempty,min=1"`
	Version              string `json:"version" validate:"omitempty,registrysemver"`
}

type outputDetail struct {
	Format string
	Type   string
	Path   string
}

var (
	exportModelFlagsProvided exportModelFlags
)

// mesheryctl model export [model-name]
var exportModelCmd = &cobra.Command{
	Use:   "export [model-name]",
	Short: "Export registered models",
	Long: `Export the registered model to the specified output type
Provide either a model name or --model-id, not both.
Find more information at: https://docs.meshery.io/reference/mesheryctl/model/export`,
	Example: `
// Export a model by name (default output type is oci)
mesheryctl model export [model-name] -o [oci|tar]

// Export a model by ID
mesheryctl model export --model-id [model-id]

// Export a model by name in JSON type (default is YAML)
mesheryctl model export [model-name] -t [yaml|json]

// Export a model by name in YAML type in a specific location
mesheryctl model export [model-name] -l [path-to-location]

// Export a model by name in YAML type discarding components and relationships
mesheryctl model export [model-name] --discard-components --discard-relationships

// Export a model version by name in YAML type
mesheryctl model export meshery-core --version 0.7.2
`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		// Output format and output type are case-insensitive, as in the rest of
		// the CLI; the oneof tags above are not, so normalize both values first.
		exportModelFlagsProvided.OutputFormat = strings.ToLower(strings.TrimSpace(exportModelFlagsProvided.OutputFormat))
		exportModelFlagsProvided.OutputType = strings.ToLower(strings.TrimSpace(exportModelFlagsProvided.OutputType))
		return mesheryctlflags.ValidateCmdFlags(cmd, &exportModelFlagsProvided)
	},
	Args: func(_ *cobra.Command, args []string) error {
		const errMsg = "Usage: mesheryctl model export [model-name | --model-id <model-id>]\nRun 'mesheryctl model export --help' to see detailed help message"
		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", errMsg))
		}
		hasName := len(args) == 1 && strings.TrimSpace(args[0]) != ""
		hasModelID := strings.TrimSpace(exportModelFlagsProvided.ModelID) != ""
		if hasName && hasModelID {
			return utils.ErrInvalidArgument(errors.New("model name and --model-id are mutually exclusive, provide only one. " + errMsg))
		}
		if !hasName && !hasModelID {
			return utils.ErrInvalidArgument(errors.New("Please provide a model name or --model-id. " + errMsg))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		modelName := ""
		if len(args) > 0 {
			modelName = strings.TrimSpace(args[0])
		}
		modelID := strings.TrimSpace(exportModelFlagsProvided.ModelID)

		queryParams := url.Values{}
		if modelID != "" {
			queryParams.Set("id", modelID)
		} else {
			queryParams.Set("name", modelName)
		}
		queryParams.Set("outputFormat", exportModelFlagsProvided.OutputFormat)
		queryParams.Set("fileType", exportModelFlagsProvided.OutputType)
		queryParams.Set("components", fmt.Sprintf("%t", !exportModelFlagsProvided.DiscardComponents))
		queryParams.Set("relationships", fmt.Sprintf("%t", !exportModelFlagsProvided.DiscardRelationships))
		if exportModelFlagsProvided.Version != "" {
			queryParams.Set("version", exportModelFlagsProvided.Version)
		}

		urlPath := fmt.Sprintf("api/registry/export?%s", queryParams.Encode())

		output := &outputDetail{
			Format: exportModelFlagsProvided.OutputFormat,
			Type:   exportModelFlagsProvided.OutputType,
			Path:   exportModelFlagsProvided.OutputLocation,
		}

		exportedModelData, err := api.FetchData(urlPath)
		if err != nil {
			return err
		}

		var exportedModelPath string

		extension := "tar"
		if output.Type != "oci" {
			extension = "tar.gz"
		}

		// The archive is named after the model, or after its ID when the
		// model is selected by ID.
		exportName := modelName
		if exportName == "" {
			exportName = modelID
		}
		exportedModelPath = filepath.Join(output.Path, buildModelCompileImageName(exportName, exportModelFlagsProvided.Version, extension))

		err = outputfile.Save(exportedModelPath, 0o644, func(f *os.File) error {
			_, err := f.Write(exportedModelData)
			return err
		})
		if err != nil {
			return utils.ErrCreateFile(exportedModelPath, err)
		}

		utils.Log.Infof("Exported model to %s", exportedModelPath)

		return nil
	},
}

func init() {
	exportModelCmd.Flags().BoolVarP(&exportModelFlagsProvided.DiscardComponents, "discard-components", "c", false, "(optional) whether to discard components in the exported model definition (default = false)")
	exportModelCmd.Flags().BoolVarP(&exportModelFlagsProvided.DiscardRelationships, "discard-relationships", "r", false, "(optional) whether to discard relationships in the exported model definition (default = false)")
	exportModelCmd.Flags().StringVarP(&exportModelFlagsProvided.ModelID, "model-id", "", "", "(optional) ID of the model to export; mutually exclusive with [model-name]")
	exportModelCmd.Flags().StringVarP(&exportModelFlagsProvided.OutputFormat, "output-format", "t", "yaml", "(optional) format to display in [json|yaml] (default = yaml)")
	exportModelCmd.Flags().StringVarP(&exportModelFlagsProvided.OutputLocation, "output-location", "l", "./", "(optional) output location (default = current directory)")
	exportModelCmd.Flags().StringVarP(&exportModelFlagsProvided.OutputType, "output-type", "o", "oci", "(optional) format to display in [oci|tar] (default = oci)")
	exportModelCmd.Flags().IntVarP(&exportModelFlagsProvided.Page, "page", "p", 1, "(optional) page number for paginated results (default = 1)")
	// The export API does not paginate: it always exports a single model, so
	// --page never had an effect. Keep it, deprecated, so existing scripts keep working.
	_ = exportModelCmd.Flags().MarkDeprecated("page", "it has no effect, because model export always exports a single model; it will be removed in a future release")
	exportModelCmd.Flags().StringVarP(&exportModelFlagsProvided.Version, "version", "", "", "(optional) exact registered model version (e.g. 0.7.2 or v0.7.2)")
}
