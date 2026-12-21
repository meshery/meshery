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
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkitRegistryUtils "github.com/meshery/meshkit/registry"
	mutils "github.com/meshery/meshkit/utils"

	"github.com/spf13/cobra"
	"google.golang.org/api/sheets/v4"
)

var (
	componentSpredsheetGID         int64
	relationshipSpredsheetGID      int64
	outputLocation                 string
	pathToRegistrantConnDefinition string
	pathToRegistrantCredDefinition string
	GoogleSpreadSheetURL           = "https://docs.google.com/spreadsheets/d/"
	srv                            *sheets.Service

	// current working directory location
	cwd string

	registryLocation    string
	totalAggregateModel int
	defVersion          = "v1.0.0"

	// Individual CSV file paths (new flags)
	modelCSVFlag        string
	componentCSVFlag    string
	relationshipCSVFlag string

	// Per-model timeout duration (default 5 minutes)
	modelTimeout time.Duration
	// Whether to generate only the latest version of each model
	latestVersionOnly bool
)

var generateUsageMsg = "Usage: mesheryctl registry generate [flags]\nRun 'mesheryctl registry generate --help' to see detailed help message"

var generateCmd = &cobra.Command{
	Use:   "generate",
	Short: "Generate Models",
	Long: `Prerequisite: Execute this command from the root of a meshery/meshery repo fork.\n\nGiven a Google Sheet with a list of model names and source locations, generate models and components from any Registrant (e.g. GitHub, Artifact Hub) repositories.\n\nGenerated Model files are written to local filesystem under "models/<model-name>" at the repo root.
Find more information at: https://docs.meshery.io/reference/mesheryctl/registry/generate`,
	Example: `
// Generate Meshery Models from a Google Spreadsheet (i.e. "Meshery Integrations" spreadsheet).
mesheryctl registry generate --spreadsheet-id "1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw" --spreadsheet-cred "$CRED"

// Directly generate models from one of the supported registrants by using Registrant Connection Definition and (optional) Registrant Credential Definition
mesheryctl registry generate --registrant-def [path to connection definition] --registrant-cred [path to credential definition]

// Generate a specific Model from a Google Spreadsheet (i.e. "Meshery Integrations" spreadsheet).
mesheryctl registry generate --spreadsheet-id "1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw" --spreadsheet-cred --model "[model-name]"

// Generate Meshery Models and Component from csv files in a local directory.
mesheryctl registry generate --directory [DIRECTORY_PATH]

// Generate Meshery Models from individual CSV files.
mesheryctl registry generate --model-csv [path/to/models.csv] --component-csv [path/to/components.csv] --relationship-csv [path/to/relationships.csv]

// Generate models with a custom per-model timeout (e.g., 10 minutes per model).
mesheryctl registry generate --spreadsheet-id "1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw" --spreadsheet-cred "$CRED" --timeout 10m

// Generate only the latest version of each model.
mesheryctl registry generate --spreadsheet-id "1DZHnzxYWOlJ69Oguz4LkRVTFM79kC2tuvdwizOJmeMw" --spreadsheet-cred "$CRED" --latest-only
	`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", generateUsageMsg))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		if err := verifyRegistryPrerequisites(); err != nil {
			return err
		}

		const errorMsg = "[ Spreadsheet ID | Registrant Connection Definition Path | Local Directory | Individual CSV files ] isn't specified\n\nUsage: \nmesheryctl registry generate --spreadsheet-id [Spreadsheet ID] --spreadsheet-cred $CRED\nmesheryctl registry generate --spreadsheet-id [Spreadsheet ID] --spreadsheet-cred $CRED --model \"[model-name]\"\nmesheryctl registry generate --model-csv [path] --component-csv [path] --relationship-csv [path]\nRun 'mesheryctl registry generate --help' to see detailed help message"

		spreadsheetIdFlag, _ := cmd.Flags().GetString("spreadsheet-id")
		registrantDefFlag, _ := cmd.Flags().GetString("registrant-def")
		directory, _ := cmd.Flags().GetString("directory")
		modelCSV, _ := cmd.Flags().GetString("model-csv")
		componentCSV, _ := cmd.Flags().GetString("component-csv")

		// Check if individual CSV flags are provided
		hasIndividualCSVs := modelCSV != "" && componentCSV != ""

		if spreadsheetIdFlag == "" && registrantDefFlag == "" && directory == "" && !hasIndividualCSVs {
			return errors.New(utils.RegistryError(errorMsg, "generate"))
		}

		spreadsheetCredFlag, _ := cmd.Flags().GetString("spreadsheet-cred")
		registrantCredFlag, _ := cmd.Flags().GetString("registrant-cred")

		if spreadsheetIdFlag != "" && spreadsheetCredFlag == "" {
			return errors.New(utils.RegistryError("Spreadsheet Credentials is required\n\nUsage: \nmesheryctl registry generate --spreadsheet-id [Spreadsheet ID] --spreadsheet-cred $CRED\nmesheryctl registry generate --spreadsheet-id [Spreadsheet ID] --spreadsheet-cred $CRED --model \"[model-name]\"\nRun 'mesheryctl registry generate --help'", "generate"))
		}

		if registrantDefFlag != "" && registrantCredFlag == "" {
			return errors.New(utils.RegistryError("Registrant Credentials is required\n\nUsage: mesheryctl registry generate --registrant-def [path to connection definition] --registrant-cred [path to credential definition]\nRun 'mesheryctl registry generate --help'", "generate"))
		}

		// Validate individual CSV files if provided
		if hasIndividualCSVs {
			if _, err := os.Stat(modelCSV); os.IsNotExist(err) {
				return errors.New(utils.RegistryError(fmt.Sprintf("Model CSV file not found: %s", modelCSV), "generate"))
			}
			if _, err := os.Stat(componentCSV); os.IsNotExist(err) {
				return errors.New(utils.RegistryError(fmt.Sprintf("Component CSV file not found: %s", componentCSV), "generate"))
			}
			relationshipCSV, _ := cmd.Flags().GetString("relationship-csv")
			if relationshipCSV != "" {
				if _, err := os.Stat(relationshipCSV); os.IsNotExist(err) {
					return errors.New(utils.RegistryError(fmt.Sprintf("Relationship CSV file not found: %s", relationshipCSV), "generate"))
				}
			}
		}

		return nil
	},

	RunE: func(cmd *cobra.Command, args []string) error {
		var wg sync.WaitGroup
		cwd, _ = os.Getwd()
		// When the user did not pass --output explicitly, auto-detect the
		// repo-root models directory so the command works whether it is run
		// from the repository root (the documented prerequisite) or from a
		// subdirectory such as mesheryctl/.
		if !cmd.Flags().Changed("output") {
			outputLocation = defaultModelsLocation()
		}
		registryLocation = resolveOutputLocation(cwd, outputLocation)

		if pathToRegistrantConnDefinition != "" {
			utils.Log.Info("Model generation from Registrant definitions not yet supported.")
			return nil
		}
		var err error

		// Print start message with timestamp
		startTime := time.Now()
		fmt.Printf("\n⏱️ Starting model generation at %s\n", startTime.Format("15:04:05"))
		fmt.Printf("   Output directory: %s\n", registryLocation)
		fmt.Printf("   Logs directory: %s\n", logDirPath)
		fmt.Printf("   Per-model timeout: %v\n", modelTimeout)
		if latestVersionOnly {
			fmt.Printf("   Mode: Latest version only\n")
		}
		if modelName != "" {
			fmt.Printf("   Target model: %s\n", modelName)
		}
		fmt.Println()

		// attemptedModels records every model handed to MeshKit. MeshKit
		// reports per-model failures only in its logs and returns nil from the
		// overall generation call, so this set lets the post-generation check
		// notice a model that left no version directory behind.
		attemptedModels := map[string]struct{}{}

		// Configure generation options
		genOpts := meshkitRegistryUtils.GenerationOptions{
			ModelTimeout:      modelTimeout,
			LatestVersionOnly: latestVersionOnly,
			ProgressCallback: func(modelName string, current, total int) {
				attemptedModels[modelName] = struct{}{}
				remaining := total - current
				fmt.Printf("📦 [%d/%d] Processing: %s (remaining: %d)\n", current, total, modelName, remaining)
			},
		}

		// Handle individual CSV files (new feature)
		if modelCSVFlag != "" && componentCSVFlag != "" {
			modelCSVFilePath = modelCSVFlag
			componentCSVFilePath = componentCSVFlag
			relationshipCSVFilePath = relationshipCSVFlag
			fmt.Println("📁 Using individual CSV files for generation:")
			fmt.Printf("   Model CSV: %s\n", modelCSVFilePath)
			fmt.Printf("   Component CSV: %s\n", componentCSVFilePath)
			if relationshipCSVFilePath != "" {
				fmt.Printf("   Relationship CSV: %s\n", relationshipCSVFilePath)
			}
			fmt.Println()
		} else if csvDirectory == "" {
			// Using Google Spreadsheet
			fmt.Println("📊 Connecting to Google Spreadsheet...")
			srv, err = mutils.NewSheetSRV(spreadsheeetCred)
			if err != nil {
				return errors.New(utils.RegistryError("Invalid JWT Token: Ensure the provided token is a base64-encoded, valid Google Spreadsheets API token.", "generate"))
			}

			resp, err := srv.Spreadsheets.Get(spreadsheeetID).Fields().Do()
			if err != nil || resp == nil || resp.HTTPStatusCode != 200 {
				return handleSpreadsheetResponseError(resp, err, outputLocation)
			}
			fmt.Println("✅ Connected to spreadsheet successfully")

			tabs, err := requiredGenerationTabIDs(resp)
			if err != nil {
				return err
			}
			sheetGID = tabs.models
			componentSpredsheetGID = tabs.components
			relationshipSpredsheetGID = tabs.relationships
			fmt.Println()
		} else {
			// Using directory with CSV files
			fmt.Printf("📁 Reading CSV files from directory: %s\n", csvDirectory)
			modelCSVFilePath, componentCSVFilePath, relationshipCSVFilePath, err = meshkitRegistryUtils.GetCsv(csvDirectory)
			if err != nil {
				return fmt.Errorf("error reading the directory: %v", err)
			}
			if modelCSVFilePath == "" || componentCSVFilePath == "" {
				return fmt.Errorf("ModelCSV and ComponentCSV files must be present in the directory")
			}
			fmt.Println("✅ CSV files found successfully")
			fmt.Println()
		}

		fmt.Println("🔄 Generating models and components...")
		fmt.Println("   (Each model has a timeout of", modelTimeout, ")")
		fmt.Println()

		// Snapshot the model versions already on disk with a fingerprint of
		// each directory so only the versions this run writes are validated:
		// a rewritten directory counts as written, while untouched entries
		// may predate version normalization.
		// Stop before generating when the snapshot fails: generating without it
		// would silently disable the version validation.
		versionDirsBefore, err := snapshotModelVersionDirs(registryLocation)
		if err != nil {
			return ErrGenerateModelVersionSnapshot(err)
		}

		err = meshkitRegistryUtils.InvokeGenerationFromSheetWithOptions(&wg, registryLocation, sheetGID, componentSpredsheetGID, spreadsheeetID, modelName, modelCSVFilePath, componentCSVFilePath, spreadsheeetCred, relationshipCSVFilePath, relationshipSpredsheetGID, srv, genOpts)

		// A registrant can resolve a non-version name (for example the repository
		// name "metrics-server") as a model version, or fail before writing any
		// directory. Report both as structured errors instead of leaving a
		// misnamed version directory behind or printing success silently.
		if versionErr := validateGeneratedModelVersions(registryLocation, versionDirsBefore, attemptedModels); versionErr != nil {
			if err != nil {
				utils.Log.Error(versionErr)
			} else {
				err = versionErr
			}
		}

		elapsed := time.Since(startTime).Round(time.Second)
		fmt.Println()
		if err != nil {
			fmt.Printf("❌ Model generation completed with errors after %v\n", elapsed)
			fmt.Printf("   Check error logs at: %s\n", filepath.Join(logDirPath, "registry-errors.log"))
		} else if unverified := modelsWithExistingVersions(versionDirsBefore, attemptedModels); len(unverified) > 0 {
			// MeshKit reports a failed regeneration of an already existing model
			// only in its logs and returns nil, so these models cannot be
			// verified from the filesystem.
			fmt.Printf("✅ Model generation completed in %v\n", elapsed)
			fmt.Printf("   %d already existing model(s) could not be verified; MeshKit records their regeneration failures only in %s\n", len(unverified), filepath.Join(logDirPath, "registry-errors.log"))
		} else {
			fmt.Printf("✅ Model generation completed successfully in %v\n", elapsed)
		}

		// Print final summary
		fmt.Printf("\n📋 Generation Summary:\n")
		fmt.Printf("   Output: %s\n", registryLocation)
		fmt.Printf("   Logs: %s\n", logDirPath)
		fmt.Printf("   Total time: %v\n", elapsed)
		fmt.Println()

		return err
	},
}

type generationTabIDs struct {
	models, components, relationships int64
}

func requiredGenerationTabIDs(sheet *sheets.Spreadsheet) (generationTabIDs, error) {
	tabs := generationTabIDs{
		models:        GetSheetIDFromTitle(sheet, "Models"),
		components:    GetSheetIDFromTitle(sheet, "Components"),
		relationships: GetSheetIDFromTitle(sheet, "Relationships"),
	}
	var missing string
	switch {
	case tabs.models < 0:
		missing = "Models"
	case tabs.components < 0:
		missing = "Components"
	case tabs.relationships < 0:
		missing = "Relationships"
	default:
		return tabs, nil
	}
	return generationTabIDs{}, utils.ErrInvalidArgument(fmt.Errorf("spreadsheet is missing the required %q tab", missing))
}

// handleSpreadsheetResponseError processes Google Spreadsheet request failures,
// ensuring non-nil errors, preserving request diagnostics, and wrapping them with ErrUpdateRegistry.
func handleSpreadsheetResponseError(resp *sheets.Spreadsheet, err error, location string) error {
	if err == nil {
		if resp != nil {
			err = fmt.Errorf("request to Google Spreadsheet returned HTTP status %d", resp.HTTPStatusCode)
		} else {
			err = fmt.Errorf("request to Google Spreadsheet returned empty response")
		}
	} else if resp != nil && resp.HTTPStatusCode != 0 {
		err = fmt.Errorf("%w (HTTP status %d)", err, resp.HTTPStatusCode)
	}
	return ErrUpdateRegistry(err, location)
}

func init() {
	generateCmd.PersistentFlags().StringVar(&spreadsheeetID, "spreadsheet-id", "", "spreadsheet ID for the integration spreadsheet")
	generateCmd.PersistentFlags().StringVar(&spreadsheeetCred, "spreadsheet-cred", "", "base64 encoded credential to download the spreadsheet")

	generateCmd.MarkFlagsRequiredTogether("spreadsheet-id", "spreadsheet-cred")

	generateCmd.PersistentFlags().StringVar(&pathToRegistrantConnDefinition, "registrant-def", "", "path pointing to the registrant connection definition")
	generateCmd.PersistentFlags().StringVar(&pathToRegistrantCredDefinition, "registrant-cred", "", "path pointing to the registrant credential definition")

	generateCmd.MarkFlagsRequiredTogether("registrant-def", "registrant-cred")

	generateCmd.MarkFlagsMutuallyExclusive("spreadsheet-id", "registrant-def")
	generateCmd.MarkFlagsMutuallyExclusive("spreadsheet-cred", "registrant-cred")
	generateCmd.PersistentFlags().StringVarP(&modelName, "model", "m", "", "specific model name to be generated")
	generateCmd.PersistentFlags().StringVarP(&outputLocation, "output", "o", "./models", "location to output generated models; when unset, the repo-root models directory is auto-detected (models from the repo root, ../models from a subdirectory)")

	generateCmd.PersistentFlags().StringVarP(&csvDirectory, "directory", "d", "", "Directory containing the Model and Component CSV files")

	// New flags for individual CSV files
	generateCmd.PersistentFlags().StringVar(&modelCSVFlag, "model-csv", "", "path to the model CSV file")
	generateCmd.PersistentFlags().StringVar(&componentCSVFlag, "component-csv", "", "path to the component CSV file")
	generateCmd.PersistentFlags().StringVar(&relationshipCSVFlag, "relationship-csv", "", "path to the relationship CSV file (optional)")

	// Mark individual CSV flags as required together (model and component are required, relationship is optional)
	generateCmd.MarkFlagsRequiredTogether("model-csv", "component-csv")

	// Mark mutual exclusivity between different input methods
	generateCmd.MarkFlagsMutuallyExclusive("spreadsheet-id", "directory", "model-csv")

	// New flags for per-model timeout and latest version only
	generateCmd.PersistentFlags().DurationVar(&modelTimeout, "timeout", meshkitRegistryUtils.DefaultModelTimeout, "timeout duration for generating each model (e.g., 5m, 10m, 1h), default: 5m")
	generateCmd.PersistentFlags().BoolVar(&latestVersionOnly, "latest-only", false, "generate only the latest version of each model")
}

type gitCommandRunner func(dir string, args ...string) ([]byte, error)

func defaultGitRunner(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	return cmd.Output()
}

func sanitizeRemoteURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	if parsed, err := url.Parse(trimmed); err == nil && parsed.Scheme != "" {
		parsed.User = nil
		return parsed.String()
	}
	if atIdx := strings.Index(trimmed, "@"); atIdx != -1 {
		if colonIdx := strings.Index(trimmed[:atIdx], ":"); colonIdx != -1 {
			return trimmed[atIdx+1:]
		}
	}
	return trimmed
}

func isMesheryRepoURL(rawURL string) bool {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return false
	}
	u = strings.TrimSuffix(u, "/")
	u = strings.TrimSuffix(u, ".git")
	lower := strings.ToLower(u)
	return strings.HasSuffix(lower, "/meshery") || strings.HasSuffix(lower, ":meshery")
}

func isMesheryGoMod(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if idx := strings.Index(line, "//"); idx != -1 {
			line = strings.TrimSpace(line[:idx])
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			return fields[1] == "github.com/meshery/meshery"
		}
	}
	return false
}

func verifyRegistryPrerequisites() error {
	cwd, err := os.Getwd()
	if err != nil {
		return ErrGeneratePrerequisites(fmt.Errorf("failed to get current working directory: %w", err), "Unable to determine current working directory")
	}
	return checkRegistryPrerequisites(cwd, defaultGitRunner)
}

func checkRegistryPrerequisites(dir string, runner gitCommandRunner) error {
	// 1. Confirm execution is inside a git repository
	output, err := runner(dir, "rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(string(output)) != "true" {
		return ErrGeneratePrerequisites(
			fmt.Errorf("not in a git repository; mesheryctl registry generate must be executed from a fork of the meshery/meshery repository"),
			"The current working directory is not a git repository",
		)
	}

	// 2. Determine repository root
	rootOut, err := runner(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return ErrGeneratePrerequisites(
			fmt.Errorf("failed to determine repository root: %w", err),
			"Failed to determine repository root",
		)
	}
	repoRoot := strings.TrimSpace(string(rootOut))

	// 3. Confirm origin (or upstream/remotes) points to a meshery repository fork
	originOut, _ := runner(dir, "config", "--get", "remote.origin.url")
	originURL := strings.TrimSpace(string(originOut))

	isMesheryRemote := isMesheryRepoURL(originURL)
	checkedURL := originURL

	// Check upstream when origin does not match
	if !isMesheryRemote {
		upstreamOut, _ := runner(dir, "config", "--get", "remote.upstream.url")
		upstreamURL := strings.TrimSpace(string(upstreamOut))
		if isMesheryRepoURL(upstreamURL) {
			isMesheryRemote = true
			checkedURL = upstreamURL
		}
	}

	// Fallback to checking all remotes if neither origin nor upstream matched
	if !isMesheryRemote {
		remotesOut, _ := runner(dir, "remote", "-v")
		for _, line := range strings.Split(string(remotesOut), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && isMesheryRepoURL(fields[1]) {
				isMesheryRemote = true
				checkedURL = fields[1]
				break
			}
		}
	}

	// Secondary fallback for offline or custom remote setups: verify exact root go.mod module
	if !isMesheryRemote {
		goModPath := filepath.Join(repoRoot, "go.mod")
		if data, err := os.ReadFile(goModPath); err == nil && isMesheryGoMod(string(data)) {
			isMesheryRemote = true
		}
	}

	if !isMesheryRemote {
		return ErrGeneratePrerequisites(
			fmt.Errorf("repository does not appear to be a fork of meshery/meshery: remote URL %q does not point to meshery", sanitizeRemoteURL(checkedURL)),
			"Git remote does not point to a meshery/meshery repository fork",
		)
	}

	// 4. Confirm execution is at the repository root
	evalDir, errDir := filepath.EvalSymlinks(dir)
	if errDir != nil {
		evalDir = filepath.Clean(dir)
	}
	evalRoot, errRoot := filepath.EvalSymlinks(repoRoot)
	if errRoot != nil {
		evalRoot = filepath.Clean(repoRoot)
	}

	if evalDir == evalRoot {
		return nil
	}

	// For child directories, ensure the child directory does not have its own models directory
	// (such as server/models) and that ../models resolves to the repository root models directory (e.g. mesheryctl/)
	parentDir := filepath.Clean(filepath.Join(evalDir, ".."))
	hasLocalModels := isDirectory(filepath.Join(evalDir, "models"))
	expectedRootModels := filepath.Clean(filepath.Join(evalRoot, "models"))
	hasParentModels := isDirectory(filepath.Join(evalDir, "..", "models"))

	if parentDir == evalRoot && !hasLocalModels && hasParentModels && isDirectory(expectedRootModels) {
		return nil
	}

	return ErrGeneratePrerequisites(
		fmt.Errorf("mesheryctl registry generate must be executed from the root of the meshery/meshery repository fork (current directory: %s, repo root: %s)", dir, repoRoot),
		"Command was not executed from the repository root",
	)
}
