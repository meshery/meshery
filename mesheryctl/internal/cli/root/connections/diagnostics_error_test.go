package connections

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

// TestConnectionDiagnosticsReportsWhyARequestFailed checks that a failed
// request is reported with the cause the request layer gave (an expired
// session, the server's own error, an unreachable server) rather than a
// generic "could not look up" or "could not read" message.
func TestConnectionDiagnosticsReportsWhyARequestFailed(t *testing.T) {
	silenceUsage := ConnectionsCmd.SilenceUsage
	ConnectionsCmd.SilenceUsage = true
	t.Cleanup(func() { ConnectionsCmd.SilenceUsage = silenceUsage })

	const query = "?connectionId=" + connectionId
	const exact = `{"totalCount":1,"connections":[{"id":"` + connectionId + `","name":"cluster","kind":"kubernetes"}]}`

	tests := []struct {
		name, target string
		// responders maps a path to the status and body it answers with.
		responders map[string][2]string
		wantError  []string
		dropped    string
	}{
		{
			name:   "expired session on the UUID lookup",
			target: connectionId,
			responders: map[string][2]string{
				connectionApiPath + "/" + connectionId: {"401", `{"error":"session expired"}`},
			},
			wantError: []string{"401", "session expired"},
			dropped:   "could not look up the Kubernetes connection",
		},
		{
			name:   "server error on the name search",
			target: "cluster",
			responders: map[string][2]string{
				connectionApiPath + "?page=0&pageSize=100&search=cluster": {"500", `{"error":"database is locked"}`},
			},
			wantError: []string{"database is locked"},
			dropped:   "could not look up the Kubernetes connection",
		},
		{
			name:   "server error on a controller status",
			target: "cluster",
			responders: map[string][2]string{
				connectionApiPath + "?page=0&pageSize=100&search=cluster": {"200", exact},
				controllersAPI + "operator/status" + query:                {"500", `{"error":"operator status unavailable"}`},
			},
			wantError: []string{"operator status unavailable"},
			dropped:   "could not read Operator status",
		},
		{
			name:       "server unreachable",
			target:     "cluster",
			responders: map[string][2]string{},
			wantError:  []string{"Unable to connect to Meshery server"},
			dropped:    "could not look up the Kubernetes connection",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			t.Cleanup(func() { utils.StopMockery(t) })
			t.Cleanup(func() { utils.ResetCommandFlags(ConnectionsCmd, t) })
			stdout := utils.SetupMeshkitLoggerTesting(t, true)
			utils.TokenFlag = utils.GetToken(t)
			utils.IsolateMesheryHome(t)

			for path, answer := range tt.responders {
				status := http.StatusOK
				switch answer[0] {
				case "401":
					status = http.StatusUnauthorized
				case "500":
					status = http.StatusInternalServerError
				}
				httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/"+path, httpmock.NewStringResponder(status, answer[1]))
			}

			var stderr bytes.Buffer
			ConnectionsCmd.SetOut(stdout)
			ConnectionsCmd.SetErr(&stderr)
			t.Cleanup(func() {
				ConnectionsCmd.SetOut(nil)
				ConnectionsCmd.SetErr(nil)
			})

			ConnectionsCmd.SetArgs([]string{"view", tt.target, "--diagnostics"})
			err := ConnectionsCmd.Execute()
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tt.wantError {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not say %q", err, want)
				}
			}
			if strings.Contains(err.Error(), tt.dropped) {
				t.Errorf("error %q still replaces the cause with %q", err, tt.dropped)
			}
			if stdout.Len() != 0 {
				t.Errorf("expected no report on stdout, got %q", stdout)
			}
		})
	}
}
