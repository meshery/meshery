package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/meshery/meshkit/database"
	"github.com/meshery/schemas/models/v1beta3/environment"
)

// The Provider interface has two implementations, DefaultLocalProvider and
// RemoteProvider, that callers treat as interchangeable. In practice they
// drift: a list method honours an input (search, order, a filter) on one
// implementation and silently ignores it on the other, so the divergence is
// only found after it causes a bug in production. GetK8sContexts (PR #21837)
// and GetPerformanceProfiles (this change) are two instances of the same class.
//
// This file is a parity harness: it runs the same inputs against both
// implementations and asserts each one lets the input take effect, so a
// divergence fails in CI. The two implementations are necessarily observed in
// different ways. The local provider answers from its own stores, so "did the
// input take effect?" is read from the returned set. The remote provider
// forwards to a backend, so the same question is read from the query params it
// sends, captured by a fake backend.

type listParityCase struct {
	name          string
	seed          []string
	search, order string
	wantNames     []string
}

// listParityCases is the shared behaviour table for list methods that take a
// name search and an order. Each case seeds a set of records, sets the inputs
// under test, and states the names the list must return, in order.
//
// Seeds are stamped with a strictly increasing updated_at in seed order (see
// stampUpdatedAt), and the default order is updated_at desc. Each order case is
// built so its expected result differs from that default on every clock: a
// provider that drops order returns the seeds newest-first and the case fails
// deterministically, not by a timestamp tie.
var listParityCases = []listParityCase{
	{
		name:      "search filters by name",
		seed:      []string{"alpha", "beta", "gamma"},
		search:    "bet",
		wantNames: []string{"beta"},
	},
	{
		name:      "order sorts by name ascending",
		seed:      []string{"gamma", "alpha", "beta"},
		order:     "name asc",
		wantNames: []string{"alpha", "beta", "gamma"},
	},
	{
		name:      "search and order combined",
		seed:      []string{"alpha-1", "alpha-2", "zeta"},
		search:    "alpha",
		order:     "name asc",
		wantNames: []string{"alpha-1", "alpha-2"},
	},
}

// stampUpdatedAt gives each named row a distinct updated_at, increasing in the
// given order, so ordering assertions do not depend on how close together the
// seed writes happened.
func stampUpdatedAt(t *testing.T, db *database.Handler, table string, names []string) {
	t.Helper()

	base := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for i, name := range names {
		ts := base.Add(time.Duration(i) * time.Hour)
		if err := db.Table(table).Where("name = ?", name).Update("updated_at", ts).Error; err != nil {
			t.Fatalf("stamp updated_at on %s for %q: %v", table, name, err)
		}
	}
}

// runLocalParity runs the shared table against a local lister: a closure that
// seeds the case's records and returns the names the local provider lists for
// the case's search and order, in order.
func runLocalParity(t *testing.T, list func(t *testing.T, tc listParityCase) []string) {
	t.Helper()

	for _, tc := range listParityCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := list(t, tc); !slices.Equal(got, tc.wantNames) {
				t.Errorf("local provider returned %v, want %v (search=%q order=%q): the input did not take effect",
					got, tc.wantNames, tc.search, tc.order)
			}
		})
	}
}

// runRemoteParity runs the shared table against a remote caller, asserting the
// remote provider forwards the case's search and order (and page/pagesize) to
// its backend.
func runRemoteParity(t *testing.T, feature Feature, call func(remote *RemoteProvider, tc listParityCase) error) {
	t.Helper()

	for _, tc := range listParityCases {
		t.Run(tc.name, func(t *testing.T) {
			var gotQuery url.Values
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotQuery = r.URL.Query()
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{}`))
			}))
			defer server.Close()

			remote := newTestRemoteProvider(t, server.URL)
			remote.Capabilities = Capabilities{{Feature: feature, Endpoint: "/parity"}}

			if err := call(remote, tc); err != nil {
				t.Fatalf("remote call: %v", err)
			}

			// Every caller passes page "0" and pagesize "10"; assert they are
			// forwarded so a method that stopped sending them is caught.
			if got := gotQuery.Get("page"); got != "0" {
				t.Errorf("remote did not forward page=0 (query %v)", gotQuery)
			}
			if got := gotQuery.Get("pagesize"); got != "10" {
				t.Errorf("remote did not forward pagesize=10 (query %v)", gotQuery)
			}
			if tc.search != "" {
				if got := gotQuery.Get("search"); got != tc.search {
					t.Errorf("remote forwarded search = %q, want %q (query %v)", got, tc.search, gotQuery)
				}
			}
			if tc.order != "" {
				if got := gotQuery.Get("order"); got != tc.order {
					t.Errorf("remote forwarded order = %q, want %q (query %v)", got, tc.order, gotQuery)
				}
			}
		})
	}
}

// --- performance profiles ---------------------------------------------------

func performanceProfileNames(t *testing.T, raw []byte) []string {
	t.Helper()

	var page PerformanceProfilePage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("unmarshal performance profile page: %v", err)
	}
	names := make([]string, len(page.Profiles))
	for i, p := range page.Profiles {
		names[i] = p.Name
	}
	return names
}

// TestProviderParity_GetPerformanceProfiles_Local asserts the local provider
// honours search and order. Both were dropped before the fix that accompanies
// this test: the method discarded its search and order arguments and passed
// empty strings to the persister, so search returned every profile and order
// fell back to the default.
func TestProviderParity_GetPerformanceProfiles_Local(t *testing.T) {
	runLocalParity(t, func(t *testing.T, tc listParityCase) []string {
		db := newMigratedDB(t)
		ppp := &PerformanceProfilePersister{DB: db}
		for _, name := range tc.seed {
			id := mustUUID(t)
			if err := ppp.SavePerformanceProfile(id, &PerformanceProfile{ID: id, Name: name, Owner: mustUUID(t)}); err != nil {
				t.Fatalf("seed profile %q: %v", name, err)
			}
		}
		stampUpdatedAt(t, db, "performance_profiles", tc.seed)

		local := &DefaultLocalProvider{PerformanceProfilesPersister: ppp}
		raw, err := local.GetPerformanceProfiles("", "0", "10", tc.search, tc.order)
		if err != nil {
			t.Fatalf("GetPerformanceProfiles: %v", err)
		}
		return performanceProfileNames(t, raw)
	})
}

func TestProviderParity_GetPerformanceProfiles_Remote(t *testing.T) {
	runRemoteParity(t, PersistPerformanceProfiles, func(remote *RemoteProvider, tc listParityCase) error {
		_, err := remote.GetPerformanceProfiles("token", "0", "10", tc.search, tc.order)
		return err
	})
}

// --- environments -----------------------------------------------------------

func environmentNames(t *testing.T, raw []byte) []string {
	t.Helper()

	var page environment.EnvironmentPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("unmarshal environment page: %v", err)
	}
	names := make([]string, len(page.Environments))
	for i, e := range page.Environments {
		names[i] = e.Name
	}
	return names
}

func TestProviderParity_GetEnvironments_Local(t *testing.T) {
	runLocalParity(t, func(t *testing.T, tc listParityCase) []string {
		db := newMigratedDB(t)
		orgID := seedOrganization(t, db)
		local := &DefaultLocalProvider{GenericPersister: db, EnvironmentPersister: &EnvironmentPersister{DB: db}, OrganizationPersister: &OrganizationPersister{DB: db}}
		for _, name := range tc.seed {
			if _, err := local.SaveEnvironment(nil, &environment.EnvironmentPayload{Name: name, OrgID: orgID}, "", false); err != nil {
				t.Fatalf("seed environment %q: %v", name, err)
			}
		}
		stampUpdatedAt(t, db, "environments", tc.seed)

		raw, err := local.GetEnvironments("", "0", "10", tc.search, tc.order, "", "")
		if err != nil {
			t.Fatalf("GetEnvironments: %v", err)
		}
		return environmentNames(t, raw)
	})
}

func TestProviderParity_GetEnvironments_Remote(t *testing.T) {
	runRemoteParity(t, PersistEnvironments, func(remote *RemoteProvider, tc listParityCase) error {
		_, err := remote.GetEnvironments("token", "0", "10", tc.search, tc.order, "", "")
		return err
	})
}

// --- designs (patterns) -----------------------------------------------------

func patternNames(t *testing.T, raw []byte) []string {
	t.Helper()

	var page MesheryPatternPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("unmarshal pattern page: %v", err)
	}
	names := make([]string, len(page.Patterns))
	for i, p := range page.Patterns {
		names[i] = p.Name
	}
	return names
}

func TestProviderParity_GetMesheryPatterns_Local(t *testing.T) {
	runLocalParity(t, func(t *testing.T, tc listParityCase) []string {
		db := newMigratedDB(t)
		mpp := &MesheryPatternPersister{DB: db}
		for _, name := range tc.seed {
			if _, err := mpp.SaveMesheryPattern(&MesheryPattern{Name: name}); err != nil {
				t.Fatalf("seed pattern %q: %v", name, err)
			}
		}
		stampUpdatedAt(t, db, "meshery_patterns", tc.seed)

		local := &DefaultLocalProvider{MesheryPatternPersister: mpp}
		raw, err := local.GetMesheryPatterns("", "0", "10", tc.search, tc.order, "", nil, "", nil)
		if err != nil {
			t.Fatalf("GetMesheryPatterns: %v", err)
		}
		return patternNames(t, raw)
	})
}

func TestProviderParity_GetMesheryPatterns_Remote(t *testing.T) {
	runRemoteParity(t, PersistMesheryPatterns, func(remote *RemoteProvider, tc listParityCase) error {
		_, err := remote.GetMesheryPatterns("token", "0", "10", tc.search, tc.order, "", nil, "", nil)
		return err
	})
}

// --- filters ----------------------------------------------------------------

func filterNames(t *testing.T, raw []byte) []string {
	t.Helper()

	var page MesheryFilterPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("unmarshal filter page: %v", err)
	}
	names := make([]string, len(page.Filters))
	for i, f := range page.Filters {
		names[i] = f.Name
	}
	return names
}

func TestProviderParity_GetMesheryFilters_Local(t *testing.T) {
	runLocalParity(t, func(t *testing.T, tc listParityCase) []string {
		db := newMigratedDB(t)
		mfp := &MesheryFilterPersister{DB: db}
		for _, name := range tc.seed {
			if _, err := mfp.SaveMesheryFilter(&MesheryFilter{Name: name}); err != nil {
				t.Fatalf("seed filter %q: %v", name, err)
			}
		}
		stampUpdatedAt(t, db, "meshery_filters", tc.seed)

		local := &DefaultLocalProvider{MesheryFilterPersister: mfp}
		raw, err := local.GetMesheryFilters("", "0", "10", tc.search, tc.order, nil)
		if err != nil {
			t.Fatalf("GetMesheryFilters: %v", err)
		}
		return filterNames(t, raw)
	})
}

func TestProviderParity_GetMesheryFilters_Remote(t *testing.T) {
	runRemoteParity(t, PersistMesheryFilters, func(remote *RemoteProvider, tc listParityCase) error {
		_, err := remote.GetMesheryFilters("token", "0", "10", tc.search, tc.order, nil)
		return err
	})
}

// --- applications -----------------------------------------------------------

func applicationNames(t *testing.T, raw []byte) []string {
	t.Helper()

	var page MesheryApplicationPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("unmarshal application page: %v", err)
	}
	names := make([]string, len(page.Applications))
	for i, a := range page.Applications {
		names[i] = a.Name
	}
	return names
}

func TestProviderParity_GetMesheryApplications_Local(t *testing.T) {
	runLocalParity(t, func(t *testing.T, tc listParityCase) []string {
		db := newMigratedDB(t)
		maap := &MesheryApplicationPersister{DB: db}
		for _, name := range tc.seed {
			if _, err := maap.SaveMesheryApplications([]MesheryApplication{{Name: name}}); err != nil {
				t.Fatalf("seed application %q: %v", name, err)
			}
		}
		stampUpdatedAt(t, db, "meshery_applications", tc.seed)

		local := &DefaultLocalProvider{MesheryApplicationPersister: maap}
		raw, err := local.GetMesheryApplications("", "0", "10", tc.search, tc.order, "")
		if err != nil {
			t.Fatalf("GetMesheryApplications: %v", err)
		}
		return applicationNames(t, raw)
	})
}

func TestProviderParity_GetMesheryApplications_Remote(t *testing.T) {
	runRemoteParity(t, PersistMesheryApplications, func(remote *RemoteProvider, tc listParityCase) error {
		_, err := remote.GetMesheryApplications("token", "0", "10", tc.search, tc.order, "")
		return err
	})
}
