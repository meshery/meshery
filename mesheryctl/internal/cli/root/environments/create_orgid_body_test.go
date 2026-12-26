package environments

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

func TestCreateEnvironment_SendsTrimmedOrgID(t *testing.T) {
	utils.SetupContextEnv(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	prevToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	defer func() { utils.TokenFlag = prevToken }()
	defer utils.ResetCommandFlags(EnvironmentCmd, t)
	utils.StartMockery(t)
	defer utils.StopMockery(t)

	mesheryctlflags.InitValidators(EnvironmentCmd)

	orgID := testConstants["orgId"]
	var capturedBody string
	httpmock.RegisterRegexpResponder("POST", regexp.MustCompile(`/api/environments`), func(req *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(req.Body)
		capturedBody = string(b)
		return httpmock.NewStringResponse(http.StatusCreated, `{}`), nil
	})

	EnvironmentCmd.SetArgs([]string{"create", "--name", testConstants["environmentName"], "--description", "integration test", "--orgId", "  " + orgID + "  "})
	defer EnvironmentCmd.SetArgs(nil)
	if err := EnvironmentCmd.Execute(); err != nil {
		t.Fatalf("expected no error creating environment, got: %v", err)
	}

	if capturedBody == "" {
		t.Fatal("expected a POST request to be sent, but none was captured")
	}
	var payload map[string]interface{}
	if err := json.Unmarshal([]byte(capturedBody), &payload); err != nil {
		t.Fatalf("request body is not valid JSON: %v (%s)", err, capturedBody)
	}
	if got := payload["organization_id"]; got != orgID {
		t.Fatalf("expected payload organization_id %q, got %v; body: %s", orgID, got, capturedBody)
	}
	if got := payload["name"]; got != testConstants["environmentName"] {
		t.Fatalf("expected payload name %q, got %v; body: %s", testConstants["environmentName"], got, capturedBody)
	}
	if got := payload["description"]; got != "integration test" {
		t.Fatalf("expected payload description %q, got %v; body: %s", "integration test", got, capturedBody)
	}
}
