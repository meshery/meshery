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

package root

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestVerboseConnectionDiagnostics(t *testing.T) {
	const child = "MESHERYCTL_DIAGNOSTICS_TEST_CHILD"
	if os.Getenv(child) == "1" {
		if !t.Run("execute", runVerboseConnectionDiagnostics) {
			os.Exit(1)
		}
		os.Exit(0)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestVerboseConnectionDiagnostics$")
	cmd.Env = append(os.Environ(), child+"=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if err != nil {
		t.Fatalf("diagnostics command failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr.Bytes())
	}

	var report struct {
		Components map[string]struct{ Status string } `json:"components"`
	}
	if err := json.Unmarshal(stdout, &report); err != nil || report.Components["operator"].Status != "DEPLOYED" {
		t.Fatalf("expected one JSON report with deployed Operator, got %q (%v)", stdout, err)
	}
	if !strings.Contains(stderr.String(), "Using config file:") {
		t.Fatalf("expected verbose configuration log on stderr, got %q", stderr.String())
	}
}

func runVerboseConnectionDiagnostics(t *testing.T) {
	utils.IsolateMesheryHome(t)
	configPath := utils.CopyMeshconfigFixture(t, filepath.Join("..", "..", "..", "pkg", "utils", "TestConfig.yaml"))
	utils.SetupCustomContextEnv(t, configPath)
	utils.StartMockery(t)
	t.Cleanup(func() { utils.StopMockery(t) })
	ctx := utils.NewTestHelper(t)
	utils.TokenFlag = utils.GetToken(t)

	const id = "11111111-1111-1111-1111-111111111111"
	for path, body := range map[string]string{
		"integrations/connections/" + id:     `{"id":"` + id + `","kind":"kubernetes"}`,
		"system/controllers/operator/status": `{"status":"DEPLOYED"}`,
		"system/controllers/meshsync/status": `{}`,
		"system/controllers/broker/status":   `{}`,
		"system/controllers/diagnostics":     `{"diagnostics":[]}`,
	} {
		if strings.HasPrefix(path, "system/") {
			path += "?connectionId=" + id
		}
		httpmock.RegisterResponder(http.MethodGet, ctx.BaseURL+"/api/"+path, httpmock.NewStringResponder(http.StatusOK, body))
	}

	RootCmd.SetArgs([]string{"connection", "view", id, "--diagnostics", "--verbose", "--config", utils.DefaultConfigPath})
	if err := Execute(); err != nil {
		t.Fatal(err)
	}
}
