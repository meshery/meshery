package connections

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

// TestConnectionIDForContext exercises the connection-id resolution that backs
// the `connection create` -> `connection view`/`connection delete` handoff. The
// id must be resolved by an EXACT context-name match; a multi-context kubeconfig
// registers every context in one response, so an arbitrary fallback could return
// a different context's id than the one the user selected (the "arbitrary
// conn-id" review fix). When the server does not echo the requested context the
// function must return "" rather than guess.
func TestConnectionIDForContext(t *testing.T) {
	const (
		minikubeID = "aaaaaaaa-1111-1111-1111-111111111111"
		otherID    = "bbbbbbbb-2222-2222-2222-222222222222"
	)

	tests := []struct {
		name     string
		response saveK8sContextResponse
		cname    string
		want     string
	}{
		{
			name: "exact match in registeredContexts returns its id (positive path)",
			response: saveK8sContextResponse{
				RegisteredContexts: []registeredK8sContext{
					{Name: "minikube", ConnectionID: minikubeID},
				},
			},
			cname: "minikube",
			want:  minikubeID,
		},
		{
			name: "exact match in connectedContexts returns its id",
			response: saveK8sContextResponse{
				ConnectedContexts: []registeredK8sContext{
					{Name: "minikube", ConnectionID: minikubeID},
				},
			},
			cname: "minikube",
			want:  minikubeID,
		},
		{
			name: "multi-context response returns the requested context, not the first",
			response: saveK8sContextResponse{
				RegisteredContexts: []registeredK8sContext{
					{Name: "prod-cluster", ConnectionID: otherID},
					{Name: "minikube", ConnectionID: minikubeID},
				},
			},
			cname: "minikube",
			want:  minikubeID,
		},
		{
			name: "requested context not echoed returns empty, never an arbitrary id",
			response: saveK8sContextResponse{
				RegisteredContexts: []registeredK8sContext{
					{Name: "prod-cluster", ConnectionID: otherID},
					{Name: "staging", ConnectionID: "cccccccc-3333-3333-3333-333333333333"},
				},
			},
			cname: "minikube",
			want:  "",
		},
		{
			name: "name matches but id empty returns empty",
			response: saveK8sContextResponse{
				RegisteredContexts: []registeredK8sContext{
					{Name: "minikube", ConnectionID: ""},
				},
			},
			cname: "minikube",
			want:  "",
		},
		{
			name:     "empty response returns empty",
			response: saveK8sContextResponse{},
			cname:    "minikube",
			want:     "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := connectionIDForContext(tt.response, tt.cname); got != tt.want {
				t.Fatalf("connectionIDForContext(%q) = %q, want %q", tt.cname, got, tt.want)
			}
		})
	}
}

// TestSaveK8sContextResponseWireContract pins the camelCase wire tags the CLI
// parses off the server's /api/system/kubernetes response. If a tag drifts to
// snake_case the id resolution silently returns "" and the create->view/delete
// handoff regresses without a compile error, so assert the contract directly.
func TestSaveK8sContextResponseWireContract(t *testing.T) {
	const body = `{
		"connectedContexts": [
			{"name": "minikube", "connectionId": "aaaaaaaa-1111-1111-1111-111111111111"}
		],
		"registeredContexts": [
			{"name": "prod-cluster", "connectionId": "bbbbbbbb-2222-2222-2222-222222222222"}
		]
	}`

	var response saveK8sContextResponse
	if err := json.Unmarshal([]byte(body), &response); err != nil {
		t.Fatalf("failed to unmarshal server response: %v", err)
	}

	if got, want := connectionIDForContext(response, "minikube"), "aaaaaaaa-1111-1111-1111-111111111111"; got != want {
		t.Fatalf("connectionIDForContext(minikube) = %q, want %q", got, want)
	}
	if got, want := connectionIDForContext(response, "prod-cluster"), "bbbbbbbb-2222-2222-2222-222222222222"; got != want {
		t.Fatalf("connectionIDForContext(prod-cluster) = %q, want %q", got, want)
	}
}

// TestCreateConnectionArgs verifies that connection create rejects positional
// arguments while accepting each supported connection type without arguments.
// It also checks that missing and unsupported connection types remain invalid.
func TestCreateConnectionArgs(t *testing.T) {
	previousType := connectionType
	t.Cleanup(func() {
		connectionType = previousType
	})

	tests := []struct {
		name           string
		connectionType string
		args           []string
		wantErr        bool
	}{
		{
			name:           "accepts minikube without positional arguments",
			connectionType: "minikube",
		},
		{
			name:           "accepts aks without positional arguments",
			connectionType: "aks",
		},
		{
			name:           "accepts eks without positional arguments",
			connectionType: "eks",
		},
		{
			name:           "accepts gke without positional arguments",
			connectionType: "gke",
		},
		{
			name:           "rejects one positional argument",
			connectionType: "minikube",
			args:           []string{"hello"},
			wantErr:        true,
		},
		{
			name:           "rejects multiple positional arguments",
			connectionType: "minikube",
			args:           []string{"hello", "world"},
			wantErr:        true,
		},
		{
			name:    "rejects missing connection type",
			wantErr: true,
		},
		{
			name:           "rejects unsupported connection type",
			connectionType: "invalid",
			wantErr:        true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			connectionType = tt.connectionType

			err := createConnectionCmd.Args(createConnectionCmd, tt.args)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Args() error = %v, wantErr = %v", err, tt.wantErr)
			}
		})
	}
}

// TestCreateConnectionReportsImportOutcome runs `connection create` against the
// per-context answer of /api/system/kubernetes. The server answers 200 even when
// it did not import the selected context, so the command must read the outcome
// from the body instead of reporting the connection as created.
func TestCreateConnectionReportsImportOutcome(t *testing.T) {
	const kubeconfig = `apiVersion: v1
kind: Config
current-context: minikube
clusters:
- name: minikube
  cluster:
    server: https://192.168.49.2:8443
contexts:
- name: minikube
  context:
    cluster: minikube
    user: minikube
users:
- name: minikube
  user:
    token: test-token
`

	tests := []struct {
		name     string
		response string
		wantErr  string
	}{
		{
			name:     "given the server registers the context when connection create then no error is returned",
			response: "create.connection.registered.api.response.golden",
		},
		{
			name:     "given the server cannot save the context when connection create then its reason is returned",
			response: "create.connection.errored.api.response.golden",
			wantErr:  `context "minikube" was not imported: failed to save connection`,
		},
		{
			name:     "given the server ignores the context when connection create then its reason is returned",
			response: "create.connection.ignored.api.response.golden",
			wantErr:  `context "minikube" was not imported: Kubernetes context "minikube" is ignored.`,
		},
		{
			name:     "given the server lists the context in none of its lists when connection create then an error is returned",
			response: "create.connection.unlisted.api.response.golden",
			wantErr:  `the server did not report context "minikube" as registered or connected`,
		},
		{
			name:     "given the server's answer cannot be read when connection create then an error is returned",
			response: "create.connection.unreadable.api.response.golden",
			wantErr:  `unable to read the server's answer for context "minikube"`,
		},
	}

	currDir := utils.CallerDir(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			previousKubeConfig, previousConfigPath := utils.KubeConfig, utils.ConfigPath
			t.Cleanup(func() {
				utils.KubeConfig, utils.ConfigPath = previousKubeConfig, previousConfigPath
			})
			utils.KubeConfig = filepath.Join(dir, "config")
			utils.ConfigPath = filepath.Join(dir, "kubeconfig.yaml")
			if err := os.WriteFile(utils.KubeConfig, []byte(kubeconfig), 0600); err != nil {
				t.Fatal(err)
			}

			_, err := utils.RunMesheryctlCommand(t, utils.MesheryCommandRun{
				Cmd:        ConnectionsCmd,
				Args:       []string{"create", "--type", "minikube"},
				CommandDir: currDir,
				Mocks: []utils.MockURL{
					{
						Method:   http.MethodPost,
						URL:      "/api/system/kubernetes/contexts",
						Response: "create.connection.contexts.api.response.golden",
					},
					{
						Method:   http.MethodPost,
						URL:      "/api/system/kubernetes",
						Response: tt.response,
					},
				},
			})

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("connection create failed: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("connection create reported success for a context the server did not import")
			}
			if got := meshkiterrors.GetCode(err); got != utils.ErrSetKubernetesContextCode {
				t.Errorf("error code = %q, want %q", got, utils.ErrSetKubernetesContextCode)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %q, want it to contain %q", err.Error(), tt.wantErr)
			}
		})
	}
}
