package utils

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// newValidNameTestServer serves body for every request and installs a token
// file so NewRequest can authenticate.
func newValidNameTestServer(t *testing.T, body string) *httptest.Server {
	t.Helper()
	return newValidNameHandlerServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	})
}

// newValidNameHandlerServer installs a token file so NewRequest can
// authenticate and serves responses from handler.
func newValidNameHandlerServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler)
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

func TestScanNamePagesRejectsOutOfRangeTotalCount(t *testing.T) {
	srv := newValidNameTestServer(t, `{"filters":[{"name":"visible","id":"id-visible"}],"totalCount":1e20}`)

	got, err := scanNamePages(srv.URL, "filter", "", 2, 2)
	if err == nil {
		t.Fatalf("expected invalid total count error, got result %v", got)
	}
	if got != nil {
		t.Fatalf("expected no partial result for invalid total count, got %v", got)
	}
	AssertMeshkitErrorsEqual(t, err, ErrInvalidAPIResponse(fmt.Errorf("invalid total count")))
}

// TestValidNameAmbiguousPrefix verifies that a name prefix shared by more than
// one resource is reported as ambiguous instead of silently selecting one of
// them. ValidName iterates a map, so on Go's randomized map order the selected
// resource changes from run to run - a delete-by-prefix could remove a
// different resource each time.
func TestValidNameAmbiguousPrefix(t *testing.T) {
	srv := newValidNameTestServer(t, threeFilters)
	expected := ErrAmbiguousName("dup-", []string{"dup-a", "dup-b"}, []string{"id-a", "id-b"})

	for i := 0; i < 50; i++ {
		name, id, ok, err := ValidName(srv.URL, "dup-", "filter")
		if err == nil {
			t.Fatalf("call %d: ambiguous prefix resolved to id %q (ok=%v) without an error", i, id, ok)
		}
		if name != "" || id != "" || ok {
			t.Fatalf("call %d: ambiguity returned name=%q id=%q ok=%v, want empty values and false", i, name, id, ok)
		}
		for _, want := range []string{"dup-a", "dup-b"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("call %d: expected the ambiguity error to name %q, got %v", i, want, err)
			}
		}
		AssertMeshkitErrorsEqual(t, err, expected)
	}
}

// TestValidNameAmbiguousDuplicateExactName verifies that an exact name carried
// by several resources is reported as ambiguous. Duplicate names are allowed,
// and GetName keeps every ID for a name, so the exact-match shortcut must not
// collapse them into one.
func TestValidNameAmbiguousDuplicateExactName(t *testing.T) {
	srv := newValidNameTestServer(t, `{"filters":[{"name":"dup","id":"id-dup-1"},{"name":"dup","id":"id-dup-2"}],"totalCount":2}`)
	expected := ErrDuplicateName("dup", []string{"id-dup-1", "id-dup-2"})

	for i := 0; i < 50; i++ {
		name, id, ok, err := ValidName(srv.URL, "dup", "filter")
		if err == nil {
			t.Fatalf("call %d: duplicate exact name resolved to id %q (ok=%v) without an error", i, id, ok)
		}
		if name != "" || id != "" || ok {
			t.Fatalf("call %d: duplicate name returned name=%q id=%q ok=%v, want empty values and false", i, name, id, ok)
		}
		for _, want := range []string{"is the name of 2 items", "id-dup-1", "id-dup-2"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("call %d: expected the duplicate-name error to contain %q, got %v", i, want, err)
			}
		}
		AssertMeshkitErrorsEqual(t, err, expected)
	}
}

// TestValidNameCountsDuplicateMatches verifies that the ambiguity report
// counts resources, not distinct names: two resources named dup and one named
// dup-a all match "du", and the message must say three even though there are
// only two distinct names.
func TestValidNameCountsDuplicateMatches(t *testing.T) {
	srv := newValidNameTestServer(t, `{"filters":[{"name":"dup","id":"id-dup-1"},{"name":"dup","id":"id-dup-2"},{"name":"dup-a","id":"id-a"}],"totalCount":3}`)
	expected := ErrAmbiguousName("du", []string{"dup", "dup", "dup-a"}, []string{"id-dup-1", "id-dup-2", "id-a"})

	for i := 0; i < 50; i++ {
		_, _, _, err := ValidName(srv.URL, "du", "filter")
		if err == nil {
			t.Fatalf("call %d: shared prefix resolved without an error", i)
		}
		if !strings.Contains(err.Error(), "matches 3") {
			t.Fatalf("call %d: expected all three matches in the error, got %v", i, err)
		}
		for _, want := range []string{"id-dup-1", "id-dup-2", "id-a"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("call %d: expected the error to name %q, got %v", i, want, err)
			}
		}
		AssertMeshkitErrorsEqual(t, err, expected)
	}
}

// TestValidNameKeepsEmptyNames verifies that a filter stored with an empty
// name still counts toward the reported total. Skipping it would make every
// lookup look incomplete even when the list was fully read.
func TestValidNameKeepsEmptyNames(t *testing.T) {
	srv := newValidNameTestServer(t, `{"filters":[{"name":"","id":"id-empty"},{"name":"only","id":"id-only"}],"totalCount":2}`)

	name, id, ok, err := ValidName(srv.URL, "only", "filter")
	if err != nil || !ok || name != "only" || id != "id-only" {
		t.Fatalf("got name=%q id=%q ok=%v err=%v, want only/id-only", name, id, ok, err)
	}
}

// fullNamePage returns a full page of 10,000 filters with the given filter
// first, so a test server can exercise the page-size boundary.
func fullNamePage(name, id string) string {
	var page strings.Builder
	fmt.Fprintf(&page, `{"filters":[{"name":%q,"id":%q}`, name, id)
	for i := 1; i < 10000; i++ {
		fmt.Fprintf(&page, `,{"name":"other-%d","id":"id-other-%d"}`, i, i)
	}
	page.WriteString(`],"totalCount":10000}`)
	return page.String()
}

// TestValidNameReadsPastFullPageAtTotalCount verifies that a full first page
// reaching totalCount does not end the scan: a concurrent insert can move an
// older row behind the next offset while totalCount still matches the page.
func TestValidNameReadsPastFullPageAtTotalCount(t *testing.T) {
	body0 := fullNamePage("dup-a", "id-a")

	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "" {
			_, _ = w.Write([]byte(body0))
			return
		}
		_, _ = w.Write([]byte(`{"filters":[{"name":"dup-b","id":"id-b"}],"totalCount":10000}`))
	})

	expected := ErrAmbiguousName("dup", []string{"dup-a", "dup-b"}, []string{"id-a", "id-b"})
	if _, id, _, err := ValidName(srv.URL, "dup", "filter"); err == nil {
		t.Fatalf("full first page at totalCount resolved to id %q and hid dup-b", id)
	} else {
		AssertMeshkitErrorsEqual(t, err, expected)
	}
}

// TestValidNameConfirmsFullPageAtTotalCount verifies that an unchanged list
// whose first page exactly matches totalCount is accepted after the empty
// confirmation page, rather than being refused at the scan limit.
func TestValidNameConfirmsFullPageAtTotalCount(t *testing.T) {
	body0 := fullNamePage("only", "id-only")

	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "" {
			_, _ = w.Write([]byte(body0))
			return
		}
		_, _ = w.Write([]byte(`{"filters":[],"totalCount":10000}`))
	})

	name, id, ok, err := ValidName(srv.URL, "only", "filter")
	if err != nil || !ok || name != "only" || id != "id-only" {
		t.Fatalf("got name=%q id=%q ok=%v err=%v, want only/id-only", name, id, ok, err)
	}
}

// TestValidNameUnrelatedRenameDoesNotBlock verifies that a rename which cannot
// affect the query does not abort a delete: the two reads must agree on the
// names that can match, not on the whole list.
func TestValidNameUnrelatedRenameDoesNotBlock(t *testing.T) {
	reads := 0
	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, _ *http.Request) {
		reads++
		if reads == 1 {
			_, _ = w.Write([]byte(`{"filters":[{"name":"only","id":"id-only"},{"name":"other","id":"id-other"}],"totalCount":2}`))
			return
		}
		_, _ = w.Write([]byte(`{"filters":[{"name":"only","id":"id-only"},{"name":"renamed","id":"id-other"}],"totalCount":2}`))
	})

	name, id, ok, err := ValidName(srv.URL, "only", "filter")
	if err != nil || !ok || name != "only" || id != "id-only" {
		t.Fatalf("unrelated rename blocked the lookup: name=%q id=%q ok=%v err=%v", name, id, ok, err)
	}
}

// TestValidNameStopsAfterUnresolvedQuery verifies that a query which cannot
// resolve does not trigger the confirmation read: nothing will be deleted, so
// there is nothing to confirm.
func TestValidNameStopsAfterUnresolvedQuery(t *testing.T) {
	requests := 0
	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = w.Write([]byte(threeFilters))
	})

	if _, _, _, err := ValidName(srv.URL, "dup-", "filter"); err == nil {
		t.Fatal("ambiguous prefix resolved without an error")
	}
	if requests != 1 {
		t.Fatalf("ambiguous lookup made %d requests, want 1", requests)
	}
}

// TestValidNameConfirmsWithSearch verifies that the confirmation read asks the
// server for the names that can match, instead of transferring the whole list
// again.
func TestValidNameConfirmsWithSearch(t *testing.T) {
	var searches []string
	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, r *http.Request) {
		searches = append(searches, r.URL.Query().Get("search"))
		_, _ = w.Write([]byte(`{"filters":[{"name":"only","id":"id-only"}],"totalCount":1}`))
	})

	if _, _, ok, err := ValidName(srv.URL, "only", "filter"); err != nil || !ok {
		t.Fatalf("lookup failed: ok=%v err=%v", ok, err)
	}
	want := []string{"", "only"}
	if !reflect.DeepEqual(searches, want) {
		t.Fatalf("searches = %q, want %q", searches, want)
	}
}

// TestScanNamePagesRejectsUnconfirmedPageAtScanLimit verifies that a full
// final page which happens to reach totalCount is refused: it can hide a row
// moved by a concurrent write, and no confirmation page was read.
func TestScanNamePagesRejectsUnconfirmedPageAtScanLimit(t *testing.T) {
	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("page") {
		case "":
			_, _ = w.Write([]byte(`{"filters":[{"name":"a","id":"id-a"}],"totalCount":4}`))
		case "1":
			_, _ = w.Write([]byte(`{"filters":[{"name":"b","id":"id-b"}],"totalCount":4}`))
		default:
			_, _ = w.Write([]byte(`{"filters":[{"name":"c","id":"id-c"},{"name":"d","id":"id-d"}],"totalCount":4}`))
		}
	})

	if _, err := scanNamePages(srv.URL, "filter", "", 2, 2); err == nil {
		t.Fatal("unconfirmed final page at the scan limit was accepted")
	} else {
		AssertMeshkitErrorsEqual(t, err, ErrIDLookupPageLimit(4))
	}
}

// TestScanNamePagesAcceptsConfirmedListAtScanLimit verifies that a list which
// exactly fills the scan limit is accepted when the confirmation page proves it
// ended, so the boundary does not block a legitimate full list.
func TestScanNamePagesAcceptsConfirmedListAtScanLimit(t *testing.T) {
	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("page") {
		case "":
			_, _ = w.Write([]byte(`{"filters":[{"name":"a","id":"id-a"},{"name":"b","id":"id-b"}],"totalCount":4}`))
		case "1":
			_, _ = w.Write([]byte(`{"filters":[{"name":"c","id":"id-c"},{"name":"d","id":"id-d"}],"totalCount":4}`))
		default:
			_, _ = w.Write([]byte(`{"filters":[],"totalCount":4}`))
		}
	})

	m, err := scanNamePages(srv.URL, "filter", "", 2, 2)
	if err != nil {
		t.Fatalf("confirmed list at the scan limit was refused: %v", err)
	}
	if len(m) != 4 {
		t.Fatalf("got %d names, want 4", len(m))
	}
}

// TestValidNameFallsBackToFullReadForNonASCII verifies that a non-ASCII name is
// still confirmed when the server's ASCII-only case folding would drop it from
// a search result.
func TestValidNameFallsBackToFullReadForNonASCII(t *testing.T) {
	var searches []string
	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, r *http.Request) {
		search := r.URL.Query().Get("search")
		searches = append(searches, search)
		if search != "" {
			// SQLite's built-in lower leaves É unchanged, so a search for its
			// Go-lowercased form finds nothing.
			_, _ = w.Write([]byte(`{"filters":[],"totalCount":0}`))
			return
		}
		_, _ = w.Write([]byte(`{"filters":[{"name":"Écho","id":"id-echo"}],"totalCount":1}`))
	})

	name, id, ok, err := ValidName(srv.URL, "Écho", "filter")
	if err != nil || !ok || name != "Écho" || id != "id-echo" {
		t.Fatalf("got name=%q id=%q ok=%v err=%v, want Écho/id-echo", name, id, ok, err)
	}
	if len(searches) != 2 || searches[1] != "" {
		t.Fatalf("searches = %q, want the confirmation to read without a search", searches)
	}
}

// TestValidNameLongerNameDoesNotBlockExactMatch verifies that the confirmation
// judges the resolution, not the raw prefix set: a longer name appearing later
// does not change which filter the exact name selects.
func TestValidNameLongerNameDoesNotBlockExactMatch(t *testing.T) {
	reads := 0
	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, _ *http.Request) {
		reads++
		if reads == 1 {
			_, _ = w.Write([]byte(`{"filters":[{"name":"dup","id":"id-dup"}],"totalCount":1}`))
			return
		}
		_, _ = w.Write([]byte(`{"filters":[{"name":"dup","id":"id-dup"},{"name":"dup-a","id":"id-a"}],"totalCount":2}`))
	})

	name, id, ok, err := ValidName(srv.URL, "dup", "filter")
	if err != nil || !ok || name != "dup" || id != "id-dup" {
		t.Fatalf("longer name blocked the exact match: name=%q id=%q ok=%v err=%v", name, id, ok, err)
	}
}

// TestValidNamePrefixBecomingAmbiguousIsRefused verifies that a prefix which
// gains a match between the reads is refused with the ambiguity error instead
// of deleting.
func TestValidNamePrefixBecomingAmbiguousIsRefused(t *testing.T) {
	reads := 0
	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, _ *http.Request) {
		reads++
		if reads == 1 {
			_, _ = w.Write([]byte(`{"filters":[{"name":"dup-a","id":"id-a"}],"totalCount":1}`))
			return
		}
		_, _ = w.Write([]byte(`{"filters":[{"name":"dup-a","id":"id-a"},{"name":"dup-b","id":"id-b"}],"totalCount":2}`))
	})

	expected := ErrAmbiguousName("dup-", []string{"dup-a", "dup-b"}, []string{"id-a", "id-b"})
	if _, id, ok, err := ValidName(srv.URL, "dup-", "filter"); err == nil {
		t.Fatalf("prefix that became ambiguous resolved to id %q (ok=%v)", id, ok)
	} else {
		AssertMeshkitErrorsEqual(t, err, expected)
	}
}

// TestValidNameRejectsIncompleteList verifies that a list the server marks as
// larger than what mesheryctl could fetch is not used to prove that a name is
// unique.
func TestValidNameRejectsIncompleteList(t *testing.T) {
	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("page") {
		case "":
			_, _ = w.Write([]byte(`{"filters":[{"name":"only","id":"id-only"}],"totalCount":5}`))
		case "1":
			_, _ = w.Write([]byte(`{"filters":[{"name":"other","id":"id-other"}],"totalCount":5}`))
		default:
			_, _ = w.Write([]byte(`{"filters":[],"totalCount":5}`))
		}
	})

	if _, id, _, err := ValidName(srv.URL, "only", "filter"); err == nil {
		t.Fatalf("truncated list resolved to id %q without an error", id)
	} else if !strings.Contains(err.Error(), "fetched 2 of 5") {
		t.Fatalf("expected the incomplete-lookup error, got %v", err)
	}
}

// TestValidNameRejectsUnstableList verifies that two reads resolving to
// different IDs are rejected with ErrIDLookupUnstable rather than deleting a
// changed resource.
func TestValidNameRejectsUnstableList(t *testing.T) {
	reads := 0
	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, _ *http.Request) {
		reads++
		if reads == 1 {
			_, _ = w.Write([]byte(`{"filters":[{"name":"only","id":"id-only"}],"totalCount":1}`))
			return
		}
		_, _ = w.Write([]byte(`{"filters":[{"name":"only","id":"id-only-2"}],"totalCount":1}`))
	})

	if _, id, _, err := ValidName(srv.URL, "only", "filter"); err == nil {
		t.Fatalf("unstable list resolved to id %q without an error", id)
	} else {
		AssertMeshkitErrorsEqual(t, err, ErrIDLookupUnstable(1))
	}
}

// TestValidNameExactBecomingDuplicateIsRefused verifies that an exact name
// which becomes duplicated between the reads returns ErrDuplicateName.
func TestValidNameExactBecomingDuplicateIsRefused(t *testing.T) {
	reads := 0
	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, _ *http.Request) {
		reads++
		if reads == 1 {
			_, _ = w.Write([]byte(`{"filters":[{"name":"only","id":"id-only"}],"totalCount":1}`))
			return
		}
		_, _ = w.Write([]byte(`{"filters":[{"name":"only","id":"id-only"},{"name":"only","id":"id-only-2"}],"totalCount":2}`))
	})

	if _, id, _, err := ValidName(srv.URL, "only", "filter"); err == nil {
		t.Fatalf("duplicate list resolved to id %q without an error", id)
	} else {
		AssertMeshkitErrorsEqual(t, err, ErrDuplicateName("only", []string{"id-only", "id-only-2"}))
	}
}

// TestValidNameRejectsChangedTotal verifies that a total which changes between
// pages makes the lookup fail instead of trusting the final count.
func TestValidNameRejectsChangedTotal(t *testing.T) {
	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "" {
			_, _ = w.Write([]byte(`{"filters":[{"name":"only","id":"id-only"}],"totalCount":2}`))
			return
		}
		_, _ = w.Write([]byte(`{"filters":[{"name":"other","id":"id-other"}],"totalCount":1}`))
	})

	if _, id, _, err := ValidName(srv.URL, "only", "filter"); err == nil {
		t.Fatalf("list with a changing total resolved to id %q without an error", id)
	} else if !strings.Contains(err.Error(), "Item list changed during lookup") {
		t.Fatalf("expected the unstable-lookup error, got %v", err)
	}
}

// TestValidNameRejectsRepeatedID verifies that an ID repeated on a later page
// is treated as evidence that the list shifted between requests.
func TestValidNameRejectsRepeatedID(t *testing.T) {
	srv := newValidNameHandlerServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"filters":[{"name":"only","id":"id-only"}],"totalCount":2}`))
	})

	if _, id, _, err := ValidName(srv.URL, "only", "filter"); err == nil {
		t.Fatalf("repeated-ID list resolved to id %q without an error", id)
	} else if !strings.Contains(err.Error(), "Item list changed during lookup") {
		t.Fatalf("expected the unstable-lookup error, got %v", err)
	}
}
