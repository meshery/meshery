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

	"github.com/gofrs/uuid"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	mErrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/v1beta3/environment"

	"github.com/spf13/cobra"
)

var updateUsageMsg = "Usage: mesheryctl environment update [environmentId] --orgId [orgId] --name [name] --description [description]\nRun 'mesheryctl environment update --help' to see detailed help message"

var updateEnvironmentFlags struct {
	OrgID       string
	Name        string
	Description string
}

var updateEnvironmentCmd = &cobra.Command{
	Use:   "update [environmentId] --orgId [orgId]",
	Short: "Update an environment",
	Long: `Rename an environment or change its description.
Only the fields you pass change: the command reads the environment first and
sends its current name, description, organization and metadata along with your
change, so nothing else is cleared. Clearing a description is not supported.
Find more information at: https://docs.meshery.io/reference/mesheryctl/environment/update`,
	Example: `
// Rename an environment
mesheryctl environment update [environmentId] --orgId [orgId] --name [name]

// Change the description of an environment
mesheryctl environment update [environmentId] --orgId [orgId] --description [description]

// Change both
mesheryctl environment update [environmentId] --orgId [orgId] --name [name] --description [description]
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
		descriptionSet := cmd.Flags().Changed("description")
		if !nameSet && !descriptionSet {
			return utils.ErrInvalidArgument(fmt.Errorf("nothing to update: pass --name, --description or both\n\n%s", updateUsageMsg))
		}
		if nameSet && strings.TrimSpace(updateEnvironmentFlags.Name) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("--name cannot be empty\n\n%s", updateUsageMsg))
		}
		if descriptionSet && strings.TrimSpace(updateEnvironmentFlags.Description) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("--description cannot be empty\n\n%s", updateUsageMsg))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		updateEnvironmentFlags.OrgID = strings.TrimSpace(updateEnvironmentFlags.OrgID)
		if updateEnvironmentFlags.OrgID == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("[ orgId ] isn't specified\n\n%s", updateUsageMsg))
		}
		orgID, err := uuid.FromString(updateEnvironmentFlags.OrgID)
		if err != nil {
			return utils.ErrInvalidUUID(fmt.Errorf("invalid orgId: %s", updateEnvironmentFlags.OrgID))
		}
		// Canonical form, so the organization check below compares values
		// rather than spellings (dashless and braced IDs are accepted too).
		updateEnvironmentFlags.OrgID = orgID.String()
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		environmentID := args[0]
		path := fmt.Sprintf("%s/%s", environmentApiPath, environmentID)

		// PUT replaces the whole record, so start from what is stored now.
		current, err := api.Fetch[environment.Environment](fmt.Sprintf("%s?orgId=%s", path, updateEnvironmentFlags.OrgID))
		if err != nil {
			return wrapUpdateError(environmentID, err)
		}

		// The Local Provider's GET does not filter by orgId, so an environment
		// of another organization can come back. Stop instead of updating it
		// there, as the Environments page does when the organization differs.
		if current.OrganizationID != uuid.Nil && current.OrganizationID.String() != updateEnvironmentFlags.OrgID {
			return utils.ErrInvalidArgument(fmt.Errorf("environment %s belongs to organization %s, not %s\n\nPass the environment's organization with --orgId", environmentID, current.OrganizationID, updateEnvironmentFlags.OrgID))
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
			payload.Description = strings.TrimSpace(updateEnvironmentFlags.Description)
		}

		body, err := json.Marshal(payload)
		if err != nil {
			return utils.ErrMarshal(err)
		}

		resp, err := api.Update(path, bytes.NewReader(body), map[string]string{"Content-Type": "application/json"})
		if err != nil {
			return wrapUpdateError(environmentID, err)
		}

		defer utils.SafeClose(resp.Body)

		utils.Log.Infof("Environment %s (ID %s) has been updated", payload.Name, environmentID)
		return nil
	},
}

// wrapUpdateError reports an error the server answered with as a failed update.
// Login and connection errors are returned as is, because they carry their own remedy.
func wrapUpdateError(environmentID string, err error) error {
	switch mErrors.GetCode(err) {
	case utils.ErrFailReqStatusCode, utils.ErrNotFoundCode, utils.ErrMesheryServerInternalErrorCode:
		return errUpdateEnvironment(environmentID, err)
	}
	return err
}

func init() {
	updateEnvironmentCmd.Flags().StringVarP(&updateEnvironmentFlags.OrgID, "orgId", "", "", "Organization ID")
	updateEnvironmentCmd.Flags().StringVarP(&updateEnvironmentFlags.Name, "name", "n", "", "(optional) new name of the environment")
	updateEnvironmentCmd.Flags().StringVarP(&updateEnvironmentFlags.Description, "description", "d", "", "(optional) new description of the environment")
}
