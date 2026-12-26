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
	"net/http"
	"os"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var designUndeployOpts designDeployOptions

var designUndeployCmd = &cobra.Command{
	Use:   "undeploy",
	Short: "Undeploy design",
	Long: `Undeploy design will trigger undeploy of design.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/design/undeploy`,
	Example: `
// Undeploy design by providing file path or URL
mesheryctl design undeploy -f [file | URL]

// Undeploy a design and wait up to 2 minutes per resource for resources to be deleted
mesheryctl design undeploy -f [file | URL] --wait --wait-timeout 2m

// Preview undeploying a design using a server-side dry run
mesheryctl design undeploy -f [file | URL] --dry-run
	`,

	Args: func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("file") && strings.TrimSpace(file) == "" {
			errMsg := `Usage: mesheryctl design undeploy -f [file | URL]`
			return ErrUndeployDesign(fmt.Errorf("%s", errMsg))
		}

		if len(args) == 0 && file == "" {
			return ErrUndeployDesign(
				fmt.Errorf("provide either a design ID or -f [file | URL]"),
			)
		}

		if len(args) > 0 && strings.TrimSpace(args[0]) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("target cannot be empty"))
		}

		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("expected at most one positional argument, got %d", len(args)))
		}

		if len(args) > 0 && file != "" {
			return utils.ErrInvalidArgument(fmt.Errorf("cannot specify both a positional argument and the --file flag"))
		}

		return designUndeployOpts.validate(cmd)
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		var req *http.Request
		var err error
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		design := ""
		isID := false
		if len(args) > 0 {
			designArg := strings.TrimSpace(args[0])
			design, isID, err = utils.ValidId(mctlCfg.GetBaseMesheryURL(), designArg, "pattern")
			if err != nil {
				return err
			}
			// Delete the design using the id
			if isID {
				if designUndeployOpts.anySet(cmd) {
					return utils.ErrInvalidArgument(fmt.Errorf("--wait, --wait-timeout, and --dry-run are not supported when deleting a saved design by ID; use -f [file | URL]"))
				}
				err := utils.DeleteConfiguration(mctlCfg.GetBaseMesheryURL(), design, "pattern")
				if err != nil {
					return ErrDeleteDesign(err, designArg)
				}
				utils.Log.Infof("design %s deleted", designArg)
				return nil
			}
		}

		deployURL := designUndeployOpts.applyQueryParams(mctlCfg.GetBaseMesheryURL() + "/api/pattern/deploy")

		trimmedFile := strings.TrimSpace(file)
		if utils.IsValidUrl(trimmedFile) {
			content, err := fetchDesignFile(trimmedFile)
			if err != nil {
				return err
			}
			designFile = string(content)
		} else {
			content, err := os.ReadFile(file)
			if err != nil {
				return utils.ErrFileRead(err)
			}
			designFile = string(content)
		}

		payload := models.MesheryPatternFileDeployPayload{
			PatternFile: designFile,
		}
		payloadBytes, err := json.Marshal(payload)
		if err != nil {
			return utils.ErrMarshal(err)
		}

		req, err = utils.NewRequest(http.MethodDelete, deployURL, bytes.NewBuffer(payloadBytes))
		if err != nil {
			return err
		}

		res, err := utils.MakeRequest(req)
		if err != nil {
			return err
		}

		defer func() { _ = res.Body.Close() }()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			return utils.ErrReadFromBody(err)
		}

		if res.StatusCode == 200 {
			if designUndeployOpts.Wait {
				if err := checkWaitResponse("undeploy", body); err != nil {
					return err
				}
			}
			if designUndeployOpts.DryRun {
				utils.Log.Info("design undeploy dry-run completed")
			} else {
				utils.Log.Info("design undeployed")
			}
		}
		utils.Log.Info(string(body))

		return nil
	},
}

func init() {
	designUndeployCmd.Flags().StringVarP(&file, "file", "f", "", "Path to design file or URL")
	designUndeployOpts.registerFlags(designUndeployCmd)
}
