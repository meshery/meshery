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
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1beta3/environment"

	"github.com/spf13/cobra"
)

var updateUsageMsg = "Usage: mesheryctl environment update [environmentId] --name [name] --description [description]\nRun 'mesheryctl environment update --help' to see detailed help message"

var updateEnvironmentFlags struct {
	Name        string
	Description string
}

var updateEnvironmentCmd = &cobra.Command{
	Use:   "update [environmentId]",
	Short: "Update an environment",
	Long: `Rename an environment or change its description.
Only the fields you pass change: the command reads the environment first and
sends its current name, description, organization and metadata along with your
change, so nothing else is cleared.
Find more information at: https://docs.meshery.io/reference/mesheryctl/environment/update`,
	Example: `
// Rename an environment
mesheryctl environment update [environmentId] --name [name]

// Change the description of an environment
mesheryctl environment update [environmentId] --description [description]

// Change both
mesheryctl environment update [environmentId] --name [name] --description [description]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("[ Environment ID ] isn't specified\n\n%s", updateUsageMsg))
		}
		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", updateUsageMsg))
		}
		if !utils.IsUUID(args[0]) {
			return utils.ErrInvalidUUID(fmt.Errorf("invalid environment ID: %s", args[0]))
		}
		nameSet := cmd.Flags().Changed("name")
		if !nameSet && !cmd.Flags().Changed("description") {
			return utils.ErrInvalidArgument(fmt.Errorf("nothing to update: pass --name, --description or both\n\n%s", updateUsageMsg))
		}
		if nameSet && strings.TrimSpace(updateEnvironmentFlags.Name) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("--name cannot be empty\n\n%s", updateUsageMsg))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		environmentID := args[0]
		path := fmt.Sprintf("%s/%s", environmentApiPath, environmentID)

		// PUT replaces the whole record, so start from what is stored now.
		current, err := api.Fetch[environment.Environment](path)
		if err != nil {
			return errUpdateEnvironment(environmentID, err)
		}

		payload := environment.EnvironmentPayload{
			Name:        current.Name,
			Description: current.Description,
			OrgID:       current.OrganizationID,
			Metadata:    current.Metadata,
		}
		if cmd.Flags().Changed("name") {
			payload.Name = strings.TrimSpace(updateEnvironmentFlags.Name)
		}
		if cmd.Flags().Changed("description") {
			payload.Description = updateEnvironmentFlags.Description
		}

		body, err := json.Marshal(payload)
		if err != nil {
			return utils.ErrMarshal(err)
		}

		resp, err := api.Update(path, bytes.NewReader(body), map[string]string{"Content-Type": "application/json"})
		if err != nil {
			return errUpdateEnvironment(environmentID, err)
		}

		updated, err := api.GenerateDataFromBodyResponse[environment.Environment](resp)
		if err != nil {
			return err
		}

		name := updated.Name
		if name == "" {
			name = payload.Name
		}
		utils.Log.Infof("Environment %s (ID %s) has been updated", name, environmentID)
		return nil
	},
}

func init() {
	updateEnvironmentCmd.Flags().StringVarP(&updateEnvironmentFlags.Name, "name", "n", "", "(optional) new name of the environment")
	updateEnvironmentCmd.Flags().StringVarP(&updateEnvironmentFlags.Description, "description", "d", "", "(optional) new description of the environment")
}
