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
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestSystemCheckComponentsWithMissingToken(t *testing.T) {
	const child = "MESHERYCTL_CHECK_MISSING_TOKEN_TEST_CHILD"
	if os.Getenv(child) == "1" {
		RootCmd.SetArgs([]string{"system", "check", "--components"})
		if Execute() != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request with a missing token: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	mesheryDir := utils.IsolateMesheryHome(t)
	meshconfig := fmt.Sprintf(`current-context: local
contexts:
  local:
    endpoint: %s
    token: default
    platform: kubernetes
tokens:
  - name: default
    location: auth.json
`, srv.URL)
	if err := os.WriteFile(filepath.Join(mesheryDir, "config.yaml"), []byte(meshconfig), 0o600); err != nil {
		t.Fatal(err)
	}

	// Start a fresh CLI process so it loads the isolated meshconfig at startup.
	cmd := exec.Command(os.Args[0], "-test.run=^TestSystemCheckComponentsWithMissingToken$")
	cmd.Env = append(os.Environ(), child+"=1")
	output, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
		t.Fatalf("expected exit code 1, got %v\n%s", err, output)
	}
	for _, want := range []string{
		"auth.json does not exist",
		"Log in with `mesheryctl system login`",
		"Error code: " + utils.ErrAttachAuthTokenCode,
	} {
		if !strings.Contains(string(output), want) {
			t.Errorf("expected output to contain %q, got:\n%s", want, output)
		}
	}
	if strings.Contains(string(output), "Meshery is not running or there is a network issue") {
		t.Errorf("unexpected connectivity diagnosis:\n%s", output)
	}
}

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

func TestVerboseSignupJSON(t *testing.T) {
	const child = "MESHERYCTL_SIGNUP_JSON_VERBOSE_TEST_CHILD"
	if os.Getenv(child) == "1" {
		if !t.Run("execute", runVerboseSignupJSON) {
			os.Exit(1)
		}
		os.Exit(0)
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestVerboseSignupJSON$")
	cmd.Env = append(os.Environ(), child+"=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if err != nil {
		t.Fatalf("signup start -o json --verbose failed: %v\nstdout: %s\nstderr: %s", err, stdout, stderr.Bytes())
	}

	var got struct {
		Status   string `json:"status"`
		SignupID string `json:"signupId"`
		Email    string `json:"email"`
	}
	if err := json.Unmarshal(stdout, &got); err != nil || got.Status != "code_sent" || got.Email != "jane@example.com" {
		t.Fatalf("expected clean JSON stdout with status=code_sent, got %q (err=%v)", stdout, err)
	}
	if !strings.Contains(stderr.String(), "Using config file:") {
		t.Fatalf("expected verbose configuration log on stderr, got %q", stderr.String())
	}
}

func runVerboseSignupJSON(t *testing.T) {
	utils.IsolateMesheryHome(t)
	signupID := uuid.Must(uuid.NewV4()).String()

	cloudSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/identity/signup-challenges":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"challenge":"asc1.AAAAAAAAAAAAAAAAAAAAAA.8.1700000000.AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","algorithm":"sha256-leading-zero-bits","difficulty":8,"expiresAt":"2099-01-01T00:00:00Z"}`))
		case "/api/identity/signups":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"` + signupID + `","status":"pending_verification","email":"jane@example.com","clientName":"mesheryctl","verification":{"method":"code","channel":"email","attemptsRemaining":5,"resendsRemaining":3,"resendAvailableAt":"2099-01-01T00:00:00Z"},"expiresAt":"2099-01-01T01:00:00Z"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer cloudSrv.Close()

	mesherySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/system/version":
			w.WriteHeader(http.StatusOK)
		case "/api/providers":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"cloud-key":{"providerName":"Meshery Cloud","providerUrl":"` + cloudSrv.URL + `"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mesherySrv.Close()

	dir := t.TempDir()
	pwPath := filepath.Join(dir, "pw.txt")
	if err := os.WriteFile(pwPath, []byte("correct horse battery"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	cfgYAML := "contexts:\n  local:\n    endpoint: " + mesherySrv.URL + "\n    token: default\n    platform: docker\n    components: []\n    channel: stable\n    version: latest\ncurrent-context: local\ntokens:\n  - location: " + filepath.Join(dir, "auth.json") + "\n    name: default\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	RootCmd.SetArgs([]string{
		"system", "signup", "start",
		"-p", "cloud-key",
		"--email", "jane@example.com",
		"--first-name", "Jane",
		"--last-name", "Doe",
		"--password-file", pwPath,
		"-o", "json",
		"--verbose",
		"--config", cfgPath,
	})
	if err := Execute(); err != nil {
		t.Fatal(err)
	}
}
