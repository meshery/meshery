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

package adapter

import (
	"fmt"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var removeUsageMsg = `Usage: mesheryctl adapter remove [mesh-name] [flags]
Run 'mesheryctl adapter remove --help' to see detailed help message`

var (
	removeCmd = &cobra.Command{
		Use:   "remove",
		Short: "Remove cloud and cloud native infrastructure",
		Long:  `Remove cloud and cloud native infrastructure`,
		Example: `
// Remove Linkerd deployment
mesheryctl adapter remove linkerd

// Remove a Linkerd control plane found under a specific namespace (linkerd-ns)
mesheryctl adapter remove linkerd --namespace linkerd-ns
		`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 1 {
				return utils.ErrInvalidArgument(fmt.Errorf("accepts at most 1 arg, received %d\n\n%s", len(args), removeUsageMsg))
			}
			return nil
		},
		PreRunE: func(cmd *cobra.Command, args []string) error {
			utils.Log.Info("Verifying prerequisites...")
			mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
			if err != nil {
				return err
			}

			if err = parseAndValidateMesh(mctlCfg, args); err != nil {
				return err
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			s := utils.CreateDefaultSpinner(fmt.Sprintf("Removing %s", meshName), fmt.Sprintf("\n%s infrastructure removed", meshName))
			mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
			if err != nil {
				return err
			}

			s.Start()
			_, err = sendOperationRequest(mctlCfg, strings.ToLower(meshName), true, "null")
			if err != nil {
				s.Stop()
				return ErrSendOperation(err)
			}
			s.Stop()

			return nil
		},
	}
)

func init() {
	removeCmd.Flags().StringVarP(
		&namespace, "namespace", "n", "default",
		"Kubernetes namespace where the mesh is deployed",
	)
}
