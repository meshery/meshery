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

package root

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/constants"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var (
	// Mesheryctl config - holds config handler
	mctlCfg *config.MesheryCtlConfig
)

var linkDoc = map[string]string{
	"link":    "![version-usage](../../images/version.png)",
	"caption": "Usage of mesheryctl version",
}

var versionOutputFormat string

func init() {
	versionCmd.Flags().StringVarP(&versionOutputFormat, "output-format", "o", "table", "Output format (table, json, yaml)")
}

var versionUsageMsg = "Usage: mesheryctl version [flags]\nRun 'mesheryctl version --help' to see detailed help message"

// versionCmd represents the version command
var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Show Meshery CLI and Server versions",
	Long: `Version of Meshery command line client - mesheryctl.

If the loaded config is invalid, table output prompts to regenerate it.
Accepting backs up and regenerates the active config file: the path passed
with --config, or ~/.meshery/config.yaml by default.`,
	Example: `
// To view the current version and SHA of release binary of mesheryctl client 
mesheryctl version

// Print client and server versions without checking for updates
mesheryctl version -o json
mesheryctl version --output-format yaml
	`,
	Annotations: linkDoc,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("this command does not accept positional arguments\n\n%s", versionUsageMsg))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		if !strings.EqualFold(versionOutputFormat, "table") && display.ValidateOutputFormat(versionOutputFormat) != nil {
			return utils.ErrFlagsInvalid(fmt.Errorf("invalid output format %q: choose table, json, or yaml", versionOutputFormat))
		}
		var err error
		mctlCfg, err = config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			if !strings.EqualFold(versionOutputFormat, "table") {
				return ErrProcessingConfig(err)
			}
			utils.Log.Error(ErrProcessingConfig(err))
			userResponse, promptErr := utils.AskForConfirmation("Looks like you are using an outdated config file. Do you want to generate a new config file?")
			if promptErr != nil {
				return promptErr
			}
			if userResponse {
				// Regenerate the config file this command loaded, which is the
				// --config file when one is given, so another config is never replaced.
				// BackupConfigFile leaves an empty file at that path to fill in.
				configPath := utils.GetActiveConfigPath()
				utils.BackupConfigFile(configPath)

				// Add Token to context file
				err = config.AddTokenToConfig(utils.TemplateToken, configPath)
				if err != nil {
					return ErrAddingTokenToConfig
				}

				// Add Context to context file
				err = config.AddContextToConfig("local", utils.TemplateContext, configPath, true, false)
				if err != nil {
					return ErrAddingContextToConfig
				}

				utils.Log.Info(
					fmt.Sprintf("Default config file created at %s",
						configPath,
					))

				mctlCfg, err = config.GetMesheryCtl(viper.GetViper())
				if err != nil {
					return ErrUnmarshallingConfigFile
				}
				currCtx, err := mctlCfg.GetCurrentContext()
				if err != nil {
					return err
				}
				err = currCtx.ValidateVersion()
				if err != nil {
					return err
				}
				return nil
			}
			return models.ErrUnmarshal(errors.New("invalid config file, encountered error processing json"), "meshconfig")
		}
		currCtx, err := mctlCfg.GetCurrentContext()
		if err != nil {
			return err
		}
		err = currCtx.ValidateVersion()
		if err != nil {
			return err
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		currentContext, err := mctlCfg.GetCurrentContext()
		if err != nil {
			return err
		}

		// A context with no endpoint still has a client version worth printing, so the
		// endpoint error is reported after the output instead of replacing it.
		endpointErr := mctlCfg.ValidateEndpoint(currentContext)

		build := constants.GetMesheryctlVersion()
		commit := constants.GetMesheryctlCommitsha()
		server := unavailableVersion()
		if endpointErr == nil {
			server = fetchServerVersion(mctlCfg.GetBaseMesheryURL())
		}
		if strings.EqualFold(versionOutputFormat, "table") {
			header := []string{"", "Version", "GitSHA"}
			rows := [][]string{{"Client", build, commit}, {"Server", server.GetBuild(), server.GetCommitSHA()}}
			utils.PrintToTable(header, rows, nil)
			// An endpoint-less context cannot reach the server anyway, and the upgrade
			// notice on a broken context is one of the symptoms this check exists to
			// stop, so only look for a newer client when the endpoint is usable.
			if endpointErr == nil {
				utils.CheckMesheryctlClientVersion(build)
			}
			return endpointErr
		}

		versions := map[string]map[string]string{
			"client": {"version": build, "git_sha": commit},
			"server": {"version": server.GetBuild(), "git_sha": server.GetCommitSHA()},
		}
		factory := display.OutputFormatterFactory[map[string]map[string]string]{}
		formatter, err := factory.New(versionOutputFormat, versions)
		if err != nil {
			return err
		}
		if err := formatter.WithOutput(cmd.OutOrStdout()).Display(); err != nil {
			return err
		}
		return endpointErr
	},
}

// unavailableVersion is the server row used when the version cannot be asked for,
// either because the context has no endpoint or because the request failed.
func unavailableVersion() config.Version {
	return config.Version{Build: "unavailable", CommitSHA: "unavailable", ReleaseChannel: "unavailable"}
}

func fetchServerVersion(url string) config.Version {
	unavailable := unavailableVersion()
	req, err := http.NewRequest(http.MethodGet, url+"/api/system/version", nil)
	if err != nil {
		utils.Log.Error(ErrGettingRequestContext(err))
		return unavailable
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		utils.Log.Warn(ErrConnectingToServer(err))
		return unavailable
	}
	defer utils.SafeClose(resp.Body)

	if resp.StatusCode != http.StatusOK {
		utils.Log.Error(utils.ErrResponseStatus(resp.StatusCode))
		return unavailable
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		utils.Log.Error(utils.ErrInvalidAPIResponse(err))
		return unavailable
	}
	version := unavailable
	if err := json.Unmarshal(data, &version); err != nil {
		utils.Log.Error(ErrUnmarshallingAPIData(err))
		return unavailable
	}
	return version
}
