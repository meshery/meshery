package utils

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newValidNameTestServer serves body for every request and installs a token
// file so NewRequest can authenticate.
func newValidNameTestServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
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

const threeFilters = `{"filters":[{"name":"dup","id":"id-dup"},{"name":"dup-a","id":"id-a"},{"name":"dup-b","id":"id-b"}],"totalCount":3}`

// TestValidNamePrefersExactMatch verifies that a name that exists verbatim wins
// over the longer names it prefixes, as ValidId already does for IDs.
func TestValidNamePrefersExactMatch(t *testing.T) {
	srv := newValidNameTestServer(t, threeFilters)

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
	srv := newValidNameTestServer(t, threeFilters)

	for i := 0; i < 50; i++ {
		_, id, ok, err := ValidName(srv.URL, "dup-", "filter")
		if err == nil {
			t.Fatalf("call %d: ambiguous prefix resolved to id %q (ok=%v) without an error", i, id, ok)
		}
		if !strings.Contains(err.Error(), "matches 2") {
			t.Fatalf("call %d: expected the ambiguity error, got %v", i, err)
		}
	}
}

// TestValidNameAmbiguousDuplicateExactName verifies that an exact name carried
// by several resources is reported as ambiguous. Duplicate names are allowed,
// and GetName keeps every ID for a name, so the exact-match shortcut must not
// collapse them into one.
func TestValidNameAmbiguousDuplicateExactName(t *testing.T) {
	srv := newValidNameTestServer(t, `{"filters":[{"name":"dup","id":"id-dup-1"},{"name":"dup","id":"id-dup-2"}],"totalCount":2}`)

	for i := 0; i < 50; i++ {
		_, id, ok, err := ValidName(srv.URL, "dup", "filter")
		if err == nil {
			t.Fatalf("call %d: duplicate exact name resolved to id %q (ok=%v) without an error", i, id, ok)
		}
		if !strings.Contains(err.Error(), "matches 2") {
			t.Fatalf("call %d: expected the ambiguity error, got %v", i, err)
		}
	}
}

// TestValidNameCountsDuplicateMatches verifies that the ambiguity report
// counts resources, not distinct names: "du" matches dup, dup-a and dup-b, and
// the message must say three even though each name is distinct.
func TestValidNameCountsDuplicateMatches(t *testing.T) {
	srv := newValidNameTestServer(t, threeFilters)

	for i := 0; i < 50; i++ {
		_, _, _, err := ValidName(srv.URL, "du", "filter")
		if err == nil {
			t.Fatalf("call %d: shared prefix resolved without an error", i)
		}
		if !strings.Contains(err.Error(), "matches 3") {
			t.Fatalf("call %d: expected all three matches in the error, got %v", i, err)
		}
	}
}

// TestValidNameRejectsIncompleteList verifies that a response the server marks
// as truncated (totalCount larger than the returned page) is not used to prove
// that a name is unique.
func TestValidNameRejectsIncompleteList(t *testing.T) {
	srv := newValidNameTestServer(t, `{"filters":[{"name":"only","id":"id-only"}],"totalCount":5}`)

	if _, id, _, err := ValidName(srv.URL, "only", "filter"); err == nil {
		t.Fatalf("truncated list resolved to id %q without an error", id)
	}
}
