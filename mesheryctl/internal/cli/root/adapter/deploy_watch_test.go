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
	"net/http"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

// Feeds waitForDeployResponse the success event that meshery-istio sends.
func TestDeployWatchAcceptsVersionedSuccess(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	require.NoError(t, err)

	body := `data: {"summary":"Istio service mesh 1.29.0 installed successfully","details":"The Istio service mesh 1.29.0 is now installed."}` + "\n\n"
	httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/system/adapter/events?client=cli_deploy",
		eventStreamResponder(http.StatusOK, "text/event-stream", body))

	err = waitWithDeadline(t, func() error {
		_, err := waitForDeployResponse(mctlCfg, deploySuccessText, "")
		return err
	})
	require.NoError(t, err, "a successful install was not recognized")
}

// A success event from another operation must not end this watch.
func TestDeployWatchIgnoresOtherOperationSuccess(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	utils.TokenFlag = utils.GetToken(t)

	mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
	require.NoError(t, err)

	body := `data: {"summary":"done","details":"The Istio service mesh 1.29.0 is now installed.","operation_id":"other-op"}` + "\n\n"
	httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/system/adapter/events?client=cli_deploy",
		eventStreamResponder(http.StatusOK, "text/event-stream", body))

	err = waitWithDeadline(t, func() error {
		_, err := waitForDeployResponse(mctlCfg, deploySuccessText, "my-op")
		return err
	})
	require.Error(t, err)
}
