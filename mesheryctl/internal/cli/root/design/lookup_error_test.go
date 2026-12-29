package design

import (
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A failed lookup must report why it failed, not that the name or ID is wrong.
func TestLookupFailureKeepsItsOwnError(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	defer utils.StopMockery(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	httpmock.RegisterResponder("GET", "=~^"+testContext.BaseURL+"/api/pattern",
		httpmock.NewStringResponder(500, "database is unavailable"))

	for _, subcommand := range []string{"clone", "view"} {
		t.Run(subcommand, func(t *testing.T) {
			defer utils.ResetCommandFlags(DesignCmd, t)
			utils.TokenFlag = utils.GetToken(t)
			DesignCmd.SetArgs([]string{subcommand, "abc"})

			err := DesignCmd.Execute()

			require.Error(t, err)
			assert.NotEqual(t, utils.ErrInvalidNameOrIDCode, meshkiterrors.GetCode(err))
			assert.Contains(t, err.Error(), "database is unavailable")
		})
	}
}
