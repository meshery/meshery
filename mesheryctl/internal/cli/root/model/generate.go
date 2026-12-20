package model

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"gopkg.in/yaml.v3"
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
When a URL is given without a template, the referenced model file is downloaded and imported directly.
Find more information at: https://docs.meshery.io/reference/mesheryctl/model/generate`,
	Example: ` 
// Generate a model from a CSV directory
mesheryctl model generate -f [path-to-csv-directory]

// Generate a model from a URL to a model file
mesheryctl model generate -f [URL]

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
			if strings.TrimSpace(modelGenerateFlags.Model) != "" {
				return utils.ErrInvalidArgument(fmt.Errorf("--model is supported only for CSV directory input"))
			}
			// Only http(s) URLs can be downloaded by mesheryctl. Other
			// schemes (for example git://) still go through the server and
			// need a template describing the model.
			if modelGenerateFlags.Template == "" && !isHTTPURL(path) {
				return ErrTemplateFileNotPresent()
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

	// Non-http(s) sources (for example git:// repositories) are fetched by
	// the server, which needs a template describing the model.
	if !isHTTPURL(u.Url) {
		return u.registerFromTemplate()
	}

	data, fileName, err := downloadModelFromURL(u.Url)
	if err != nil {
		return err
	}

	// A Kubernetes manifest is a source of components for a model described
	// by the template, as before. Any other file is a model definition (or a
	// model archive) and is registered through the same path as a local file.
	if isKubernetesManifest(data) {
		if u.TemplateFile == "" {
			return ErrTemplateFileNotPresent()
		}
		err = u.registerFromTemplate()
	} else {
		err = registerModel(data, nil, nil, fileName, "file", u.Url, "", !u.SkipRegister)
	}
	if err != nil {
		return err
	}

	locationForModel := utils.MesheryFolder + "/models"
	utils.Log.Info("Model can be accessed from ", locationForModel)

	return nil
}

// registerFromTemplate asks the server to generate a model from the URL,
// using the template for the model's metadata.
func (u *UrlModelGenerator) registerFromTemplate() error {
	fileData, err := os.ReadFile(u.TemplateFile)
	if err != nil {
		return utils.ErrFileRead(err)
	}

	return registerModel(fileData, nil, nil, "", "url", u.Url, "", !u.SkipRegister)
}

const (
	// modelDownloadTimeout bounds how long fetching a model from a URL may
	// take, so an unresponsive host cannot hang the command.
	modelDownloadTimeout = 60 * time.Second
	// maxModelDownloadSize caps how much of a response is read into memory,
	// matching the server's limit for models imported from a URL.
	maxModelDownloadSize = 10 * 1024 * 1024
)

// modelDownloadClient fetches models referenced by URL. It is a variable so
// tests can point it at an httptest server.
var modelDownloadClient = &http.Client{Timeout: modelDownloadTimeout}

// isHTTPURL reports whether rawURL is an http(s) URL with a host, the only
// URLs mesheryctl can download itself.
func isHTTPURL(rawURL string) bool {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return (parsedURL.Scheme == "http" || parsedURL.Scheme == "https") && parsedURL.Host != ""
}

// downloadModelFromURL fetches a model file over http(s). A non-200 response
// is reported with both the URL and the status, so a broken link is not
// mistaken for an invalid model.
func downloadModelFromURL(rawURL string) ([]byte, string, error) {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, "", utils.ErrParsingUrl(err)
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return nil, "", utils.ErrParsingUrl(fmt.Errorf("unsupported protocol %q: only http and https URLs can be downloaded", parsedURL.Scheme))
	}

	response, err := modelDownloadClient.Get(rawURL)
	if err != nil {
		return nil, "", utils.ErrDownloadFile(err, rawURL)
	}
	defer utils.SafeClose(response.Body)

	if response.StatusCode != http.StatusOK {
		return nil, "", utils.ErrDownloadFile(fmt.Errorf("unexpected HTTP status %s", response.Status), rawURL)
	}

	data, err := io.ReadAll(io.LimitReader(response.Body, maxModelDownloadSize+1))
	if err != nil {
		return nil, "", utils.ErrDownloadFile(err, rawURL)
	}
	if len(data) > maxModelDownloadSize {
		return nil, "", utils.ErrDownloadFile(fmt.Errorf("file exceeds the maximum allowed size of %d bytes", maxModelDownloadSize), rawURL)
	}

	return data, modelFileNameFromURL(parsedURL), nil
}

// modelFileNameFromURL derives the file name sent with the model from the URL
// path. Registration detects archives and JSON/YAML by content, so a URL with
// no path (or no file extension) still has a usable fallback name.
func modelFileNameFromURL(parsedURL *url.URL) string {
	name := path.Base(parsedURL.Path)
	if name == "" || name == "." || name == "/" {
		return "model"
	}
	return name
}

// isKubernetesManifest reports whether data contains at least one Kubernetes
// resource, recognized by a document with both apiVersion and kind. JSON is
// valid YAML, so both formats are covered. Model definitions do not carry
// those fields at the top level, and archives are not decodable as YAML.
func isKubernetesManifest(data []byte) bool {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var document interface{}
		if err := decoder.Decode(&document); err != nil {
			return false
		}
		if hasKubernetesResourceFields(document) {
			return true
		}
	}
}

// hasKubernetesResourceFields reports whether document, or an element of a
// document that is a list, carries both apiVersion and kind.
func hasKubernetesResourceFields(document interface{}) bool {
	switch doc := document.(type) {
	case map[string]interface{}:
		apiVersion, _ := doc["apiVersion"].(string)
		kind, _ := doc["kind"].(string)
		return apiVersion != "" && kind != ""
	case []interface{}:
		for _, item := range doc {
			if hasKubernetesResourceFields(item) {
				return true
			}
		}
	}
	return false
}

func (c *CsvModelGenerator) Generate() error {
	utils.Log.Info("Generating model from CSV files")

	var modelData, componentData, relationshipData []byte
	var err error

	filePaths := []struct {
		path string
		data *[]byte
	}{
		{c.ModelFile, &modelData},
		{c.ComponentFile, &componentData},
		{c.RelationshipFile, &relationshipData},
	}

	for _, f := range filePaths {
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
