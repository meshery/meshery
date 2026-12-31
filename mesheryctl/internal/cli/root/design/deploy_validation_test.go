package design

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

// requestError answers every request with status and body, and returns the
// error mesheryctl makes of that response.
func requestError(t *testing.T, status int, body []byte) error {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)

	req, err := http.NewRequest(http.MethodPost, server.URL+"/api/pattern/deploy?verify=true", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = utils.MakeRequest(req)
	return err
}

func validationResponse(t *testing.T) []byte {
	t.Helper()

	body, err := os.ReadFile(filepath.Join("fixtures", "deploy.validationError.response.golden"))
	if err != nil {
		t.Fatalf("failed to read validation response fixture: %v", err)
	}
	return body
}

func TestDesignDeployRequestErrorKeepsServerAdvice(t *testing.T) {
	err := designDeployRequestError(requestError(t, http.StatusInternalServerError, validationResponse(t)), false)

	if code := meshkiterrors.GetCode(err); code != ErrDesignValidationFailedCode {
		t.Errorf("code = %q, want %q", code, ErrDesignValidationFailedCode)
	}
	if desc := meshkiterrors.GetLDescription(err); !strings.Contains(desc, validationErrorDetail) {
		t.Errorf("long description %q does not carry the server's detail", desc)
	}
	remedy := meshkiterrors.GetRemedy(err)
	if !strings.Contains(remedy, "Verify that the Kubernetes connection status is 'Connected'") {
		t.Errorf("remediation %q does not carry the server's advice", remedy)
	}
	if !strings.Contains(remedy, "--skip-validation") {
		t.Errorf("remediation %q does not carry the --skip-validation hint", remedy)
	}
}

func TestDesignDeployRequestErrorWithSkipValidation(t *testing.T) {
	raw := requestError(t, http.StatusInternalServerError, validationResponse(t))
	if code := meshkiterrors.GetCode(raw); code != utils.ErrMesheryServerInternalErrorCode {
		t.Fatalf("code = %q, want %q", code, utils.ErrMesheryServerInternalErrorCode)
	}

	if code := meshkiterrors.GetCode(designDeployRequestError(raw, true)); code != utils.ErrMesheryServerInternalErrorCode {
		t.Errorf("code with --skip-validation = %q, want %q", code, utils.ErrMesheryServerInternalErrorCode)
	}
}

func TestDesignDeployRequestErrorRemediation(t *testing.T) {
	err := designDeployRequestError(utils.ErrMesheryServerInternalError(errors.New("invalid spec.replicas")), false)

	remedy := meshkiterrors.GetRemedy(err)
	if !strings.Contains(remedy, "--skip-validation") {
		t.Errorf("expected remediation to mention --skip-validation, got %q", remedy)
	}
	if !strings.Contains(remedy, "mesheryctl system logs") {
		t.Errorf("expected remediation to mention mesheryctl system logs for server-side failures, got %q", remedy)
	}
}
