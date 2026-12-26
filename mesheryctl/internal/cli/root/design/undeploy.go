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
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/clusters"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var designUndeployCmd = &cobra.Command{
	Use:   "undeploy [design-id]",
	Short: "Undeploy design",
	Long: `Undeploy design will trigger undeploy of design by ID or from a file or URL, from the Kubernetes clusters selected with --contexts.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/design/undeploy`,
	Example: `
// Undeploy design by providing its ID (or unique ID prefix)
mesheryctl design undeploy [design-id] --contexts [connection-id]

// Undeploy design by providing file path or URL
mesheryctl design undeploy -f [file | URL] --contexts [connection-id]

// Undeploy design from every cluster connected to Meshery Server without a prompt
mesheryctl design undeploy -f [file | URL] --contexts all --yes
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

		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		targets, err := clusters.Select(cmd)
		if err != nil {
			return err
		}

		var payload models.MesheryPatternFileDeployPayload
		if len(args) > 0 {
			designArg := strings.TrimSpace(args[0])
			if designArg == "" {
				return ErrDesignNotFound(designArg)
			}
			design, isID, err := utils.ValidId(mctlCfg.GetBaseMesheryURL(), designArg, "pattern")
			if err != nil {
				if errors.GetCode(err) == utils.ErrNotFoundCode {
					return ErrDesignNotFound(designArg)
				}
				return err
			}
			if !isID {
				return ErrDesignNotFound(designArg)
			}

			patternURL := fmt.Sprintf("%s/api/pattern/%s", mctlCfg.GetBaseMesheryURL(), url.PathEscape(design))
			pattern, err := fetchPatternData(patternURL)
			if err != nil {
				if errors.GetCode(err) == utils.ErrNotFoundCode {
					return ErrDesignNotFound(designArg)
				}
				return err
			}
			if strings.TrimSpace(pattern.PatternFile) == "" {
				return ErrDesignInvalidApiResponse(fmt.Sprintf("design %q has an empty pattern file", designArg))
			}

			payload.PatternFile = pattern.PatternFile
			if pattern.ID != nil {
				payload.PatternID = *pattern.ID
			}
		} else {
			trimmedFile := strings.TrimSpace(file)
			if utils.IsValidUrl(trimmedFile) {
				content, err := fetchDesignFile(trimmedFile)
				if err != nil {
					return err
				}
				payload.PatternFile = string(content)
			} else {
				content, err := os.ReadFile(file)
				if err != nil {
					return utils.ErrFileRead(err)
				}
				payload.PatternFile = string(content)
			}
		}

		confirmed, err := clusters.ConfirmRemoval(fmt.Sprintf("Design %q will be undeployed", designTarget(args)), targets)
		if err != nil {
			return err
		}
		if !confirmed {
			utils.Log.Info("Undeploy cancelled")
			return nil
		}

		deployURL := mctlCfg.GetBaseMesheryURL() + "/api/pattern/deploy?" + clusters.Query(targets)
		payloadBytes, err := json.Marshal(payload)
		if err != nil {
			return utils.ErrMarshal(err)
		}

		req, err := utils.NewRequest(http.MethodDelete, deployURL, bytes.NewBuffer(payloadBytes))
		if err != nil {
			return err
		}

		res, err := utils.MakeRequest(req)
		if err != nil {
			return err
		}

		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			return utils.ErrResponseStatus(res.StatusCode)
		}

		body, err := io.ReadAll(res.Body)
		if err != nil {
			return utils.ErrReadFromBody(err)
		}

		utils.Log.Info("design undeployed")
		utils.Log.Info(string(body))

		return nil
	},
}

// designTarget names the design an undeploy acts on, for the confirmation prompt.
func designTarget(args []string) string {
	if len(args) > 0 {
		return strings.TrimSpace(args[0])
	}
	return filepath.Base(file)
}

func init() {
	designUndeployCmd.Flags().StringVarP(&file, "file", "f", "", "Path to design file or URL")
	designUndeployCmd.Flags().BoolVarP(&utils.SilentFlag, "yes", "y", false, "(optional) assume yes for user interactive prompts.")
	clusters.AddFlag(designUndeployCmd)
}
