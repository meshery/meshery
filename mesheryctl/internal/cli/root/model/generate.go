package model

import (
	"fmt"
	"os"
	"strings"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type cmdModelGenerateFlags struct {
	File             string `json:"file" validate:"omitempty,dirpath|filepath|url"`
	Template         string `json:"template" validate:"omitempty,filepath"`
	Model            string `json:"model" validate:"omitempty"`
	SkipRegistration bool   `json:"skip-registration" validate:"boolean"`
}

type ModelGenerator interface {
	Generate() error
}

type UrlModelGenerator struct {
	TemplateFile string
	Url          string
	SkipRegister bool
}

type CsvModelGenerator struct {
	ModelFile        string
	ComponentFile    string
	RelationshipFile string
	ModelName        string
	SkipRegister     bool
}

var modelGenerateFlags cmdModelGenerateFlags

var generateModelCmd = &cobra.Command{
	Use:   "generate",
	Short: "Generate models from a file",
	Long: `Generate models by specifying the directory, file, or URL. You can also provide a template JSON file and registrant name.

For CSV input, omit --model to generate all publishable models. To generate one model,
pass its name with --model or -m. Empty or whitespace-only names are rejected.
Find more information at: https://docs.meshery.io/reference/mesheryctl/model/generate`,
	Example: ` 
// Generate a model from a CSV directory
mesheryctl model generate -f [path-to-csv-directory]

// Generate a model from a URL based on a JSON template
mesheryctl model generate -f [URL] -t [path-to-template.json]

// Generate a model from a URL based on a JSON template skipping registration
mesheryctl model generate --file [URL] --template [path-to-template.json] --skip-registration

// Generate a specific model from a CSV directory
mesheryctl model generate -f [path-to-csv-directory] -m [model-name]
	`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		return mesheryctlflags.ValidateCmdFlags(cmd, &modelGenerateFlags)
	},
	Args: func(cmd *cobra.Command, args []string) error {
		if modelGenerateFlags.File == "" && len(args) == 0 {
			return utils.ErrInvalidArgument(fmt.Errorf(errGenerateMissingArgsMsg, errGenerateUsageMsg))
		}

		// RunE prefers --file, so a positional path given with it would be
		// silently ignored. Reject the combination instead.
		if (cmd.Flags().Changed("file") || modelGenerateFlags.File != "") && len(args) > 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("cannot specify both a positional argument and the --file flag\n\n%s", errGenerateUsageMsg))
		}

		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments\n\n%s", errGenerateUsageMsg))
		}

		// An empty selector would generate every publishable model in the CSV.
		if cmd.Flags().Changed("model") && strings.TrimSpace(modelGenerateFlags.Model) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("--model must not be blank"))
		}

		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		path := modelGenerateFlags.File
		// If file flag is not provided, use the argument as the path
		if path == "" {
			path = args[0]

		}

		isUrl := utils.IsValidUrl(path)
		if isUrl {
			if modelGenerateFlags.Template == "" {
				return ErrTemplateFileNotPresent()
			}
			if strings.TrimSpace(modelGenerateFlags.Model) != "" {
				return utils.ErrInvalidArgument(fmt.Errorf("--model is supported only for CSV directory input"))
			}
			urlModelGenerator := &UrlModelGenerator{
				TemplateFile: modelGenerateFlags.Template,
				Url:          path,
				SkipRegister: modelGenerateFlags.SkipRegistration,
			}
			return urlModelGenerator.Generate()
		}

		// Path is a file or directory
		err := meshkitRegistryUtils.SetLogger(true)
		if err != nil {
			utils.Log.Info("Error setting logger: ", err)
		}

		modelcsvpath, componentcsvpath, relationshipcsvpath, err := meshkitRegistryUtils.GetCsv(path)

		if err != nil {
			return err
		}

		csvModelGenerator := &CsvModelGenerator{
			ModelFile:        modelcsvpath,
			ComponentFile:    componentcsvpath,
			RelationshipFile: relationshipcsvpath,
			ModelName:        strings.TrimSpace(modelGenerateFlags.Model),
			SkipRegister:     modelGenerateFlags.SkipRegistration,
		}

		return csvModelGenerator.Generate()
	},
}

func init() {
	generateModelCmd.Flags().SetNormalizeFunc(func(f *pflag.FlagSet, name string) pflag.NormalizedName {
		return pflag.NormalizedName(strings.ToLower(name))
	})

	generateModelCmd.Flags().StringVarP(&modelGenerateFlags.File, "file", "f", "", "Specify path to the file or directory")
	generateModelCmd.Flags().StringVarP(&modelGenerateFlags.Template, "template", "t", "", "Specify path to the template JSON file")
	generateModelCmd.Flags().StringVarP(&modelGenerateFlags.Model, "model", "m", "", "Generate only the specified model from CSV input")
	generateModelCmd.Flags().BoolVar(&modelGenerateFlags.SkipRegistration, "skip-registration", false, "Skip registration of the model (default is false)")

}

func (u *UrlModelGenerator) Generate() error {
	utils.Log.Info("Generating model from URL: ", u.Url)

	fileData, err := os.ReadFile(u.TemplateFile)
	if err != nil {
		return utils.ErrFileRead(err)
	}

	err = registerModel(fileData, nil, nil, "", "url", u.Url, "", !u.SkipRegister)
	if err != nil {
		return err
	}

	locationForModel := utils.MesheryFolder + "/models"
	utils.Log.Info("Model can be accessed from ", locationForModel)

	return nil
}

func (c *CsvModelGenerator) Generate() error {
	utils.Log.Info("Generating model from CSV files")

	var modelData, componentData, relationshipData []byte
	var err error

	filePaths := []struct {
		path     string
		data     *[]byte
		optional bool
	}{
		{path: c.ModelFile, data: &modelData},
		{path: c.ComponentFile, data: &componentData},
		// GetCsv returns no path for the relationships CSV when the directory
		// has none.
		{path: c.RelationshipFile, data: &relationshipData, optional: true},
	}

	for _, f := range filePaths {
		if f.optional && f.path == "" {
			continue
		}
		*f.data, err = os.ReadFile(f.path)
		if err != nil {
			return utils.ErrFileRead(err)
		}
	}

	err = registerModel(modelData, componentData, relationshipData, "model.csv", "csv", "", c.ModelName, !c.SkipRegister)
	if err != nil {
		if c.ModelName != "" && strings.Contains(err.Error(), "not found in CSV input") {
			return ErrModelNotFound(c.ModelName)
		}
		return err
	}

	locationForModel := utils.MesheryFolder + "/models"
	utils.Log.Info("Model can be accessed from ", locationForModel)

	locationForLogs := utils.MesheryFolder + "/logs/registry"
	utils.Log.Info("Logs for the csv generation can be accessed ", locationForLogs)

	return nil
}
