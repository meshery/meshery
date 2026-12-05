// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package connections

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestConnectionDiagnosticsExport(t *testing.T) {
	silenceUsage := ConnectionsCmd.SilenceUsage
	ConnectionsCmd.SilenceUsage = true
	t.Cleanup(func() { ConnectionsCmd.SilenceUsage = silenceUsage })

	const unreachable = `{"code":"broker_unreachable","severity":"warning","summary":"raw-error","description":"fake-token","endpoint":"private.example:4222","remediation":["fake-kubeconfig"]}`
	const networking = `{"code":"broker_networking","severity":"info","summary":"Broker networking: Direct endpoint","endpoint":"private.example:4222"}`
	const unreachableStep = `{"code":"broker_unreachable","nextStep":"Check that the Broker is running and reachable from Meshery Server."}`
	const networkingStep = `{"code":"broker_networking","nextStep":"Review the Broker transport in the connection details."}`
	const exact = `{"id":"` + connectionId + `","name":"private-connection","kind":"kubernetes"}`
	const partial = `{"id":"22222222-2222-2222-2222-222222222222","name":"private-connection-backup","kind":"kubernetes"}`
	const duplicate = `{"id":"33333333-3333-3333-3333-333333333333","name":"private-connection","kind":"kubernetes"}`
	const nonKubernetes = `{"id":"44444444-4444-4444-4444-444444444444","name":"private-connection","kind":"prometheus"}`
	const uuidName = "22222222-2222-2222-2222-222222222222"
	partials := make([]string, 100)
	for i := range partials {
		partials[i] = fmt.Sprintf(`{"id":"f0000000-0000-0000-0000-%012d","name":"private-connection-backup","kind":"kubernetes"}`, i)
	}
	tests := []struct {
		name, findings, brokerStatus, brokerVersion string
		wantBroker, wantDiagnostics                 string
		save, healthy                               bool
		pages                                       []string
		wantError, target                           string
		idStatus, lastPageCount                     int
	}{
		{
			name: "healthy exact name on a later page", findings: "[" + networking + "]",
			brokerStatus: "Connected private.example:4222", brokerVersion: "v2.11.0",
			wantBroker: `{"status":"CONNECTED","version":"v2.11.0"}`, wantDiagnostics: "[" + networkingStep + "]",
			save: true, healthy: true,
			pages: []string{strings.Join(partials, ","), nonKubernetes + "," + exact},
		},
		{
			name: "unreachable", findings: "[" + unreachable + "," + networking + "]",
			brokerStatus: "Running", brokerVersion: "v2.11.0",
			wantBroker: `{"status":"RUNNING","version":"v2.11.0"}`, wantDiagnostics: "[" + unreachableStep + "," + networkingStep + "]",
			save: true,
		},
		{
			name: "sensitive values on stdout", findings: "[" + networking + `,{"code":"fake-secret","summary":"fake-environment"}]`,
			brokerStatus: "Connected private.example:4222", brokerVersion: "v2.11.0+fake-credential",
			wantBroker: `{"status":"CONNECTED"}`, wantDiagnostics: "[" + networkingStep + "]", healthy: true,
		},
		{name: "partial match", pages: []string{partial}, wantError: "no matching Kubernetes connection"},
		{
			name: "duplicate exact names across pages", wantError: "use the connection UUID",
			pages: []string{strings.Join(partials[:99], ",") + "," + exact, duplicate},
		},
		{
			name: "UUID miss falls through to exact name", target: uuidName, idStatus: http.StatusNotFound,
			pages:           []string{`{"id":"` + connectionId + `","name":"` + uuidName + `","kind":"kubernetes"}`},
			wantDiagnostics: "[]", findings: "[]", brokerStatus: "Running", wantBroker: `{"status":"RUNNING"}`,
		},
		{
			name: "UUID lookup failure does not fall through", target: uuidName,
			idStatus: http.StatusInternalServerError, wantError: "could not look up the Kubernetes connection",
		},
		{
			name: "listing count changes", wantError: "use the connection UUID", lastPageCount: 102,
			pages: []string{strings.Join(partials, ","), exact},
		},
		{
			name: "listing repeats a candidate", wantError: "use the connection UUID",
			pages: []string{strings.Join(partials[:99], ",") + "," + exact, partials[0]},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			t.Cleanup(func() { utils.StopMockery(t) })
			t.Cleanup(func() { utils.ResetCommandFlags(ConnectionsCmd, t) })
			stdout := utils.SetupMeshkitLoggerTesting(t, true)
			runPrompt := runSelectPrompt
			runSelectPrompt = func(string, []string) (int, error) {
				t.Fatal("diagnostics invoked the connection picker")
				return 0, nil
			}
			t.Cleanup(func() { runSelectPrompt = runPrompt })
			utils.TokenFlag = utils.GetToken(t)
			mesheryDir := utils.IsolateMesheryHome(t)

			register := func(path, body string) {
				httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/"+path, httpmock.NewStringResponder(http.StatusOK, body))
			}
			target := connectionId
			if tt.target != "" {
				target = tt.target
				httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/"+connectionApiPath+"/"+target, httpmock.NewStringResponder(tt.idStatus, ""))
			} else if len(tt.pages) == 0 {
				register(connectionApiPath+"/"+connectionId, fmt.Sprintf(`{"id":%q,"name":"private-connection","kind":"kubernetes","metadata":{"environment":"fake-environment","kubeconfig":"fake-kubeconfig"}}`, connectionId))
			}
			if len(tt.pages) > 0 {
				if tt.target == "" {
					target = "private-connection"
				}
				total := (len(tt.pages)-1)*100 + strings.Count(tt.pages[len(tt.pages)-1], `"id":`)
				for page, records := range tt.pages {
					listPath := fmt.Sprintf("%s?kind=kubernetes&order=createdAt+asc&page=%d&pageSize=100&search=%s", connectionApiPath, page, target)
					if page == len(tt.pages)-1 && tt.lastPageCount != 0 {
						total = tt.lastPageCount
					}
					register(listPath, fmt.Sprintf(`{"totalCount":%d,"connections":[%s]}`, total, records))
				}
			}
			query := "?connectionId=" + connectionId
			register(controllersAPI+"operator/status"+query, fmt.Sprintf(`{"status":"DEPLOYED","version":"v1.2.3","connectionId":%q}`, connectionId))
			meshSyncStatus, wantMeshSyncStatus := "Connected private.example:4222", "CONNECTED"
			if tt.name == "unreachable" {
				meshSyncStatus, wantMeshSyncStatus = "Running", "RUNNING"
			}
			register(controllersAPI+"meshsync/status"+query, fmt.Sprintf(`{"status":%q,"version":"1.0.1"}`, meshSyncStatus))
			register(controllersAPI+"broker/status"+query, fmt.Sprintf(`{"status":%q,"version":%q,"name":"private-connection"}`, tt.brokerStatus, tt.brokerVersion))
			register(controllersAPI+"diagnostics"+query, fmt.Sprintf(`{"connectionId":%q,"healthy":%t,"diagnostics":%s}`, connectionId, tt.healthy, tt.findings))

			var stderr bytes.Buffer
			ConnectionsCmd.SetOut(stdout)
			ConnectionsCmd.SetErr(&stderr)
			t.Cleanup(func() {
				ConnectionsCmd.SetOut(nil)
				ConnectionsCmd.SetErr(nil)
			})

			args := []string{"view", target, "--diagnostics"}
			if tt.save {
				args = append(args, "--output-format", "json", "--save")
			}
			ConnectionsCmd.SetArgs(args)
			err := ConnectionsCmd.Execute()
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) || stdout.Len() != 0 {
					t.Fatalf("expected %q and empty stdout, got error %v and stdout %q", tt.wantError, err, stdout)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}

			want := fmt.Sprintf(`{"components":{"broker":%s,"meshSync":{"status":%q,"version":"1.0.1"},"operator":{"status":"DEPLOYED","version":"v1.2.3"}},"diagnostics":%s}`, tt.wantBroker, wantMeshSyncStatus, tt.wantDiagnostics)
			assertDiagnosticJSON(t, stdout.Bytes(), want)
			if tt.save {
				files, err := filepath.Glob(filepath.Join(mesheryDir, "connection-diagnostics-*.json"))
				if err != nil || len(files) != 1 {
					t.Fatalf("expected one diagnostics file, got %v (%v)", files, err)
				}
				saved, err := os.ReadFile(files[0])
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(saved, stdout.Bytes()) {
					t.Fatal("saved report differs from stdout")
				}
			}
			for _, value := range []string{connectionId, "private-connection", "private.example", "fake-token", "fake-secret", "fake-credential", "fake-kubeconfig", "raw-error", "fake-environment"} {
				if strings.Contains(stdout.String(), value) {
					t.Errorf("report contains excluded value %q", value)
				}
			}
		})
	}
}

func assertDiagnosticJSON(t *testing.T, data []byte, want string) {
	t.Helper()
	var actual, expected bytes.Buffer
	if err := json.Compact(&actual, data); err != nil {
		t.Fatalf("invalid JSON report: %v", err)
	}
	if err := json.Compact(&expected, []byte(want)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual.Bytes(), expected.Bytes()) {
		t.Errorf("report = %s\nwant: %s", actual.Bytes(), expected.Bytes())
	}
}
