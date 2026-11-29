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
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// Operation is the common body type to be passed for Mesh Ops
type Operation struct {
	Adapter    string `json:"adapter"`
	CustomBody string `json:"customBody"`
	DeleteOp   string `json:"deleteOp"`
	Namespace  string `json:"namespace"`
	Query      string `json:"query"`
}

var spec string

var linkDocMeshValidate = map[string]string{
	"link":    "![mesh-validate-usage](../../../images/mesh-validate.png)",
	"caption": "Usage of mesheryctl adapter validate",
}

var validateUsageMsg = `Usage: mesheryctl adapter validate [mesh-name] [flags]
Run 'mesheryctl adapter validate --help' to see detailed help message`

// validateCmd represents the infrastructure validation command
var validateCmd = &cobra.Command{
	Use:   "validate",
	Short: "Validate conformance to predefined standards",
	Example: `
// Validate conformance to predefined standards
mesheryctl adapter validate [mesh name] --adapter [name of the adapter] --token [path to token for authentication] --spec [specification to be used for conformance test]

// Validate Istio to predefined standards
mesheryctl adapter validate istio --adapter meshery-istio --spec smi
	`,
	Annotations: linkDocMeshValidate,
	Long:        `Validate predefined conformance to different standard specifications`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("accepts at most 1 arg, received %d\n\n%s", len(args), validateUsageMsg))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		utils.Log.Info("Verifying prerequisites...")

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		if len(args) > 0 {
			if err = parseAndValidateMesh(mctlCfg, args); err != nil {
				return ErrValidatingAdapters(errors.Wrap(err, "Unable to sync with available adapters"))
			}
		} else {
			prefs, err := utils.GetSessionData(mctlCfg)
			if err != nil {
				return ErrGettingSessionData(err)
			}
			//resolve adapterUrl to adapter Location
			for _, adapter := range prefs.MeshAdapters {
				adapterName := strings.Split(adapter.Location, ":")
				if adapterURL != "" && adapterName[0] == adapterURL {
					adapterURL = adapter.Location
					if meshName == "" {
						meshName = adapter.Name
					}
				}
			}
			//sync with available adapters
			if err = validateAdapter(mctlCfg, meshName); err != nil {
				return ErrValidatingAdapters(errors.Wrap(err, "Unable to sync with available adapters"))
			}
		}
		utils.Log.Info("verified prerequisites")
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		utils.Log.Info("Starting cloud and cloud native infrastructure validation...")

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}
		s := utils.CreateDefaultSpinner(fmt.Sprintf("Validating %s", meshName), fmt.Sprintf("\n%s validation successful", meshName))
		s.Start()
		response, err := sendOperationRequest(mctlCfg, meshName, false, spec)
		if err != nil {
			s.Stop()
			return err
		}
		s.Stop()

		if watch {
			utils.Log.Info("Verifying Operation")
			_, err = waitForValidateResponse(mctlCfg, "Smi conformance test", operationIDFromResponse(response))
			if err != nil {
				return ErrWaitValidateResponse(err)
			}
		}

		return nil
	},
}

func init() {
	validateCmd.Flags().StringVarP(&spec, "spec", "s", "smi", "(Required) specification to be used for conformance test (smi/istio-vet)")
	_ = validateCmd.MarkFlagRequired("spec")
	validateCmd.Flags().StringVarP(&adapterURL, "adapter", "a", "meshery-nsm", "(Required) Adapter to use for validation")
	_ = validateCmd.MarkFlagRequired("adapter")
	validateCmd.Flags().StringVarP(&utils.TokenFlag, "token", "t", "", "Path to token for authenticating to Meshery API")
	validateCmd.Flags().BoolVarP(&watch, "watch", "w", false, "Watch for events and verify operation (in beta testing)")
}
