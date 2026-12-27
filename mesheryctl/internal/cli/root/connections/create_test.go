package connections

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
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
func TestGetContextsPreservesInactiveToken(t *testing.T) {
	utils.SetupContextEnv(t)
	utils.StartMockery(t)
	defer utils.StopMockery(t)
	testContext := utils.NewTestHelper(t)
	originalToken := utils.TokenFlag
	defer func() { utils.TokenFlag = originalToken }()
	utils.TokenFlag = utils.GetToken(t)

	configFile := filepath.Join(t.TempDir(), "kubeconfig")
	if err := os.WriteFile(configFile, []byte("apiVersion: v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	httpmock.RegisterResponder(http.MethodPost, testContext.BaseURL+"/api/system/kubernetes/contexts",
		httpmock.NewStringResponder(http.StatusUnauthorized, `{"error":"token expired"}`))

	_, err := getContexts(configFile)
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	if got := meshkiterrors.GetCode(err); got != utils.ErrInactiveTokenCode {
		t.Fatalf("code = %q (err: %v), want %q", got, err, utils.ErrInactiveTokenCode)
	}
}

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

func TestRegisterEKSContext(t *testing.T) {
	const requested = "arn:aws:eks:us-east-1:123456789012:cluster/test"

	tests := []struct {
		name         string
		requested    string
		contexts     []string
		connectionID string
		wantError    string
		wantRegister bool
	}{
		{
			name:         "requested context registered",
			requested:    requested,
			contexts:     []string{"unrelated", requested},
			connectionID: "connection-123",
			wantRegister: true,
		},
		{
			name:      "requested context skipped",
			requested: requested,
			contexts:  []string{"unrelated"},
			wantError: "not available",
		},
		{
			name:      "no available contexts",
			requested: requested,
			wantError: "not available",
		},
		{
			name:         "registration not confirmed",
			requested:    requested,
			contexts:     []string{requested},
			wantRegister: true,
			wantError:    "did not confirm registration",
		},
		{
			name:      "missing current context",
			wantError: "no current context",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			registered := false

			discover := func(string) ([]string, error) {
				return tt.contexts, nil
			}

			register := func(_, context string) (string, error) {
				registered = true

				if context != requested {
					t.Fatalf("unexpected registered context: %q", context)
				}

				return tt.connectionID, nil
			}

			id, err := registerEKSContext(
				"kubeconfig.yaml",
				tt.requested,
				discover,
				register,
			)

			if tt.wantError != "" {
				if err == nil ||
					!strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("expected error containing %q, got %v",
						tt.wantError, err)
				}
			} else if err != nil || id != tt.connectionID {
				t.Fatalf("unexpected result: id=%q err=%v", id, err)
			}

			if registered != tt.wantRegister {
				t.Fatalf("registered=%v, want %v",
					registered, tt.wantRegister)
			}
		})
	}
}
