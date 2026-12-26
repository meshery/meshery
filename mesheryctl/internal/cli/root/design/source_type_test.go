package design

import (
	"bytes"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/assert"
)

func Test_SourceTypeFlagDeprecatedNoOp(t *testing.T) {
	values := []string{"manifest", "bogus"}

	for _, val := range values {
		t.Run("import with -s "+val, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			defer utils.StopMockery(t)
			defer resetVariables()
			defer utils.ResetCommandFlags(DesignCmd, t)
			utils.TokenFlag = utils.GetToken(t)

			httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern/import", func(req *http.Request) (*http.Response, error) {
				return httpmock.NewStringResponse(200, `[{"id":"3817ec9a-1d83-4f6f-9154-0fd4408ba9f0","name":"SampleApp"}]`), nil
			})

			var outBuf, errBuf bytes.Buffer
			DesignCmd.SetOut(&outBuf)
			DesignCmd.SetErr(&errBuf)
			defer DesignCmd.SetOut(nil)
			defer DesignCmd.SetErr(nil)

			DesignCmd.SetArgs([]string{"import", "-f", filepath.Join("fixtures", "sampleDesign.golden"), "-s", val})
			assert.NoError(t, DesignCmd.Execute())

			assert.Contains(t, outBuf.String()+errBuf.String(), "Flag --source-type has been deprecated")
			assert.Zero(t, httpmock.GetCallCountInfo()["GET "+testContext.BaseURL+"/api/pattern/types"])
		})

		t.Run("deploy with -s "+val, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			defer utils.StopMockery(t)
			defer resetVariables()
			defer utils.ResetCommandFlags(DesignCmd, t)
			utils.TokenFlag = utils.GetToken(t)

			mockClusters(t, testContext.BaseURL)
			patternContent := "name: SampleApp\nservices:\n  myapp:\n    type: Application\n"
			httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern/import", func(req *http.Request) (*http.Response, error) {
				resp := fmt.Sprintf(`[{"id":"3817ec9a-1d83-4f6f-9154-0fd4408ba9f0","name":"SampleApp","patternFile":%q,"pattern_file":%q}]`, patternContent, patternContent)
				return httpmock.NewStringResponse(200, resp), nil
			})
			httpmock.RegisterResponder("POST", testContext.BaseURL+"/api/pattern/deploy?"+clustersQuery, func(req *http.Request) (*http.Response, error) {
				return httpmock.NewStringResponse(200, "design deployed"), nil
			})

			var outBuf, errBuf bytes.Buffer
			DesignCmd.SetOut(&outBuf)
			DesignCmd.SetErr(&errBuf)
			defer DesignCmd.SetOut(nil)
			defer DesignCmd.SetErr(nil)

			DesignCmd.SetArgs([]string{"deploy", "-f", filepath.Join("fixtures", "sampleDesign.golden"), "-s", val, "--contexts", "all"})
			assert.NoError(t, DesignCmd.Execute())

			assert.Contains(t, outBuf.String()+errBuf.String(), "Flag --source-type has been deprecated")
			assert.Zero(t, httpmock.GetCallCountInfo()["GET "+testContext.BaseURL+"/api/pattern/types"])
		})
	}
}
