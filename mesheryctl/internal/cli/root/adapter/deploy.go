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

var linkDocMeshDeploy = map[string]string{
	"link":    "![mesh-deploy-usage](../../../images/deploy-mesh.png)",
	"caption": "Usage of mesheryctl adapter deploy",
}

var deployUsageMsg = `Usage: mesheryctl adapter deploy [mesh-name] [flags]
Run 'mesheryctl adapter deploy --help' to see detailed help message`

var (
	meshName  string
	deployCmd = &cobra.Command{
		Use:   "deploy",
		Short: "Deploy infrastructure to the Kubernetes cluster",
		Long:  `Deploy infrastructure to the connected Kubernetes cluster`,
		Example: `
// Deploy a infrastructure from an interactive on the default namespace
mesheryctl adapter deploy

// Deploy infrastructure
mesheryctl adapter deploy linkerd

// Deploy Linkerd mesh on a specific namespace
mesheryctl adapter deploy linkerd --namespace linkerd-ns

// Deploy Linkerd mesh and wait for it to be deployed
mesheryctl adapter deploy linkerd --watch
		`,
		Annotations: linkDocMeshDeploy,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 1 {
				return utils.ErrInvalidArgument(fmt.Errorf("accepts at most 1 arg, received %d\n\n%s", len(args), deployUsageMsg))
			}
			return nil
		},
		PreRunE: func(cmd *cobra.Command, args []string) error {
			utils.Log.Info("Verifying prerequisites...")
			mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
			if err != nil {
				return utils.ErrLoadConfig(err)
			}

			if err = parseAndValidateMesh(mctlCfg, args); err != nil {
				return err
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
			if err != nil {
				return err
			}
			s := utils.CreateDefaultSpinner(fmt.Sprintf("Deploying %s", meshName), fmt.Sprintf("\n%s infrastructure deployed", meshName))
			s.Start()
			response, err := sendOperationRequest(mctlCfg, strings.ToLower(meshName), false, "null")
			if err != nil {
				s.Stop()
				return err
			}
			s.Stop()

			if watch {
				utils.Log.Info("Verifying Operation")
				_, err = waitForDeployResponse(mctlCfg, "mesh is now installed", operationIDFromResponse(response))
				if err != nil {
					return err
				}
			}

			return nil
		},
	}
)

func init() {
	deployCmd.Flags().StringVarP(&namespace, "namespace", "n", "default", "Kubernetes namespace to be used for deploying the validation tests and sample workload")
	deployCmd.Flags().StringVarP(&utils.TokenFlag, "token", "t", "", "Path to token for authenticating to Meshery API")
	deployCmd.Flags().BoolVarP(&watch, "watch", "w", false, "Watch for events and verify operation (in beta testing)")
}
