package utils

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// newValidNameTestServer serves the filters used by the ValidName tests and
// installs a token file so NewRequest can authenticate.
func newValidNameTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"filters":[{"name":"dup","id":"id-dup"},{"name":"dup-a","id":"id-a"},{"name":"dup-b","id":"id-b"}],"totalCount":3}`))
	}))
	t.Cleanup(srv.Close)

	tokenFile := filepath.Join(t.TempDir(), "token.json")
	if err := os.WriteFile(tokenFile, []byte(`{"token":"test-token","meshery-provider":"Meshery"}`), 0o600); err != nil {
		t.Fatalf("write token file: %v", err)
	}
	previousTokenFlag := TokenFlag
	TokenFlag = tokenFile
	t.Cleanup(func() { TokenFlag = previousTokenFlag })

	return srv
}

// TestValidNamePrefersExactMatch verifies that a name that exists verbatim wins
// over the longer names it prefixes, as ValidId already does for IDs.
func TestValidNamePrefersExactMatch(t *testing.T) {
	srv := newValidNameTestServer(t)

	for i := 0; i < 50; i++ {
		name, id, ok, err := ValidName(srv.URL, "dup", "filter")
		if err != nil || !ok || name != "dup" || id != "id-dup" {
			t.Fatalf("call %d: got name=%q id=%q ok=%v err=%v, want the exact match dup/id-dup", i, name, id, ok, err)
		}
	}
}

// TestValidNameAmbiguousPrefix verifies that a name prefix shared by more than
// one resource is reported as ambiguous instead of silently selecting one of
// them. ValidName iterates a map, so on Go's randomized map order the selected
// resource changes from run to run - a delete-by-prefix could remove a
// different resource each time.
func TestValidNameAmbiguousPrefix(t *testing.T) {
	srv := newValidNameTestServer(t)

	seen := map[string]bool{}
	for i := 0; i < 50; i++ {
		_, id, ok, err := ValidName(srv.URL, "dup-", "filter")
		if err != nil {
			continue
		}
		if ok {
			seen[id] = true
		}
	}
	if len(seen) > 1 {
		t.Fatalf("ValidName selected different filters across runs for one prefix: %v", seen)
	}
	if len(seen) == 1 {
		t.Fatalf("ValidName silently selected a filter for an ambiguous prefix: %v", seen)
	}
}
