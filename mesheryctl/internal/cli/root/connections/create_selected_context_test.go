package connections

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/require"
)

// TestSetContextImportsOnlyTheChosenContext checks that registering one context
// of a kubeconfig that holds several sends that context's discovered id in
// selectedContexts. Without it, Meshery Server imports every context.
func TestSetContextImportsOnlyTheChosenContext(t *testing.T) {
	origTokenFlag := utils.TokenFlag
	t.Cleanup(func() {
		utils.StopMockery(t)
		utils.TokenFlag = origTokenFlag
	})
	testContext := utils.InitTestEnvironment(t)
	utils.TokenFlag = utils.GetToken(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig.yaml")
	require.NoError(t, os.WriteFile(kubeconfig, []byte("apiVersion: v1\nkind: Config\n"), 0o600))

	httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/system/kubernetes/contexts",
		httpmock.NewStringResponder(http.StatusOK, `[{"id":"id-prod","name":"prod"},{"id":"id-minikube","name":"minikube"}]`))

	var selected []string
	var hasSelection bool
	httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/system/kubernetes",
		func(req *http.Request) (*http.Response, error) {
			if err := req.ParseMultipartForm(1 << 20); err != nil {
				return nil, err
			}
			if values, ok := req.MultipartForm.Value["selectedContexts"]; ok {
				hasSelection = true
				if err := json.Unmarshal([]byte(values[0]), &selected); err != nil {
					return nil, err
				}
			}
			return httpmock.NewStringResponse(http.StatusOK,
				`{"registeredContexts":[{"name":"minikube","connectionId":"conn-1"}],"connectedContexts":[]}`), nil
		})

	contexts, err := getContexts(kubeconfig)
	require.NoError(t, err)
	require.Equal(t, []kubeconfigContext{{ID: "id-prod", Name: "prod"}, {ID: "id-minikube", Name: "minikube"}}, contexts)

	connectionID, err := setContext(kubeconfig, contexts[1])
	require.NoError(t, err)
	require.Equal(t, "conn-1", connectionID)
	require.True(t, hasSelection, "selectedContexts was not sent, so every context is imported")
	require.Equal(t, []string{"id-minikube"}, selected)
}

// TestGetContextsRejectsAContextWithoutID checks that a discovered context
// without an id is an error: without one, registration could not select it,
// and the server would import every context.
func TestGetContextsRejectsAContextWithoutID(t *testing.T) {
	origTokenFlag := utils.TokenFlag
	t.Cleanup(func() {
		utils.StopMockery(t)
		utils.TokenFlag = origTokenFlag
	})
	testContext := utils.InitTestEnvironment(t)
	utils.TokenFlag = utils.GetToken(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig.yaml")
	require.NoError(t, os.WriteFile(kubeconfig, []byte("apiVersion: v1\nkind: Config\n"), 0o600))

	httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/system/kubernetes/contexts",
		httpmock.NewStringResponder(http.StatusOK, `[{"id":"id-prod","name":"prod"},{"name":"minikube"}]`))

	_, err := getContexts(kubeconfig)
	require.ErrorContains(t, err, `context "minikube" has no id`)
}

// TestSetContextFailsWhenNothingIsImported checks that a response which
// imports no context is an error rather than a silent success.
func TestSetContextFailsWhenNothingIsImported(t *testing.T) {
	tests := []struct {
		name, response, wantErr string
	}{
		{
			name:     "stale context id or connection in another state",
			response: `{"registeredContexts":[],"connectedContexts":[],"ignoredContexts":[],"erroredContexts":[]}`,
			wantErr:  `did not report context "minikube" as registered or connected`,
		},
		{
			name:     "errored context",
			response: `{"registeredContexts":[],"connectedContexts":[],"ignoredContexts":[],"erroredContexts":[{"name":"minikube","error":"cluster unreachable"}]}`,
			wantErr:  `context "minikube" was not imported: cluster unreachable`,
		},
		{
			name:     "ignored context",
			response: `{"registeredContexts":[],"connectedContexts":[],"ignoredContexts":[{"name":"minikube","error":"Kubernetes context \"minikube\" is ignored."}],"erroredContexts":[]}`,
			wantErr:  `context "minikube" was not imported: Kubernetes context "minikube" is ignored.`,
		},
		{
			name:     "refresh of the existing connection failed",
			response: `{"registeredContexts":[{"name":"minikube","connectionId":"conn-1","error":"Failed to refresh Kubernetes context"}],"connectedContexts":[]}`,
			wantErr:  `context "minikube" was not imported: Failed to refresh Kubernetes context`,
		},
		{
			name:     "chosen context failed while another one registered",
			response: `{"registeredContexts":[{"name":"prod","connectionId":"conn-2"}],"connectedContexts":[],"ignoredContexts":[],"erroredContexts":[{"name":"minikube","error":"cluster unreachable"}]}`,
			wantErr:  `context "minikube" was not imported: cluster unreachable`,
		},
		{
			name:     "connected context whose refresh failed",
			response: `{"registeredContexts":[],"connectedContexts":[{"name":"minikube","connectionId":"conn-1","error":"Failed to refresh Kubernetes context"}]}`,
			wantErr:  `context "minikube" was not imported: Failed to refresh Kubernetes context`,
		},
		{
			name:     "chosen context ignored while another one registered",
			response: `{"registeredContexts":[{"name":"prod","connectionId":"conn-2"}],"connectedContexts":[],"ignoredContexts":[{"name":"minikube"}],"erroredContexts":[]}`,
			wantErr:  `context "minikube" was not imported`,
		},
		{
			name:     "chosen context absent while others registered",
			response: `{"registeredContexts":[{"name":"prod","connectionId":"conn-2"},{"name":"staging","connectionId":"conn-3"}],"connectedContexts":[]}`,
			wantErr:  `did not report context "minikube" as registered or connected`,
		},
		{
			name:     "another context's failure is not given as the reason",
			response: `{"registeredContexts":[],"connectedContexts":[],"ignoredContexts":[],"erroredContexts":[{"name":"prod","error":"cluster unreachable"}]}`,
			wantErr:  `did not report context "minikube" as registered or connected`,
		},
		{
			name:     "answer that cannot be read",
			response: `not json`,
			wantErr:  `unable to read the server's answer for context "minikube"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origTokenFlag := utils.TokenFlag
			t.Cleanup(func() {
				utils.StopMockery(t)
				utils.TokenFlag = origTokenFlag
			})
			testContext := utils.InitTestEnvironment(t)
			utils.TokenFlag = utils.GetToken(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)

			kubeconfig := filepath.Join(t.TempDir(), "kubeconfig.yaml")
			require.NoError(t, os.WriteFile(kubeconfig, []byte("apiVersion: v1\nkind: Config\n"), 0o600))
			httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/system/kubernetes",
				httpmock.NewStringResponder(http.StatusOK, tt.response))

			_, err := setContext(kubeconfig, kubeconfigContext{ID: "id-minikube", Name: "minikube"})
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// TestSetContextAcceptsARenamedContext checks that a context the server
// registered under another name still counts as imported.
func TestSetContextAcceptsARenamedContext(t *testing.T) {
	origTokenFlag := utils.TokenFlag
	t.Cleanup(func() {
		utils.StopMockery(t)
		utils.TokenFlag = origTokenFlag
	})
	testContext := utils.InitTestEnvironment(t)
	utils.TokenFlag = utils.GetToken(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)

	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig.yaml")
	require.NoError(t, os.WriteFile(kubeconfig, []byte("apiVersion: v1\nkind: Config\n"), 0o600))
	httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/system/kubernetes",
		httpmock.NewStringResponder(http.StatusOK,
			`{"registeredContexts":[{"name":"minikube-1","connectionId":"conn-1"}],"connectedContexts":[]}`))

	connectionID, err := setContext(kubeconfig, kubeconfigContext{ID: "id-minikube", Name: "minikube"})
	require.NoError(t, err)
	require.Empty(t, connectionID)
}
