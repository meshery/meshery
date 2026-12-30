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

package system

import (
	"errors"
	"fmt"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type cmdSystemRestartFlags struct {
	SkipUpdate bool   `json:"skip-update" validate:"boolean"`
	Provider   string `json:"provider" validate:"omitempty"`
}

var systemRestartFlags cmdSystemRestartFlags

var (
	silentFlagSet bool
)

var restartUsageMsg = "Usage: mesheryctl system restart [flags]\nRun 'mesheryctl system restart --help' to see detailed help message."

// restartCmd represents the restart command
var restartCmd = &cobra.Command{
	Use:   "restart",
	Short: "Stop, then start Meshery",
	Long: `Restart all Meshery containers / pods.
Find more information at: https://docs.meshery.io/reference/mesheryctl/system/restart`,
	Example: `
// Restart all Meshery containers, their instances and their connected volumes
mesheryctl system restart

// (optional) skip checking for new updates available in Meshery.
mesheryctl system restart --skip-update
	`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", restartUsageMsg))
		}
		return nil
	},

	PreRunE: func(cmd *cobra.Command, args []string) error {
		// Validate flags
		err := mesheryctlflags.ValidateCmdFlags(cmd, &systemRestartFlags)
		if err != nil {
			return err
		}

		//Check prerequisite
		hcOptions := &HealthCheckOptions{
			IsPreRunE:  true,
			PrintLogs:  false,
			Subcommand: cmd.Use,
		}
		hc, err := NewHealthChecker(hcOptions)
		if err != nil {
			return ErrHealthCheckFailed(err)
		}
		// execute healthchecks
		err = hc.RunPreflightHealthChecks()
		if err != nil {
			cmd.SilenceUsage = true
		}

		return err
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		err := withRestartStartFlags(restart)
		if errors.Is(err, errRestartDeclined) {
			return nil
		}
		var unchanged *restartUnchangedError
		if errors.As(err, &unchanged) {
			return unchanged.err
		}
		return err
	},
}

// errRestartDeclined is the cause of a restartUnchangedError when the user
// declines to delete the running Meshery deployments. restartCmd treats it as
// a normal exit.
var errRestartDeclined = errors.New("restart declined")

// restartUnchangedError is returned by restart when it ends in confirmRestart,
// before it starts to stop or start Meshery: a check failed, or the user
// declined. A command that changed the config before restarting undoes that
// change on it. A failure in stop or start is not one, even if stop had not
// removed anything yet.
type restartUnchangedError struct {
	err error
}

func (e *restartUnchangedError) Error() string { return e.err.Error() }

func (e *restartUnchangedError) Unwrap() error { return e.err }

// withRestartStartFlags scopes the restart flags to the nested start call so
// they do not leak through the shared systemStart state.
func withRestartStartFlags(run func() error) error {
	previousSkipUpdate, previousProvider := systemStart.SkipUpdate, systemStart.Provider
	systemStart.SkipUpdate = systemRestartFlags.SkipUpdate
	systemStart.Provider = systemRestartFlags.Provider
	defer func() {
		systemStart.SkipUpdate = previousSkipUpdate
		systemStart.Provider = previousProvider
	}()
	return run()
}

func restart() error {
	running, platform, err := confirmRestart()
	if err != nil {
		return &restartUnchangedError{err: err}
	}
	if !running { // Meshery is not running
		if err := start(); err != nil {
			return ErrRestartMeshery(err)
		}
		return nil
	}

	silentFlagSet = utils.SilentFlag
	if platform == platformKubernetes {
		// skips asking for confirmation in the stop() function
		utils.SilentFlag = true
	}

	utils.Log.Info("Restarting Meshery...")

	if err := stop(); err != nil {
		utils.SilentFlag = silentFlagSet
		return ErrRestartMeshery(err)
	}

	// reset the silent flag to avoid overriding the flag for start command
	utils.SilentFlag = silentFlagSet

	if err := start(); err != nil {
		return ErrRestartMeshery(err)
	}
	return nil
}

// confirmRestart reports whether Meshery is running and on which platform. On
// Kubernetes it asks before the running deployments are deleted, and returns
// errRestartDeclined if the user says no. It changes nothing.
func confirmRestart() (bool, string, error) {
	// Get viper instance used for context
	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	if err != nil {
		return false, "", err
	}
	// get the platform, channel and the version of the current context
	// if a temp context is set using the -c flag, use it as the current context
	if tempContext != "" {
		err = mctlCfg.SetCurrentContext(tempContext)
		if err != nil {
			return false, "", ErrSettingTemporaryContext(err)
		}
	}

	currCtx, err := mctlCfg.GetCurrentContext()
	if err != nil {
		return false, "", ErrRetrievingCurrentContext(err)
	}

	currPlatform := currCtx.GetPlatform()

	running, err := utils.AreMesheryComponentsRunning(currPlatform)
	if err != nil {
		return false, "", ErrRestartMeshery(err)
	}
	if running && currPlatform == platformKubernetes && !utils.SilentFlag {
		// ask user for confirmation
		userResponse, err := utils.AskForConfirmation("Meshery deployments will be deleted from your cluster. Are you sure you want to continue")
		if err != nil {
			return false, "", err
		}
		if !userResponse {
			utils.Log.Info("Restart aborted.")
			return false, "", errRestartDeclined
		}
	}
	return running, currPlatform, nil
}

func init() {
	restartCmd.Flags().BoolVarP(&systemRestartFlags.SkipUpdate, "skip-update", "", false, "(optional) skip checking for new Meshery's container images.")
	restartCmd.Flags().StringVar(&systemRestartFlags.Provider, "provider", "", "Provider to use with the Meshery server")
}
