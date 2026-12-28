package connections

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
)

const (
	transitionTestID = "0f6b2c1e-4a5d-4e8f-9b7a-3c2d1e0f9a8b"

	transitionTestConnection = `{"id":"` + transitionTestID + `","name":"minikube","kind":"kubernetes","status":"registered"}`

	// The older copy allows a move the current definition does not.
	transitionTestDefinitions = `{"connectionDefinitions":[{"kind":"kubernetes"},
		{"kind":"kubernetes","createdAt":"2024-01-01T00:00:00Z","transitionMap":{"registered":[{"nextState":"deleted"}]}},
		{"kind":"kubernetes","createdAt":"2025-01-01T00:00:00Z","transitionMap":{
		"registered":[{"nextState":"connected","description":"Connects to the cluster."},{"nextState":"ignored"}],"maintenance":[]}}]}`
)

func TestConnectionTransition(t *testing.T) {
	connectionURL := "/" + connectionApiPath + "/" + transitionTestID
	definitionsURL := "/" + connectionDefinitionApiPath + "?kind=kubernetes&pagesize=all"

	type answer struct {
		status int
		body   string
	}
	tests := []struct {
		name       string
		args       []string
		responders map[string]answer // "METHOD path" -> answer
		wantPut    string            // body the PUT must carry; empty means no PUT
		wantOut    []string
		wantCode   string
		wantError  []string
	}{
		{
			name: "lists the moves from the current status",
			args: []string{"transition", transitionTestID},
			responders: map[string]answer{
				"GET " + connectionURL:  {200, transitionTestConnection},
				"GET " + definitionsURL: {200, transitionTestDefinitions},
			},
			wantOut: []string{
				"Connection minikube (kubernetes) is registered",
				"NEXT STATUS  DESCRIPTION",
				"connected    Connects to the cluster.",
				"ignored      N/A",
			},
		},
		{
			name: "moves to an allowed status",
			args: []string{"transition", transitionTestID, "connected"},
			responders: map[string]answer{
				"GET " + connectionURL:  {200, transitionTestConnection},
				"GET " + definitionsURL: {200, transitionTestDefinitions},
				"PUT " + connectionURL:  {200, ""},
			},
			wantPut: `{"status":"connected"}`,
			wantOut: []string{"Connection minikube moved from registered to connected"},
		},
		{
			name: "finds the connection by name",
			args: []string{"transition", "minikube", "ignored"},
			responders: map[string]answer{
				"GET /" + connectionApiPath + "?pagesize=all&search=minikube": {200, `{"page":0,"pageSize":0,"totalCount":1,"connections":[` + transitionTestConnection + `]}`},
				"GET " + definitionsURL: {200, transitionTestDefinitions},
				"PUT " + connectionURL:  {200, ""},
			},
			wantPut: `{"status":"ignored"}`,
			wantOut: []string{"Connection minikube moved from registered to ignored"},
		},
		{
			name: "a name that only contains the given text is not changed",
			args: []string{"transition", "mini", "ignored"},
			responders: map[string]answer{
				"GET /" + connectionApiPath + "?pagesize=all&search=mini": {200, `{"connections":[` + transitionTestConnection + `]}`},
				"GET " + definitionsURL:                                   {200, transitionTestDefinitions},
				"PUT " + connectionURL:                                    {200, ""},
			},
			wantCode:  utils.ErrNotFoundCode,
			wantError: []string{"no connection found for the given name or ID: mini"},
		},
		{
			name: "a status the definition does not allow is refused before any update",
			args: []string{"transition", transitionTestID, "deleted"},
			responders: map[string]answer{
				"GET " + connectionURL:  {200, transitionTestConnection},
				"GET " + definitionsURL: {200, transitionTestDefinitions},
				"PUT " + connectionURL:  {200, ""},
			},
			wantCode:  utils.ErrInvalidArgumentCode,
			wantError: []string{`a kubernetes connection cannot move from "registered" to "deleted"`, "Allowed: connected, ignored"},
		},
		{
			name: "a status without moves is reported",
			args: []string{"transition", transitionTestID},
			responders: map[string]answer{
				"GET " + connectionURL:  {200, strings.Replace(transitionTestConnection, `"registered"`, `"maintenance"`, 1)},
				"GET " + definitionsURL: {200, transitionTestDefinitions},
			},
			wantOut: []string{"Connection minikube (kubernetes) is maintenance", "No moves are allowed from maintenance for a kubernetes connection"},
		},
		{
			name: "an unknown connection ID is not found",
			args: []string{"transition", transitionTestID, "connected"},
			responders: map[string]answer{
				"GET " + connectionURL: {404, `{"error":"not found"}`},
			},
			wantCode:  utils.ErrNotFoundCode,
			wantError: []string{"no connection found for the given name or ID: " + transitionTestID},
		},
		{
			name: "a kind without a state machine is not found",
			args: []string{"transition", transitionTestID},
			responders: map[string]answer{
				"GET " + connectionURL:  {200, transitionTestConnection},
				"GET " + definitionsURL: {200, `{"page":0,"pageSize":0,"totalCount":0,"connectionDefinitions":[]}`},
			},
			wantCode:  utils.ErrNotFoundCode,
			wantError: []string{`no connection definition with status transitions is registered for kind "kubernetes"`},
		},
		{
			name: "a failed update is returned as is",
			args: []string{"transition", transitionTestID, "connected"},
			responders: map[string]answer{
				"GET " + connectionURL:  {200, transitionTestConnection},
				"GET " + definitionsURL: {200, transitionTestDefinitions},
				"PUT " + connectionURL:  {500, `{"error":"failed to save"}`},
			},
			wantPut:  `{"status":"connected"}`,
			wantCode: utils.ErrMesheryServerInternalErrorCode,
		},
		{
			name:      "a connection is required",
			args:      []string{"transition"},
			wantCode:  utils.ErrInvalidArgumentCode,
			wantError: []string{"[connection-name|connection-id] isn't specified"},
		},
		{
			name:      "extra arguments are refused",
			args:      []string{"transition", transitionTestID, "connected", "extra"},
			wantCode:  utils.ErrInvalidArgumentCode,
			wantError: []string{"too many arguments specified"},
		},
		{
			name:      "an empty status is refused",
			args:      []string{"transition", transitionTestID, " "},
			wantCode:  utils.ErrInvalidArgumentCode,
			wantError: []string{"[status] is empty"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			t.Cleanup(func() { utils.StopMockery(t) })
			t.Cleanup(func() { utils.ResetCommandFlags(ConnectionsCmd, t) })
			stdout := utils.SetupMeshkitLoggerTesting(t, false)
			utils.TokenFlag = utils.GetToken(t)
			utils.IsolateMesheryHome(t)

			var putBodies []string
			for key, a := range tt.responders {
				method, path, _ := strings.Cut(key, " ")
				a := a
				httpmock.RegisterResponder(method, testContext.BaseURL+path, func(req *http.Request) (*http.Response, error) {
					if method == http.MethodPut {
						body, _ := io.ReadAll(req.Body)
						putBodies = append(putBodies, string(body))
					}
					return httpmock.NewStringResponse(a.status, a.body), nil
				})
			}

			var stderr bytes.Buffer
			ConnectionsCmd.SetOut(stdout)
			ConnectionsCmd.SetErr(&stderr)
			t.Cleanup(func() {
				ConnectionsCmd.SetOut(nil)
				ConnectionsCmd.SetErr(nil)
			})

			ConnectionsCmd.SetArgs(tt.args)
			err := ConnectionsCmd.Execute()

			switch {
			case tt.wantPut == "" && len(putBodies) != 0:
				t.Errorf("expected no update, got PUT %v", putBodies)
			case tt.wantPut != "" && (len(putBodies) != 1 || putBodies[0] != tt.wantPut):
				t.Errorf("PUT bodies = %v, want [%s]", putBodies, tt.wantPut)
			}

			if tt.wantCode != "" {
				if err == nil {
					t.Fatalf("expected error %s, got none (output %q)", tt.wantCode, stdout)
				}
				if got := meshkiterrors.GetCode(err); got != tt.wantCode {
					t.Fatalf("error code = %s, want %s (%v)", got, tt.wantCode, err)
				}
				for _, want := range tt.wantError {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q does not say %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(stdout.String(), want) {
					t.Errorf("output %q does not contain %q", stdout, want)
				}
			}
		})
	}
}
