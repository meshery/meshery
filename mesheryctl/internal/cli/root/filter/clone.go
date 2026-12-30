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
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// filterCloneSuffix matches the name the UI gives a clone.
const filterCloneSuffix = " (Copy)"

var filterCloneFlags struct {
	Name string
}

var cloneCmd = &cobra.Command{
	Use:   "clone [filter-name | ID]",
	Short: "Clone a WebAssembly filter",
	Long: `Make a private copy of a filter stored in Meshery.
The filter can be given by name or ID, or by a unique prefix of either, as with
'mesheryctl filter delete'. The copy is named after --name, or
"[filter-name] (Copy)" by default, as in the UI.
Surrounding whitespace is trimmed from the name or ID; blank or whitespace-only values are rejected.
Find more information at: https://docs.meshery.io/reference/mesheryctl/filter/clone`,
	Example: `
// Clone a filter by name; the copy is named "[filter-name] (Copy)"
mesheryctl filter clone [filter-name]

// Clone a filter by ID and choose the name of the copy
mesheryctl filter clone [filter-id] --name [new-name]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		usage := "Usage: mesheryctl filter clone [filter-name | ID] [--name new-name]\nRun 'mesheryctl filter clone --help' to see detailed help message"
		switch len(args) {
		case 0:
			return utils.ErrInvalidArgument(fmt.Errorf("%s\n\n%s", errFilterNameOrIDNotProvided, usage))
		case 1:
			if strings.TrimSpace(args[0]) == "" {
				return utils.ErrInvalidArgument(fmt.Errorf("%s\n\n%s", errFilterNameOrIDNotProvided, usage))
			}
			if cmd.Flags().Changed("name") && strings.TrimSpace(filterCloneFlags.Name) == "" {
				return utils.ErrInvalidArgument(fmt.Errorf("--name cannot be empty\n\n%s", usage))
			}
			return nil
		default:
			return utils.ErrInvalidArgument(fmt.Errorf("expected exactly one positional argument, got %d (quote names that contain spaces)\n\n%s", len(args), usage))
		}
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		subCmdUsed := cmd.Name()

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}
		baseURL := mctlCfg.GetBaseMesheryURL()
		filterArg := strings.TrimSpace(args[0])

		filterID, isValidID, err := utils.ValidId(baseURL, filterArg, "filter")
		if err != nil {
			return utils.ErrInvalidNameOrID(err)
		}

		var sourceName string
		if !isValidID {
			var isValidName bool
			sourceName, filterID, isValidName, err = utils.ValidName(baseURL, filterArg, "filter")
			if err != nil {
				return utils.ErrInvalidNameOrID(err)
			}
			if !isValidName {
				return ErrFilterNotFound(filterArg, subCmdUsed)
			}
		} else if !cmd.Flags().Changed("name") {
			// The default name is built from the source filter's name.
			source, err := api.Fetch[models.MesheryFilter]("api/filter/" + filterID)
			if err != nil {
				return ErrCloneFilter(err, filterArg, subCmdUsed)
			}
			sourceName = source.Name
		}

		cloneName := strings.TrimSpace(filterCloneFlags.Name)
		if cloneName == "" {
			if strings.TrimSpace(sourceName) == "" {
				sourceName = filterID
			}
			cloneName = sourceName + filterCloneSuffix
		}

		body, err := json.Marshal(models.MesheryCloneFilterRequestBody{Name: cloneName})
		if err != nil {
			return utils.ErrMarshal(err)
		}

		resp, err := api.Add("api/filter/clone/"+filterID, bytes.NewReader(body), map[string]string{"Content-Type": "application/json"})
		if err != nil {
			return ErrCloneFilter(err, filterArg, subCmdUsed)
		}
		defer func() { _ = resp.Body.Close() }()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return utils.ErrReadFromBody(err)
		}

		if clone, ok := clonedFilter(data); ok {
			utils.Log.Infof("Filter %s cloned as %q (ID %s)", filterArg, clone.Name, clone.ID.String())
			return nil
		}
		// api.Add already returned an error for any status other than 200, 201
		// or 204, so the copy was saved even though this body names no filter
		// (Meshery Server passes a remote provider's answer through as is).
		// Report the name that was sent, as there is no ID to show.
		utils.Log.Infof("Filter %s cloned as %q", filterArg, cloneName)
		return nil
	},
}

// clonedFilter reads the new filter from the clone response. The local
// provider answers with a one-element array; a single object is accepted too.
func clonedFilter(data []byte) (models.MesheryFilter, bool) {
	var list []models.MesheryFilter
	if err := json.Unmarshal(data, &list); err == nil && len(list) > 0 && list[0].ID != nil {
		return list[0], true
	}
	var one models.MesheryFilter
	if err := json.Unmarshal(data, &one); err == nil && one.ID != nil {
		return one, true
	}
	return models.MesheryFilter{}, false
}

func init() {
	cloneCmd.Flags().StringVarP(&filterCloneFlags.Name, "name", "n", "", "(optional) name of the copy (default: \"[filter-name] (Copy)\")")
}
