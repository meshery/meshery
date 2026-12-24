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
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	cfg  string
	name string
)

var importCmd = &cobra.Command{
	Use:   "import [URI]",
	Short: "Import a WASM filter",
	Long: `Import a WASM filter from a URI (http/s) or local filesystem path.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/filter/import`,
	Example: `
// Import a filter file from local filesystem
mesheryctl filter import /path/to/filter.wasm
mesheryctl filter import ./filter.wasm

// Import a filter file from a remote URI
mesheryctl filter import https://example.com/myfilter.wasm

// Add WASM configuration
// If the string is a valid file in the filesystem, the file is read and passed as a string. Otherwise, the string is passed as is.
// Use quotes if the string contains spaces
mesheryctl filter import /path/to/filter.wasm --wasm-config [filepath|string]

// Specify the name of a local filter file. Use quotes if the name contains spaces.
// Remote URL imports do not support --name.
mesheryctl filter import /path/to/filter.wasm --name [string]
	`,
	Args: func(_ *cobra.Command, args []string) error {
		// One filter is imported per run; a second URI would be ignored.
		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("filter import takes one URI, got %d: %q\n\nUsage: mesheryctl filter import [URI]\nRun 'mesheryctl filter import --help' to see detailed help message", len(args), args))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		// for formatting errors
		subCmdUsed := cmd.Name()

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		filterURL := mctlCfg.GetBaseMesheryURL() + "/api/filter"

		if len(args) == 0 {
			return ErrFilterURIRequired(subCmdUsed)
		}

		uri := strings.TrimSpace(args[0])
		if uri == "" {
			return ErrFilterURIRequired(subCmdUsed)
		}
		filterName := strings.TrimSpace(name)
		if cmd.Flags().Changed("name") && filterName == "" {
			return utils.ErrInvalidArgument(errors.New("--name cannot be blank"))
		}

		body := models.MesheryFilterRequestBody{
			Save: true,
		}

		isRemoteURL := utils.IsValidUrl(uri)
		if isRemoteURL && filterName != "" {
			return errors.New("--name is only supported for local filter file imports")
		}

		// Treat the argument as a remote URL only when it has an explicit scheme and host.
		// govalidator.IsURL accepts scheme-less names such as "my.filter.wasm" as domains,
		// which would wrongly route local files down the remote URL path.
		if isRemoteURL {
			// The server treats any non-nil FilterData as a local upload.
			body.URL = uri
		} else {
			filterFile, err := os.ReadFile(uri)
			if err != nil {
				return utils.ErrFileRead(err)
			}

			fileInfo, err := os.Stat(uri)
			if err != nil {
				return utils.ErrFileRead(err)
			}

			content := filterFile

			body.FilterData = &models.MesheryFilterPayload{Name: fileInfo.Name()}
			body.FilterData.FilterFile = content
			if filterName != "" {
				body.FilterData.Name = filterName
			}
		}

		if cfg != "" {
			// Check if the config is a file path or a string
			if _, err := os.Stat(cfg); err == nil {
				utils.Log.Info("Reading config file")
				cfgFile, err := os.ReadFile(cfg)
				if err != nil {
					return utils.ErrReadConfigFile(err)
				}

				content := string(cfgFile)
				body.Config = &content
			} else {
				utils.Log.Info("config: ")
				utils.Log.Info(cfg)
				body.Config = &cfg
			}
		}

		// Convert the request body to JSON
		marshalledBody, err := json.Marshal(body)
		if err != nil {
			return utils.ErrMarshal(err)
		}

		req, err := utils.NewRequest("POST", filterURL, bytes.NewBuffer(marshalledBody))
		if err != nil {
			return utils.ErrCreatingRequest(err)
		}

		resp, err := utils.MakeRequest(req)
		if err != nil {
			return utils.ErrCreatingRequest(err)
		}
		defer utils.SafeClose(resp.Body)

		if resp.StatusCode == 200 {
			utils.Log.Info("filter imported")
		} else {
			return utils.ErrResponseStatus(resp.StatusCode)
		}

		return nil
	},
}

func init() {
	importCmd.Flags().StringVarP(&cfg, "wasm-config", "w", "", "(optional) WASM configuration filepath/string")
	importCmd.Flags().StringVarP(&name, "name", "n", "", "(optional) filter name for local file imports")
}
