package filter

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
)

func TestDeleteCmd(t *testing.T) {
	// create a test helper
	testContext := utils.NewTestHelper(t)

	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	testcase := []utils.MesheryMultiURLCommamdTest{
		{
			Name: "Delete Kuma-Test",
			Args: []string{"delete", "c0c6035a-b1b9-412d-aab2-4ed1f1d51f84"},
			URLs: []utils.MockURL{
				{
					Method:       "DELETE",
					URL:          testContext.BaseURL + "/api/filter/c0c6035a-b1b9-412d-aab2-4ed1f1d51f84",
					Response:     "delete.kuma.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "delete.kuma.output.golden",
			ExpectError:      false,
		}, {
			Name: "Delete RolloutAndIstio",
			Args: []string{"delete", "RolloutAndIstio"},
			URLs: []utils.MockURL{
				{
					Method:       "DELETE",
					URL:          testContext.BaseURL + "/api/filter/d0e09134-acb6-4c71-b051-3d5611653f70",
					Response:     "delete.rollout.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000&search=RolloutAndIstio",
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "delete.rollout.output.golden",
			ExpectError:      false,
		}, {
			Name: "Delete unique name prefix",
			Args: []string{"delete", "Rollout"},
			URLs: []utils.MockURL{
				{
					Method:       "DELETE",
					URL:          testContext.BaseURL + "/api/filter/d0e09134-acb6-4c71-b051-3d5611653f70",
					Response:     "delete.rollout.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000&search=Rollout",
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "delete.rollout.output.golden",
			ExpectError:      false,
		}, {
			Name: "Delete padded Kuma-Test ID",
			Args: []string{"delete", "  c0c6035a-b1b9-412d-aab2-4ed1f1d51f84  "},
			URLs: []utils.MockURL{
				{
					Method:       "DELETE",
					URL:          testContext.BaseURL + "/api/filter/c0c6035a-b1b9-412d-aab2-4ed1f1d51f84",
					Response:     "delete.kuma.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "delete.kuma.output.golden",
			ExpectError:      false,
		}, {
			Name: "Delete padded RolloutAndIstio name",
			Args: []string{"delete", "  RolloutAndIstio  "},
			URLs: []utils.MockURL{
				{
					Method:       "DELETE",
					URL:          testContext.BaseURL + "/api/filter/d0e09134-acb6-4c71-b051-3d5611653f70",
					Response:     "delete.rollout.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000&search=RolloutAndIstio",
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "delete.rollout.output.golden",
			ExpectError:      false,
		}, {
			Name: "Delete unknown padded name trims error",
			Args: []string{"delete", "  no-such-filter  "},
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError:   true,
			ExpectedError: ErrFilterNotFound("no-such-filter", "delete"),
		}, {
			Name: "Delete ambiguous name prefix",
			Args: []string{"delete", "dup"},
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "delete.filter.ambiguous.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: true,
			ExpectedError: utils.ErrInvalidNameOrID(
				utils.ErrAmbiguousName("dup", []string{"dup-a", "dup-b"}, []string{"11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"})),
		},
	}

	// Run tests
	utils.RunMesheryctlMultiURLTests(t, update, FilterCmd, testcase, currDir, "filter", func() {})
}

func TestDeleteCmdArgs(t *testing.T) {
	const usage = "Usage: mesheryctl filter delete [filter-name | ID]\nRun 'mesheryctl filter delete --help' to see detailed help message"
	tests := []struct {
		name          string
		args          []string
		expectedError error
	}{
		{
			name:          "Zero arguments fails",
			args:          []string{},
			expectedError: utils.ErrInvalidArgument(errors.New("filter name or ID not provided\n\n" + usage)),
		},
		{
			name:          "Empty argument fails",
			args:          []string{""},
			expectedError: utils.ErrInvalidArgument(errors.New("filter name or ID not provided\n\n" + usage)),
		},
		{
			name:          "Whitespace-only argument fails",
			args:          []string{"   "},
			expectedError: utils.ErrInvalidArgument(errors.New("filter name or ID not provided\n\n" + usage)),
		},
		{
			name:          "Tabs and newlines fail",
			args:          []string{"\t\n "},
			expectedError: utils.ErrInvalidArgument(errors.New("filter name or ID not provided\n\n" + usage)),
		},
		{
			name: "One argument succeeds",
			args: []string{"filter-name"},
		},
		{
			name:          "Multiple arguments fails",
			args:          []string{"filterA", "filterB"},
			expectedError: utils.ErrInvalidArgument(errors.New("expected exactly one positional argument, got 2\n\n" + usage)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := deleteCmd.Args(deleteCmd, tt.args)
			if tt.expectedError != nil {
				utils.AssertMeshkitErrorsEqual(t, err, tt.expectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestDeleteCLISubprocessIntegrationTrimsAndRejectsArgs(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping CLI subprocess integration test in short mode")
	}
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("unable to locate test source file")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(sourceFile), "../../../../.."))
	workDir := t.TempDir()
	binaryPath := filepath.Join(workDir, "mesheryctl")

	build := exec.Command("go", "build", "-o", binaryPath, "./mesheryctl/cmd/mesheryctl")
	build.Dir = repoRoot
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building mesheryctl subprocess failed: %v\n%s", err, output)
	}

	const (
		kumaID    = "c0c6035a-b1b9-412d-aab2-4ed1f1d51f84"
		rolloutID = "d0e09134-acb6-4c71-b051-3d5611653f70"
	)

	var (
		mu       sync.Mutex
		requests []string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.RequestURI())
		mu.Unlock()

		if r.Method == http.MethodDelete {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": strings.TrimPrefix(r.URL.Path, "/api/filter/")})
			return
		}
		if r.Method != http.MethodGet || r.URL.Path != "/api/filter" {
			http.NotFound(w, r)
			return
		}

		search := r.URL.Query().Get("search")
		filters := []map[string]string{
			{"id": kumaID, "name": "Kuma-Test"},
			{"id": rolloutID, "name": "RolloutAndIstio"},
		}
		if search != "" {
			filters = []map[string]string{{"id": rolloutID, "name": "RolloutAndIstio"}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"page":       0,
			"pageSize":   10000,
			"totalCount": len(filters),
			"filters":    filters,
		})
	}))
	defer server.Close()

	home := filepath.Join(workDir, "home")
	mesheryDir := filepath.Join(home, ".meshery")
	if err := os.MkdirAll(mesheryDir, 0o700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(mesheryDir, "config.yaml")
	configContents := fmt.Sprintf(`contexts:
  local:
    endpoint: %s
    token: local
    platform: docker
    provider: Local
current-context: local
tokens: []
`, server.URL)
	if err := os.WriteFile(configPath, []byte(configContents), 0o600); err != nil {
		t.Fatal(err)
	}
	tokenPath := filepath.Join(mesheryDir, "local-token.json")
	if err := os.WriteFile(tokenPath, []byte(`{"token":"","meshery-provider":"Local"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	runCLI := func(args ...string) ([]byte, error) {
		baseArgs := []string{"--config", configPath, "filter", "--token", tokenPath}
		cmd := exec.Command(binaryPath, append(baseArgs, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
		return cmd.CombinedOutput()
	}

	scenarios := []struct {
		name       string
		arg        string
		wantError  string
		wantDelete string
	}{
		{name: "padded ID", arg: "  " + kumaID + "  ", wantDelete: "DELETE /api/filter/" + kumaID},
		{name: "padded name", arg: "  RolloutAndIstio  ", wantDelete: "DELETE /api/filter/" + rolloutID},
		{name: "unknown padded name", arg: "  no-such-filter  ", wantError: "no-such-filter"},
		{name: "empty argument", arg: "", wantError: "filter name or ID not provided"},
		{name: "whitespace-only argument", arg: " \t\n ", wantError: "filter name or ID not provided"},
	}

	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			mu.Lock()
			requestStart := len(requests)
			mu.Unlock()

			output, err := runCLI("delete", scenario.arg)
			if scenario.wantError != "" {
				if err == nil {
					t.Fatalf("delete unexpectedly succeeded:\n%s", output)
				}
				if !strings.Contains(string(output), scenario.wantError) {
					t.Fatalf("delete error did not contain %q:\n%s", scenario.wantError, output)
				}
			} else {
				if err != nil {
					t.Fatalf("delete failed: %v\n%s", err, output)
				}
			}

			mu.Lock()
			gotRequests := append([]string(nil), requests[requestStart:]...)
			mu.Unlock()
			if scenario.wantDelete != "" {
				if !containsString(gotRequests, scenario.wantDelete) {
					t.Fatalf("expected request %q; requests: %v", scenario.wantDelete, gotRequests)
				}
			} else if strings.Contains(scenario.name, "argument") && len(gotRequests) != 0 {
				t.Fatalf("blank argument should be rejected before API access; requests: %v", gotRequests)
			} else if strings.Contains(scenario.name, "unknown") {
				for _, request := range gotRequests {
					if strings.Contains(request, "  no-such-filter  ") {
						t.Fatalf("unknown argument should be trimmed before API lookup; requests: %v", gotRequests)
					}
				}
			}
		})
	}

	mu.Lock()
	gotRequests := append([]string(nil), requests...)
	mu.Unlock()
	t.Logf("CLI/API request log:\n%s", strings.Join(gotRequests, "\n"))
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func TestErrDeleteFilterSeparatesCause(t *testing.T) {
	err := ErrDeleteFilter(errors.New("Response Status Code 500"), "RolloutAndIstio", "delete")

	assert.Equal(t, "failed to delete filter RolloutAndIstio: Response Status Code 500", meshkiterrors.GetLDescription(err))
}
