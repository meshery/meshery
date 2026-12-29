// Copyright Meshery Authors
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

package environments

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1beta1/environment"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
)

type environmentViewFlags struct {
	orgId        string
	outputFormat string
	save         bool
}

var environmentViewFlagsProvided environmentViewFlags

var viewUsageMsg = "Usage: mesheryctl environment view --orgId [orgId]\nRun 'mesheryctl environment view --help' to see detailed help message"

var viewEnvironmentCmd = &cobra.Command{
	Use:   "view",
	Short: "View registered environments",
	Long: `View details of an environment registered in Meshery Server for a specific organization
Find more information at: https://docs.meshery.io/reference/mesheryctl/environment/view`,
	Example: `
// View details of a specific environment
mesheryctl environment view --orgId [orgId]
	`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", viewUsageMsg))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		environmentViewFlagsProvided.orgId = strings.TrimSpace(environmentViewFlagsProvided.orgId)
		if environmentViewFlagsProvided.orgId == "" {
			errMsg := "[ orgId ] isn't specified\n\n" + viewUsageMsg
			return utils.ErrInvalidArgument(errors.New(errMsg))
		}

		if !utils.IsUUID(environmentViewFlagsProvided.orgId) {
			return utils.ErrInvalidUUID(fmt.Errorf("invalid orgId: %s", environmentViewFlagsProvided.orgId))
		}

		return display.ValidateOutputFormat(environmentViewFlagsProvided.outputFormat)
	},

	RunE: func(cmd *cobra.Command, args []string) error {
		environmentResponse, err := api.Fetch[environment.EnvironmentPage](fmt.Sprintf("%s?orgId=%s", environmentApiPath, environmentViewFlagsProvided.orgId))
		if err != nil {
			return err
		}

		if environmentResponse == nil {
			utils.Log.Info("No environment(s) found for the given ID: ", environmentViewFlagsProvided.orgId)
			return nil
		}

		var selectedEnvironment environment.Environment

		switch len(environmentResponse.Environments) {
		case 0:
			utils.Log.Info("No environment(s) found for the given ID: ", environmentViewFlagsProvided.orgId)
			return nil
		case 1:
			selectedEnvironment = environmentResponse.Environments[0]
		default:
			selectedEnvironment, err = selectEnvironmentPrompt(environmentResponse.Environments)
			if err != nil {
				return err
			}
		}

		outputFormat := strings.ToLower(environmentViewFlagsProvided.outputFormat)

		outputFormatterFactory := display.OutputFormatterFactory[environment.Environment]{}
		outputFormatter, err := outputFormatterFactory.New(outputFormat, selectedEnvironment)
		if err != nil {
			return err
		}

		err = outputFormatter.Display()
		if err != nil {
			return err
		}

		if environmentViewFlagsProvided.save {
			// Get the home directory of the user to save the output file
			homeDir, err := os.UserHomeDir()
			if err != nil {
				return utils.ErrRetrieveHomeDir(errors.Wrap(err, "failed to determine user home directory"))
			}

			fileName := formatEnvironmentSaveFileName(
				fmt.Sprintf("%v", selectedEnvironment.Name),
				selectedEnvironment.ID.String(),
				environmentViewFlagsProvided.outputFormat,
			)
			file := filepath.Join(homeDir, ".meshery", fileName)
			outputFormatterSaverFactory := display.OutputFormatterSaverFactory[environment.Environment]{}
			outputFormatterSaver, err := outputFormatterSaverFactory.New(environmentViewFlagsProvided.outputFormat, outputFormatter)
			if err != nil {
				return err
			}

			outputFormatterSaver = outputFormatterSaver.WithFilePath(file)
			err = outputFormatterSaver.Save()
			if err != nil {
				return err
			}
		}

		return nil
	},
}

func init() {
	viewEnvironmentCmd.Flags().StringVarP(&environmentViewFlagsProvided.outputFormat, "output-format", "o", "yaml", "(optional) format to display in [json|yaml]")
	viewEnvironmentCmd.Flags().BoolVarP(&environmentViewFlagsProvided.save, "save", "s", false, "(optional) save output as a JSON/YAML file")
	viewEnvironmentCmd.Flags().StringVarP(&environmentViewFlagsProvided.orgId, "orgId", "", "", "Organization ID")
}

// formatEnvironmentSaveFileName includes the short ID so two different
// same-named environments save to different files instead of overwriting
// each other. An empty name falls back to the full ID, and a zero ID
// falls back to "unknown".
func formatEnvironmentSaveFileName(name string, id string, outputFormat string) string {
	rawID := utils.SanitizeFileName(id)
	isZeroID := rawID == "" || rawID == "00000000-0000-0000-0000-000000000000"
	shortID := utils.TruncateID(rawID)
	if isZeroID {
		shortID = "unknown"
	}
	sanitizedName := utils.SanitizeFileName(name)
	if sanitizedName == "" {
		if isZeroID {
			return fmt.Sprintf("environment_unknown.%s", strings.ToLower(outputFormat))
		}
		return fmt.Sprintf("environment_%s.%s", rawID, strings.ToLower(outputFormat))
	}
	return fmt.Sprintf("environment_%s_%s.%s", sanitizedName, shortID, strings.ToLower(outputFormat))
}
