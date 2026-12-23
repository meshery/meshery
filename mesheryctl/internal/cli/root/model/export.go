package model

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
)

type exportModelFlags struct {
	DiscardComponents    bool   `json:"discard-components" validate:"boolean"`
	DiscardRelationships bool   `json:"discard-relationships" validate:"boolean"`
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
Find more information at: https://docs.meshery.io/reference/mesheryctl/model/export`,
	Example: `
// Export a model by name 
mesheryctl model export [model-name] -o [oci|tar]  (default is oci)

// Export a model by name in JSON type
mesheryctl model export [model-name] -t [yaml|json] (default is YAML)

// Export a model by name in YAML type in a specific location
mesheryctl model export [model-name] -l [path-to-location]

// Export a model by name in YAML type discarding components and relationships
mesheryctl model export [model-name] --discard-components --discard-relationships

// Export a model version by name in YAML type
mesheryctl model export meshery-core --version 0.7.2
`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		return mesheryctlflags.ValidateCmdFlags(cmd, &exportModelFlagsProvided)
	},
	Args: func(_ *cobra.Command, args []string) error {
		const errMsg = "Usage: mesheryctl model export [model-name]\nRun 'mesheryctl model export --help' to see detailed help message"
		if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
			return utils.ErrInvalidArgument(errors.New("Please provide a model name. " + errMsg))
		}
		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", errMsg))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		modelName := strings.TrimSpace(args[0])
		queryParams := url.Values{}
		queryParams.Set("name", modelName)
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

		exportedModelPath = filepath.Join(output.Path, buildModelCompileImageName(modelName, exportModelFlagsProvided.Version, extension))

		err = writeExportAtomically(exportedModelPath, exportedModelData)
		if err != nil {
			return utils.ErrCreateFile(exportedModelPath, err)
		}

		utils.Log.Infof("Exported model to %s", exportedModelPath)

		return nil
	},
}

// writeExportAtomically writes the export beside the destination and replaces
// the destination only after the complete archive has been written. This keeps
// a previous export intact when a write (or close) fails partway through.
func writeExportAtomically(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".meshery-model-export-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = os.Remove(tmpPath)
	}()

	if err = tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}

	return os.Rename(tmpPath, path)
}

func init() {
	exportModelCmd.Flags().BoolVarP(&exportModelFlagsProvided.DiscardComponents, "discard-components", "c", false, "(optional) whether to discard components in the exported model definition (default = false)")
	exportModelCmd.Flags().BoolVarP(&exportModelFlagsProvided.DiscardRelationships, "discard-relationships", "r", false, "(optional) whether to discard relationships in the exported model definition (default = false)")
	exportModelCmd.Flags().StringVarP(&exportModelFlagsProvided.OutputFormat, "output-format", "t", "yaml", "(optional) format to display in [json|yaml] (default = yaml)")
	exportModelCmd.Flags().StringVarP(&exportModelFlagsProvided.OutputLocation, "output-location", "l", "./", "(optional) output location (default = current directory)")
	exportModelCmd.Flags().StringVarP(&exportModelFlagsProvided.OutputType, "output-type", "o", "oci", "(optional) format to display in [oci|tar] (default = oci)")
	exportModelCmd.Flags().IntVarP(&exportModelFlagsProvided.Page, "page", "p", 1, "(optional) page number for paginated results (default = 1)")
	// The export API does not paginate: it always exports a single model, so
	// --page never had an effect. Keep it, deprecated, so existing scripts keep working.
	_ = exportModelCmd.Flags().MarkDeprecated("page", "it has no effect, because model export always exports a single model; it will be removed in a future release")
	exportModelCmd.Flags().StringVarP(&exportModelFlagsProvided.Version, "version", "", "", "(optional) exact registered model version (e.g. 0.7.2 or v0.7.2)")
}
