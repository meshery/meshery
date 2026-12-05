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
	const brokerFinding = `{"code":"broker_unreachable","summary":"raw-error","description":"fake-token","endpoint":"private.example:4222","remediation":["fake-kubeconfig"]}`
	const brokerStep = `"code": "broker_unreachable",
      "nextStep": "Check that the Broker is running and reachable from Meshery Server."`
	tests := []struct {
		name, findings, brokerStatus, brokerVersion string
		wantBroker, wantDiagnostics                 string
		save                                        bool
	}{
		{"healthy", "[]", "Connected", "v2.11.0", `{"status":"CONNECTED","version":"v2.11.0"}`, "[]", false},
		{"unreachable", "[" + brokerFinding + "]", "Running", "v2.11.0", `{"status":"RUNNING","version":"v2.11.0"}`, "[{" + brokerStep + "}]", false},
		{"sensitive values", "[" + brokerFinding + `,{"code":"fake-secret","summary":"fake-environment"}]`, "Connected private.example:4222", "v2.11.0+fake-credential", `{"status":"CONNECTED"}`, "[{" + brokerStep + "}]", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			t.Cleanup(func() { utils.StopMockery(t) })
			t.Cleanup(func() { utils.ResetCommandFlags(ConnectionsCmd, t) })
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			utils.TokenFlag = utils.GetToken(t)
			mesheryDir := utils.IsolateMesheryHome(t)

			register := func(path, body string) {
				httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/"+path, httpmock.NewStringResponder(http.StatusOK, body))
			}
			register(connectionApiPath+"/"+connectionId, fmt.Sprintf(`{"id":%q,"name":"private-connection","kind":"kubernetes","metadata":{"environment":"fake-environment","kubeconfig":"fake-kubeconfig"}}`, connectionId))
			query := "?connectionId=" + connectionId
			register(controllersAPI+"operator/status"+query, fmt.Sprintf(`{"status":"DEPLOYED","version":"v1.2.3","connectionId":%q}`, connectionId))
			register(controllersAPI+"meshsync/status"+query, `{"status":"Connected","version":"1.0.1"}`)
			register(controllersAPI+"broker/status"+query, fmt.Sprintf(`{"status":%q,"version":%q,"name":"private-connection"}`, tt.brokerStatus, tt.brokerVersion))
			register(controllersAPI+"diagnostics"+query, fmt.Sprintf(`{"connectionId":%q,"healthy":true,"diagnostics":%s}`, connectionId, tt.findings))

			var stdout, stderr bytes.Buffer
			ConnectionsCmd.SetOut(&stdout)
			ConnectionsCmd.SetErr(&stderr)
			t.Cleanup(func() {
				ConnectionsCmd.SetOut(nil)
				ConnectionsCmd.SetErr(nil)
			})

			args := []string{"view", connectionId, "--diagnostics"}
			if tt.save {
				args = append(args, "--output-format", "json", "--save")
			}
			ConnectionsCmd.SetArgs(args)
			if err := ConnectionsCmd.Execute(); err != nil {
				t.Fatal(err)
			}

			want := fmt.Sprintf(`{"components":{"broker":%s,"meshSync":{"status":"CONNECTED","version":"1.0.1"},"operator":{"status":"DEPLOYED","version":"v1.2.3"}},"diagnostics":%s}`, tt.wantBroker, tt.wantDiagnostics)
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
