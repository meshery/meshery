package system

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigSubcommandsArgs(t *testing.T) {
	tests := []struct {
		Name          string
		Cmd           *cobra.Command
		Args          []string
		ExpectError   bool
		ExpectedError error
	}{
		// aks
		{
			Name:        "aks valid with no positional arguments",
			Cmd:         aksConfigCmd,
			Args:        []string{},
			ExpectError: false,
		},
		{
			Name:          "aks invalid with unexpected positional argument",
			Cmd:           aksConfigCmd,
			Args:          []string{"unexpected-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", aksConfigUsageMsg)),
		},
		{
			Name:          "aks invalid with multiple unexpected positional arguments",
			Cmd:           aksConfigCmd,
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", aksConfigUsageMsg)),
		},
		// eks
		{
			Name:        "eks valid with no positional arguments",
			Cmd:         eksConfigCmd,
			Args:        []string{},
			ExpectError: false,
		},
		{
			Name:          "eks invalid with unexpected positional argument",
			Cmd:           eksConfigCmd,
			Args:          []string{"unexpected-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", eksConfigUsageMsg)),
		},
		{
			Name:          "eks invalid with multiple unexpected positional arguments",
			Cmd:           eksConfigCmd,
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", eksConfigUsageMsg)),
		},
		// gke
		{
			Name:        "gke valid with no positional arguments",
			Cmd:         gkeConfigCmd,
			Args:        []string{},
			ExpectError: false,
		},
		{
			Name:          "gke invalid with unexpected positional argument",
			Cmd:           gkeConfigCmd,
			Args:          []string{"unexpected-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", gkeConfigUsageMsg)),
		},
		{
			Name:          "gke invalid with multiple unexpected positional arguments",
			Cmd:           gkeConfigCmd,
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", gkeConfigUsageMsg)),
		},
		// minikube
		{
			Name:        "minikube valid with no positional arguments",
			Cmd:         minikubeConfigCmd,
			Args:        []string{},
			ExpectError: false,
		},
		{
			Name:          "minikube invalid with unexpected positional argument",
			Cmd:           minikubeConfigCmd,
			Args:          []string{"unexpected-arg"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", minikubeConfigUsageMsg)),
		},
		{
			Name:          "minikube invalid with multiple unexpected positional arguments",
			Cmd:           minikubeConfigCmd,
			Args:          []string{"arg1", "arg2"},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", minikubeConfigUsageMsg)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			err := tt.Cmd.Args(tt.Cmd, tt.Args)
			if tt.ExpectError {
				assert.Error(t, err)
				assert.Equal(t, utils.ErrInvalidArgumentCode, errors.GetCode(err))
				utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestChooseContextIndex(t *testing.T) {
	tests := []struct {
		name        string
		choice      int
		numContexts int
		expectedIdx int
		expectError bool
	}{
		{"valid first", 1, 3, 0, false},
		{"valid middle", 2, 3, 1, false},
		{"valid last", 3, 3, 2, false},
		{"zero choice", 0, 3, 0, true},
		{"negative choice", -1, 3, 0, true},
		{"choice above range", 4, 3, 0, true},
		{"single context valid", 1, 1, 0, false},
		{"single context out of range", 2, 1, 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idx, err := chooseContextIndex(tt.choice, tt.numContexts)
			if tt.expectError {
				assert.Error(t, err)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tt.expectedIdx, idx)
		})
	}
}

func TestMinikubeConnectionMessage(t *testing.T) {
	utils.SetupContextEnv(t)
	utils.StartMockery(t)
	defer utils.StopMockery(t)

	kubeConfig, configPath, logger := utils.KubeConfig, utils.ConfigPath, utils.Log
	t.Cleanup(func() {
		utils.KubeConfig, utils.ConfigPath, utils.Log = kubeConfig, configPath, logger
	})
	dir := t.TempDir()
	token := utils.TokenFlag
	t.Cleanup(func() { utils.TokenFlag = token })
	utils.TokenFlag = filepath.Join(dir, "auth.json")
	require.NoError(t, os.WriteFile(utils.TokenFlag, []byte(`{"meshery-provider":"None","token":"test-token"}`), 0600))
	utils.KubeConfig = filepath.Join(dir, "config")
	utils.ConfigPath = filepath.Join(dir, "flattened.yaml")
	require.NoError(t, os.WriteFile(utils.KubeConfig, []byte(`apiVersion: v1
kind: Config
current-context: minikube
contexts:
- name: minikube
  context: {cluster: minikube, user: minikube}
users:
- name: minikube
  user: {token: test}
clusters:
- name: minikube
  cluster: {server: https://localhost:8443}
`), 0600))

	endpoint := utils.NewTestHelper(t).BaseURL + "/api/system/kubernetes"
	httpmock.RegisterResponder(http.MethodPost, endpoint+"/contexts", httpmock.NewStringResponder(http.StatusOK, `[{"id":"ctx-minikube","name":"minikube"}]`))
	const registeredMsg = "Kubernetes context registered with Meshery."
	const createdMsg = "A new Meshery connection has been created"
	for _, test := range []struct {
		name       string
		status     int
		body       string
		registered bool
		wantError  bool
	}{
		{name: "HTTP failure", status: http.StatusInternalServerError, body: `{}`, wantError: true},
		{name: "registered", status: http.StatusOK, body: `{"registeredContexts":[{"name":"minikube","connectionId":"89323196-647a-45ec-a4ad-ef71cabace2c"}]}`, registered: true},
		{name: "save failed", status: http.StatusOK, body: `{"registeredContexts":[{"name":"other"}],"erroredContexts":[{"name":"minikube"}]}`, wantError: true},
		{name: "ignored", status: http.StatusOK, body: `{"ignoredContexts":[{"name":"minikube"}]}`, wantError: true},
		{name: "already connected", status: http.StatusOK, body: `{"connectedContexts":[{"name":"minikube"}]}`},
		{name: "missing outcome", status: http.StatusOK, body: `{"registeredContexts":[{"name":"other"}]}`, wantError: true},
		{name: "invalid JSON", status: http.StatusOK, body: `not-json`, wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			log := utils.SetupMeshkitLoggerTesting(t, false)
			var form url.Values
			httpmock.RegisterResponder(http.MethodPost, endpoint, func(req *http.Request) (*http.Response, error) {
				if err := req.ParseMultipartForm(1 << 20); err != nil {
					return nil, err
				}
				form = req.MultipartForm.Value
				return httpmock.NewStringResponse(test.status, test.body), nil
			})
			before := httpmock.GetCallCountInfo()["POST "+endpoint]
			err := minikubeConfigCmd.RunE(minikubeConfigCmd, nil)
			assert.Equal(t, before+1, httpmock.GetCallCountInfo()["POST "+endpoint])
			// The server imports only the contexts named in selectedContexts,
			// by their discovery id, and every context when none is named.
			assert.Equal(t, []string{`["ctx-minikube"]`}, form["selectedContexts"])
			assert.NotContains(t, form, "contextName")
			if test.wantError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.NotContains(t, log.String(), createdMsg)
			if test.registered {
				assert.Contains(t, log.String(), registeredMsg)
			} else {
				assert.NotContains(t, log.String(), registeredMsg)
			}
		})
	}
}

// TestContextImportError covers the outcome check behind `system config`:
// the server answers 200 even when it did not import the chosen context, so
// the command must fail for a context listed under erroredContexts or
// ignoredContexts (carrying the server's reason), and succeed only when the
// chosen context is reported as registered or connected.
func TestContextImportError(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		parseErr bool
		wantErr  string
	}{
		{
			name:    "chosen context errored with reason",
			body:    `{"registeredContexts":[],"connectedContexts":[],"ignoredContexts":[],"erroredContexts":[{"name":"minikube","error":"failed to save connection"}]}`,
			wantErr: `context "minikube" was not imported: failed to save connection`,
		},
		{
			name:    "chosen context ignored with reason",
			body:    `{"registeredContexts":[],"connectedContexts":[],"ignoredContexts":[{"name":"minikube","error":"Kubernetes context \"minikube\" is ignored."}],"erroredContexts":[]}`,
			wantErr: `context "minikube" was not imported: Kubernetes context "minikube" is ignored.`,
		},
		{
			name:    "chosen context errored without reason",
			body:    `{"registeredContexts":[],"connectedContexts":[],"ignoredContexts":[],"erroredContexts":[{"name":"minikube"}]}`,
			wantErr: `context "minikube" was not imported`,
		},
		{
			name: "chosen context registered, other context errored",
			body: `{"registeredContexts":[{"name":"minikube","connectionId":"11111111-1111-1111-1111-111111111111"}],` +
				`"connectedContexts":[],"ignoredContexts":[],"erroredContexts":[{"name":"staging","error":"failed to save connection"}]}`,
		},
		{
			name: "chosen context connected",
			body: `{"registeredContexts":[],"connectedContexts":[{"name":"minikube","connectionId":"11111111-1111-1111-1111-111111111111"}],` +
				`"ignoredContexts":[],"erroredContexts":[]}`,
		},
		{
			name:    "chosen context registered with error",
			body:    `{"registeredContexts":[{"name":"minikube","error":"failed to save connection"}],"connectedContexts":[],"ignoredContexts":[],"erroredContexts":[]}`,
			wantErr: `context "minikube" was not imported: failed to save connection`,
		},
		{
			name:    "chosen context connected with error",
			body:    `{"registeredContexts":[],"connectedContexts":[{"name":"minikube","error":"failed to save connection"}],"ignoredContexts":[],"erroredContexts":[]}`,
			wantErr: `context "minikube" was not imported: failed to save connection`,
		},
		{
			name:    "chosen context in none of the lists",
			body:    `{"registeredContexts":[{"name":"other"}],"connectedContexts":[],"ignoredContexts":[],"erroredContexts":[]}`,
			wantErr: `the server did not report context "minikube" as registered or connected`,
		},
		{
			name:     "unreadable answer",
			body:     `not-json`,
			parseErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response, err := parseK8sContextImportResponse([]byte(tt.body))
			if tt.parseErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			err = contextImportError(response, "minikube")
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}
