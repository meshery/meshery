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

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/clusters"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var deleteCmd = &cobra.Command{
	Use:   "delete",
	Short: "Delete design file",
	Long: `delete design file will trigger deletion of the design file from the Kubernetes clusters selected with --contexts.
	When a positional target is passed, it is resolved with the following precedence:
	1. Existing local file path
	2. Remote URL
	3. Design ID or name lookup
	Find more information at: https://docs.meshery.io/reference/mesheryctl/design/delete`,
	Args: func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("file") && strings.TrimSpace(file) == "" {
			return utils.ErrInvalidArgument(fmt.Errorf("file path cannot be empty"))
		}
		if len(args) == 0 && file == "" {
			if err := cmd.Usage(); err != nil {
				return err
			}
			return utils.ErrInvalidArgument(fmt.Errorf("please provide a design name, ID, or file path"))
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
		return nil
	},
	Example: `
// delete a design file
mesheryctl design delete [file | URL] --contexts [connection-id]

// delete a design by ID
mesheryctl design delete [ID]

// delete a design using --file
mesheryctl design delete -f [file | URL] --contexts [connection-id]

// delete a design file without an interactive prompt
mesheryctl design delete -f [file | URL] --contexts [connection-id] --yes
	`,
	RunE: func(cmd *cobra.Command, args []string) error {
		var req *http.Request
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		targetFile := file
		pattern := ""
		isID := false
		if len(args) > 0 {
			target := args[0]
			if _, statErr := os.Stat(target); statErr == nil {
				targetFile = target
			} else if utils.IsValidUrl(target) {
				targetFile = target
			} else {
				pattern, isID, err = utils.ValidId(mctlCfg.GetBaseMesheryURL(), target, "pattern")
				if err != nil {
					if errors.GetCode(err) == utils.ErrNotFoundCode {
						return ErrDesignNotFound(target)
					}
					if errors.GetCode(err) == utils.ErrAmbiguousIDCode {
						return err
					}
					// If the server is unreachable or another network error occurs,
					// fall through to treat target as a file path so the descriptive
					// file-read error is surfaced instead of an obscure ID error.
					targetFile = target
				} else if !isID {
					targetFile = target
				}
			}
		}

		// Delete the pattern using the id
		if isID {
			if cmd.Flags().Changed("contexts") {
				return utils.ErrInvalidArgument(fmt.Errorf("--contexts targets Kubernetes clusters, and deleting a stored design (by ID or name) contacts none"))
			}
			err := utils.DeleteConfiguration(mctlCfg.GetBaseMesheryURL(), pattern, "pattern")
			if err != nil {
				if errors.GetCode(err) == utils.ErrNotFoundCode {
					return ErrDesignNotFound(args[0])
				}
				return ErrDeleteDesign(err, args[0])
			}
			utils.Log.Info("Design ", args[0], " deleted")
			return nil
		}
		targets, err := clusters.Select(cmd)
		if err != nil {
			return err
		}

		var patternFileByt []byte
		// If file path not a valid URL, treat it like a local file path
		if !utils.IsValidUrl(targetFile) {
			content, err := os.ReadFile(targetFile)
			if err != nil {
				return utils.ErrFileRead(fmt.Errorf(errInvalidPathMsg, targetFile))
			}

			patternFileByt = content
		} else {
			// Else treat it like a URL
			patternFileByt, err = fetchDesignFile(targetFile)
			if err != nil {
				return err
			}
		}

		confirmed, err := clusters.ConfirmRemoval(fmt.Sprintf("Design %s will be deleted", designFileName(targetFile)), targets)
		if err != nil {
			return err
		}
		if !confirmed {
			utils.Log.Info("Delete cancelled")
			return nil
		}

		deployURL := mctlCfg.GetBaseMesheryURL() + "/api/pattern/deploy?" + clusters.Query(targets)

		// The server decodes this endpoint's body as a JSON
		// MesheryPatternFileDeployPayload, so send the design the same way
		// design deploy does rather than as raw file content.
		payloadBytes, err := json.Marshal(models.MesheryPatternFileDeployPayload{
			PatternFile: string(patternFileByt),
		})
		if err != nil {
			return utils.ErrMarshal(err)
		}

		req, err = utils.NewRequest("DELETE", deployURL, bytes.NewBuffer(payloadBytes))
		if err != nil {
			return utils.ErrCreatingRequest(err)
		}

		res, err := utils.MakeRequest(req)
		if err != nil {
			return utils.ErrRequestResponse(err)
		}

		defer func() { _ = res.Body.Close() }()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			return utils.ErrReadFromBody(err)
		}

		utils.Log.Info(string(body))

		return nil
	},
}

func init() {
	deleteCmd.Flags().BoolVarP(&utils.SilentFlag, "yes", "y", false, "(optional) assume yes for user interactive prompts.")
	deleteCmd.Flags().StringVarP(&file, "file", "f", "", "Path to design file")
	clusters.AddFlag(deleteCmd)
}
