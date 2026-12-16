package workspaces

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestCreateWorkspace_SendsTrimmedOrgID(t *testing.T) {
	utils.SetupContextEnv(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	prevToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = prevToken }()
	defer utils.ResetCommandFlags(WorkSpaceCmd, t)
	utils.StartMockery(t)
	defer utils.StopMockery(t)

	mesheryctlflags.InitValidators(WorkSpaceCmd)

	var capturedBody string
	httpmock.RegisterRegexpResponder("POST", regexp.MustCompile(`/api/workspaces`), func(req *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(req.Body)
		capturedBody = string(b)
		return httpmock.NewStringResponse(http.StatusOK, `{}`), nil
	})

	WorkSpaceCmd.SetArgs([]string{"create", "-n", validWorkspaceName, "-d", workspaceDescription, "--orgId", "  " + testOrgId + "  "})
	defer WorkSpaceCmd.SetArgs(nil)
	// The mocked response body is minimal, so only the captured request is asserted.
	_ = WorkSpaceCmd.Execute()

	if capturedBody == "" {
		t.Fatal("expected a POST request to be sent, but none was captured")
	}
	var payload map[string]interface{}
	if err := json.Unmarshal([]byte(capturedBody), &payload); err != nil {
		t.Fatalf("request body is not valid JSON: %v (%s)", err, capturedBody)
	}
	if got := payload["organizationId"]; got != testOrgId {
		t.Fatalf("expected payload organizationId %q, got %v; body: %s", testOrgId, got, capturedBody)
	}
}
