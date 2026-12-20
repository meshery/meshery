package utils

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestValidNameRejectsDuplicateNames(t *testing.T) {
	const (
		idA = "dc76a1b2-0000-4000-8000-000000000011"
		idB = "dc76a1b2-0000-4000-8000-000000000012"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("pagesize"); got != "10000" {
			t.Errorf("GetName sent pagesize=%q, want %q", got, "10000")
		}
		_, _ = fmt.Fprintf(w, `{"page":0,"pageSize":10000,"totalCount":2,"filters":[{"name":"prod","id":%q},{"name":"prod","id":%q}]}`, idA, idB)
	}))
	defer server.Close()
	setupAuthenticatedContext(t, server.URL)

	_, _, _, err := ValidName(server.URL, "prod", "filter")
	if err == nil {
		t.Fatal("expected ambiguity error for duplicate exact names")
	}
	AssertMeshkitErrorsEqual(t, err, ErrAmbiguousName("prod", []string{"prod", "prod"}))
}

func TestValidNamePaginatesAllResults(t *testing.T) {
	const (
		idA = "dc76a1b2-0000-4000-8000-000000000021"
		idB = "dc76a1b2-0000-4000-8000-000000000022"
	)
	pagesStarted := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("pagesize"); got != "10000" {
			t.Errorf("GetName sent pagesize=%q, want %q", got, "10000")
		}
		switch page := r.URL.Query().Get("page"); page {
		case "", "0":
			pagesStarted++
			_, _ = fmt.Fprintf(w, `{"page":0,"pageSize":1,"totalCount":2,"filters":[{"name":"dup-a","id":%q}]}`, idA)
		case "1":
			pagesStarted++
			_, _ = fmt.Fprintf(w, `{"page":1,"pageSize":1,"totalCount":2,"filters":[{"name":"dup-b","id":%q}]}`, idB)
		case "2":
			pagesStarted++
			_, _ = fmt.Fprint(w, `{"page":2,"pageSize":1,"totalCount":2,"filters":[]}`)
		default:
			_, _ = fmt.Fprint(w, `{"filters":[]}`)
		}
	}))
	defer server.Close()
	setupAuthenticatedContext(t, server.URL)

	_, _, _, err := ValidName(server.URL, "dup", "filter")
	if err == nil {
		t.Fatal("expected ambiguity error across pages")
	}
	AssertMeshkitErrorsEqual(t, err, ErrAmbiguousName("dup", []string{"dup-a", "dup-b"}))
	if pagesStarted != 3 {
		t.Fatalf("GetName requested %d pages, want 3", pagesStarted)
	}
}

func TestValidNameConfirmsCappedPageDespiteStaleTotal(t *testing.T) {
	const (
		idA      = "dc76a1b2-0000-4000-8000-000000000031"
		idB      = "dc76a1b2-0000-4000-8000-000000000032"
		idFiller = "dc76a1b2-0000-4000-8000-000000000033"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch page := r.URL.Query().Get("page"); page {
		case "", "0":
			_, _ = fmt.Fprintf(w, `{"page":0,"pageSize":2,"totalCount":2,"filters":[{"name":"dup-a","id":%q},{"name":"filler","id":%q}]}`, idA, idFiller)
		case "1":
			_, _ = fmt.Fprintf(w, `{"page":1,"pageSize":2,"totalCount":2,"filters":[{"name":"dup-b","id":%q}]}`, idB)
		default:
			_, _ = fmt.Fprint(w, `{"filters":[]}`)
		}
	}))
	defer server.Close()
	setupAuthenticatedContext(t, server.URL)

	_, _, _, err := ValidName(server.URL, "dup", "filter")
	if err == nil {
		t.Fatal("expected ambiguity error when a capped page hides a duplicate name")
	}
	AssertMeshkitErrorsEqual(t, err, ErrAmbiguousName("dup", []string{"dup-a", "dup-b"}))
}

func TestValidNameKeepsLargestReportedTotal(t *testing.T) {
	const idA = "dc76a1b2-0000-4000-8000-000000000041"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch page := r.URL.Query().Get("page"); page {
		case "", "0":
			_, _ = fmt.Fprintf(w, `{"page":0,"pageSize":1,"totalCount":2,"filters":[{"name":"only","id":%q}]}`, idA)
		default:
			_, _ = fmt.Fprint(w, `{"page":1,"pageSize":1,"totalCount":1,"filters":[]}`)
		}
	}))
	defer server.Close()
	setupAuthenticatedContext(t, server.URL)

	_, _, _, err := ValidName(server.URL, "only", "filter")
	if err == nil {
		t.Fatal("expected an incomplete lookup error when a later page reports a smaller totalCount")
	}
	AssertMeshkitErrorsEqual(t, err, ErrIDLookupIncomplete(2, 1))
}

func TestValidNameCountsNamelessFilters(t *testing.T) {
	const (
		idA = "dc76a1b2-0000-4000-8000-000000000051"
		idB = "dc76a1b2-0000-4000-8000-000000000052"
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, `{"page":0,"pageSize":10000,"totalCount":2,"filters":[{"name":"only","id":%q},{"id":%q}]}`, idA, idB)
	}))
	defer server.Close()
	setupAuthenticatedContext(t, server.URL)

	name, id, ok, err := ValidName(server.URL, "only", "filter")
	if err != nil || !ok || name != "only" || id != idA {
		t.Fatalf("ValidName = (%q, %q, %v, %v), want (only, %s, true, nil)", name, id, ok, err, idA)
	}
}
