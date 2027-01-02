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

package design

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

// cloneNameSuffix matches the name the UI gives a clone.
const cloneNameSuffix = " (Copy)"

var designCloneFlags struct {
	Name string
}

var cloneCmd = &cobra.Command{
	Use:   "clone [design-name | ID]",
	Short: "Clone a design",
	Long: `Make a private copy of a saved design.
The design can be given by name or ID, or by a unique prefix of either. The
copy is named after --name, or "[design-name] (Copy)" by default, as in the UI.
Surrounding whitespace is trimmed from the name or ID; blank or whitespace-only values are rejected.
Find more information at: https://docs.meshery.io/reference/mesheryctl/design/clone`,
	Example: `
// Clone a design by name; the copy is named "[design-name] (Copy)"
mesheryctl design clone [design-name]

// Clone a design by ID and choose the name of the copy
mesheryctl design clone [design-id] --name [new-name]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		usage := "Usage: mesheryctl design clone [design-name | ID] [--name new-name]\nRun 'mesheryctl design clone --help' to see detailed help message"
		switch {
		case len(args) == 0 || strings.TrimSpace(args[0]) == "":
			// Not ErrDesignNameOrIDNotSpecified: its remedy points at view's -a.
			return utils.ErrInvalidArgument(fmt.Errorf("design name or ID not provided\n\n%s", usage))
		case len(args) > 1:
			return utils.ErrInvalidArgument(fmt.Errorf("expected exactly one positional argument, got %d (quote names that contain spaces)\n\n%s", len(args), usage))
		}
		if cmd.Flags().Changed("name") && strings.TrimSpace(designCloneFlags.Name) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("--name cannot be empty\n\n%s", usage))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}
		baseURL := mctlCfg.GetBaseMesheryURL()
		designArg := strings.TrimSpace(args[0])

		designID, isID, err := utils.ValidId(baseURL, designArg, "pattern")
		if err != nil {
			return utils.ErrInvalidNameOrID(err)
		}

		var sourceName string
		if !isID {
			var found bool
			sourceName, designID, found, err = utils.ValidName(baseURL, designArg, "pattern")
			if err != nil {
				return utils.ErrInvalidNameOrID(err)
			}
			if !found {
				return ErrDesignNotFound(designArg)
			}
		} else if !cmd.Flags().Changed("name") {
			// The default name is built from the source design's name.
			source, err := api.Fetch[models.MesheryPattern]("api/pattern/" + designID)
			if err != nil {
				return ErrCloneDesign(err, designID)
			}
			sourceName = source.Name
		}

		cloneName := strings.TrimSpace(designCloneFlags.Name)
		if cloneName == "" {
			if strings.TrimSpace(sourceName) == "" {
				sourceName = designID
			}
			cloneName = sourceName + cloneNameSuffix
		}

		body, err := json.Marshal(models.MesheryClonePatternRequestBody{Name: cloneName})
		if err != nil {
			return utils.ErrMarshal(err)
		}

		resp, err := api.Add("api/pattern/clone/"+designID, bytes.NewReader(body), map[string]string{"Content-Type": "application/json"})
		if err != nil {
			return ErrCloneDesign(err, designID)
		}
		defer func() { _ = resp.Body.Close() }()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return utils.ErrReadFromBody(err)
		}

		if clone, ok := clonedDesign(data); ok {
			utils.Log.Infof("Design %s cloned as %q (ID %s)", designArg, clone.Name, utils.FormatUUID(clone.ID, "unknown"))
			return nil
		}
		utils.Log.Infof("Design %s cloned as %q", designArg, cloneName)
		return nil
	},
}

// clonedDesign reads the new design from the clone response. The local
// provider answers with a one-element array; a single object is accepted too.
func clonedDesign(data []byte) (models.MesheryPattern, bool) {
	var list []models.MesheryPattern
	if err := json.Unmarshal(data, &list); err == nil && len(list) > 0 && list[0].ID != nil {
		return list[0], true
	}
	var one models.MesheryPattern
	if err := json.Unmarshal(data, &one); err == nil && one.ID != nil {
		return one, true
	}
	return models.MesheryPattern{}, false
}

func init() {
	cloneCmd.Flags().StringVarP(&designCloneFlags.Name, "name", "n", "", "(optional) name of the copy (default: \"[design-name] (Copy)\")")
}
