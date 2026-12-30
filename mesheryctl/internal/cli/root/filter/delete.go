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

package filter

import (
	"fmt"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var deleteCmd = &cobra.Command{
	Use:   "delete [filter-name | ID]",
	Short: "Delete a filter file",
	Long: `Delete a filter file using the name or ID of a filter.
	Blank arguments are rejected, and surrounding whitespace is trimmed before the name or ID is resolved.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/filter/delete`,
	Example: `
// Delete the specified WASM filter file using name or ID
// A unique prefix of the name or ID can also be provided. ID prefixes are resolved first; if none matches, names are resolved, where an exact name wins over longer names that share the prefix.
// If the name or prefix matches more than one filter, the command reports the ambiguity and deletes nothing.
mesheryctl filter delete [filter-name | ID]
	`,
	Args: func(cmd *cobra.Command, args []string) error {
		usage := fmt.Sprintf("Usage: mesheryctl filter %s\nRun 'mesheryctl filter %s --help' to see detailed help message", cmd.Use, cmd.Name())
		switch len(args) {
		case 0:
			return utils.ErrInvalidArgument(fmt.Errorf("%s\n\n%s", errFilterNameOrIDNotProvided, usage))
		case 1:
			if strings.TrimSpace(args[0]) == "" {
				return utils.ErrInvalidArgument(fmt.Errorf("%s\n\n%s", errFilterNameOrIDNotProvided, usage))
			}
			return nil
		default:
			return utils.ErrInvalidArgument(fmt.Errorf("expected exactly one positional argument, got %d\n\n%s", len(args), usage))
		}
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		// for formatting errors
		subCmdUsed := cmd.Name()

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		var filterID string
		var isValidID bool
		var filterName string
		var isValidName bool

		filterArg := strings.TrimSpace(args[0])

		filterID, isValidID, err = utils.ValidId(mctlCfg.GetBaseMesheryURL(), filterArg, "filter")
		if err != nil {
			return utils.ErrInvalidNameOrID(err)
		}

		if !isValidID {
			filterName, filterID, isValidName, err = utils.ValidName(mctlCfg.GetBaseMesheryURL(), filterArg, "filter")
			if err != nil {
				return utils.ErrInvalidNameOrID(err)
			}
		}

		// Delete the filter using the id
		if isValidID || isValidName {
			err := utils.DeleteConfiguration(mctlCfg.GetBaseMesheryURL(), filterID, "filter")

			var filter string
			if isValidID {
				filter = filterID
			} else {
				filter = filterName
			}
			if err != nil {
				return ErrDeleteFilter(err, filter, subCmdUsed)
			}
			utils.Log.Info("Filter ", filter, " deleted")
			return nil
		}

		return ErrFilterNotFound(filterArg, subCmdUsed)
	},
}
