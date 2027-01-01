package filter

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// TestFilterViewCLISubprocessPagination exercises the built mesheryctl binary
// against a disposable HTTP API. It verifies both the name-search terminal-page
// behavior and the --all high-water completion rule through the real CLI path.
func TestFilterViewCLISubprocessPagination(t *testing.T) {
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

	var (
		mu       sync.Mutex
		requests []string
	)
	filters := func(items ...map[string]string) []map[string]string { return items }
	writePage := func(w http.ResponseWriter, page, pageSize, total int, values []map[string]string) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"page":       page,
			"pageSize":   pageSize,
			"totalCount": total,
			"filters":    values,
		})
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.URL.RequestURI())
		mu.Unlock()

		if r.URL.Path != "/api/filter" {
			http.NotFound(w, r)
			return
		}

		query := r.URL.Query()
		if search := query.Get("search"); search != "" {
			switch query.Get("page") {
			case "0":
				writePage(w, 0, 2, 3, filters(
					map[string]string{"id": "11111111-1111-4111-8111-111111111111", "name": "surviving-filter-a"},
					map[string]string{"id": "22222222-2222-4222-8222-222222222222", "name": "another-filter"},
				))
			case "1":
				writePage(w, 1, 2, 2, nil)
			default:
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf("unexpected name-search page %q", query.Get("page"))})
			}
			return
		}

		if _, hasPage := query["page"]; hasPage {
			switch query.Get("page") {
			case "0":
				writePage(w, 0, 2, 4, filters(
					map[string]string{"id": "33333333-3333-4333-8333-333333333333", "name": "all-filter-a"},
					map[string]string{"id": "44444444-4444-4444-8444-444444444444", "name": "all-filter-b"},
				))
			case "1":
				writePage(w, 1, 2, 3, nil)
			default:
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": fmt.Sprintf("unexpected view-all page %q", query.Get("page"))})
			}
			return
		}

		// utils.ValidId performs this unpaged ID lookup before a name search.
		writePage(w, 0, 10000, 2, filters(
			map[string]string{"id": "11111111-1111-4111-8111-111111111111"},
			map[string]string{"id": "22222222-2222-4222-8222-222222222222"},
		))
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

	unreadableTokenDir := filepath.Join(mesheryDir, "unreadable-token")
	if err := os.Mkdir(unreadableTokenDir, 0o700); err != nil {
		t.Fatal(err)
	}
	unreadableArgs := []string{"--config", configPath, "filter", "--token", unreadableTokenDir, "list"}
	unreadableCmd := exec.Command(binaryPath, unreadableArgs...)
	unreadableCmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	unreadableOutput, unreadableErr := unreadableCmd.CombinedOutput()
	if unreadableErr == nil {
		t.Fatalf("mesheryctl unexpectedly succeeded with a directory as its token path:\n%s", unreadableOutput)
	}
	if !strings.Contains(string(unreadableOutput), "mesheryctl-1095") {
		t.Fatalf("mesheryctl unreadable-token output did not preserve error code 1095:\n%s", unreadableOutput)
	}

	missingTokenPath := filepath.Join(mesheryDir, "missing-token.json")
	missingArgs := []string{"--config", configPath, "filter", "--token", missingTokenPath, "list"}
	missingCmd := exec.Command(binaryPath, missingArgs...)
	missingCmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	missingOutput, missingErr := missingCmd.CombinedOutput()
	if missingErr == nil {
		t.Fatalf("mesheryctl unexpectedly succeeded with a missing token path:\n%s", missingOutput)
	}
	if !strings.Contains(string(missingOutput), "mesheryctl-1101") {
		t.Fatalf("mesheryctl missing-token output did not preserve error code 1101:\n%s", missingOutput)
	}

	nameOutput, err := runCLI("view", "surviving-filter-a", "--output-format", "json")
	if err != nil {
		t.Fatalf("name-search CLI command failed: %v\n%s", err, nameOutput)
	}
	if !strings.Contains(string(nameOutput), "surviving-filter-a") {
		t.Fatalf("name-search CLI output did not contain the surviving filter:\n%s", nameOutput)
	}

	allOutput, allErr := runCLI("view", "--all", "--output-format", "json", "--save")
	if allErr == nil {
		t.Fatalf("view --all unexpectedly succeeded after the total fell below the high-water mark:\n%s", allOutput)
	}
	if !strings.Contains(string(allOutput), "incomplete filter results: received 2 of 4 filters") {
		t.Fatalf("view --all returned an unexpected error; wanted the incomplete-export message:\n%s", allOutput)
	}
	if _, err := os.Stat(filepath.Join(mesheryDir, "filters_all.json")); !os.IsNotExist(err) {
		t.Fatalf("incomplete view --all unexpectedly created filters_all.json (stat error: %v)", err)
	}

	mu.Lock()
	gotRequests := append([]string(nil), requests...)
	mu.Unlock()
	joined := strings.Join(gotRequests, "\n")
	seen := map[string]bool{}
	for _, raw := range gotRequests {
		u, parseErr := url.ParseRequestURI(raw)
		if parseErr != nil {
			t.Errorf("invalid request URI %q: %v", raw, parseErr)
			continue
		}
		q := u.Query()
		key := "page=" + q.Get("page") + ";search=" + q.Get("search")
		if _, hasPage := q["page"]; !hasPage {
			key = "id-list"
		}
		seen[key] = true
	}
	for _, expected := range []string{
		"id-list",
		"page=0;search=surviving-filter-a",
		"page=1;search=surviving-filter-a",
		"page=0;search=",
		"page=1;search=",
	} {
		if !seen[expected] {
			t.Errorf("API request log did not include %q; requests:\n%s", expected, joined)
		}
	}
	t.Logf("CLI/API request log:\n%s", joined)
}
