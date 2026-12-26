package environments

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
)

func setupCreateEnvironmentMockTest(t *testing.T) {
	t.Helper()
	utils.SetupContextEnv(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	prevToken := utils.TokenFlag
	utils.TokenFlag = utils.GetToken(t)
	t.Cleanup(func() { utils.TokenFlag = prevToken })
	t.Cleanup(func() { utils.ResetCommandFlags(EnvironmentCmd, t) })
	utils.StartMockery(t)
	t.Cleanup(func() { utils.StopMockery(t) })
	mesheryctlflags.InitValidators(EnvironmentCmd)
}

func TestCreateEnvironment_KeepsStatusAndMessageFromServer(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantStatus string
	}{
		{name: "conflict", status: http.StatusConflict, body: "environment already exists", wantStatus: "409"},
		{name: "forbidden", status: http.StatusForbidden, body: "missing permission to create environments", wantStatus: "403"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupCreateEnvironmentMockTest(t)

			httpmock.RegisterRegexpResponder("POST", regexp.MustCompile(`/api/environments`),
				httpmock.NewStringResponder(tt.status, tt.body))

			EnvironmentCmd.SetArgs([]string{"create", "--name", testConstants["environmentName"], "--description", "integration test", "--orgId", testConstants["orgId"]})
			defer EnvironmentCmd.SetArgs(nil)
			err := EnvironmentCmd.Execute()
			if err == nil {
				t.Fatal("expected an error when the server refuses the new environment")
			}

			if got := errors.GetCode(err); got != ErrCreateEnvironmentCode {
				t.Fatalf("expected error code %s, got %s", ErrCreateEnvironmentCode, got)
			}
			description := errors.GetLDescription(err)
			if !strings.Contains(description, tt.wantStatus) {
				t.Errorf("the error should name the status %s, got: %q", tt.wantStatus, description)
			}
			if !strings.Contains(description, tt.body) {
				t.Errorf("the error should repeat the server's message %q, got: %q", tt.body, description)
			}
			// The parts must not run together, as in "environment.Response".
			want := "There was an error while creating the environment: Response Status Code " + tt.wantStatus
			if msg := err.Error(); !strings.HasPrefix(msg, want) || strings.Contains(msg, "reachable.Check") || strings.Contains(msg, "again.Provide") {
				t.Errorf("the error should read %q and keep its causes apart, got: %q", want, msg)
			}
		})
	}
}

func TestCreateEnvironment_ReturnsNonStatusErrorsDirectly(t *testing.T) {
	tests := []struct {
		name        string
		responder   httpmock.Responder
		wantErrCode string
		wantErrText string
	}{
		{
			name:        "expired token returns login error directly",
			responder:   httpmock.NewStringResponder(http.StatusFound, ""),
			wantErrCode: utils.ErrInvalidTokenCode,
			wantErrText: "mesheryctl system login",
		},
		{
			name:        "unreachable server returns request error directly",
			responder:   httpmock.NewErrorResponder(fmt.Errorf("dial tcp: connection refused")),
			wantErrCode: utils.ErrFailRequestCode,
			wantErrText: "Unable to connect to Meshery server",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupCreateEnvironmentMockTest(t)

			httpmock.RegisterRegexpResponder("POST", regexp.MustCompile(`/api/environments`), tt.responder)

			EnvironmentCmd.SetArgs([]string{"create", "--name", testConstants["environmentName"], "--description", "integration test", "--orgId", testConstants["orgId"]})
			defer EnvironmentCmd.SetArgs(nil)
			err := EnvironmentCmd.Execute()
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			if got := errors.GetCode(err); got != tt.wantErrCode {
				t.Fatalf("expected error code %s, got %s (err: %v)", tt.wantErrCode, got, err)
			}
			if !strings.Contains(err.Error(), tt.wantErrText) {
				t.Errorf("expected error %q to contain %q", err.Error(), tt.wantErrText)
			}
		})
	}
}

// A cause without a long description must not leave a dangling ": ".
func TestErrCreateEnvironmentWithoutCauseDescription(t *testing.T) {
	cause := errors.New("test-code", errors.Alert, []string{"short"}, []string{}, []string{}, []string{})

	got := errors.GetLDescription(errCreateEnvironment("dev", "org-1", cause))
	if want := "There was an error while creating the environment"; got != want {
		t.Errorf("long description = %q, want %q", got, want)
	}
}
