package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/gofrs/uuid"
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
//
// It starts with the list methods where parity matters most. More domains, and
// a documented inventory of every method's input handling, follow in later
// changes.

// listParitySearchOrderCases is the shared behaviour table for list methods
// that take a name search and an order. Each case seeds a set of records, sets
// the inputs under test, and states the names the list must return, in order.
// Every seed order is deliberately neither alphabetical nor the default
// (updated_at desc) order, so a provider that drops search or order cannot pass
// by coincidence.
var listParitySearchOrderCases = []struct {
	name          string
	seed          []string
	search, order string
	wantNames     []string
}{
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
}

// assertRemoteForwardsSearchOrder runs call against a fake backend that records
// the query it receives, then checks the remote provider forwarded the given
// search and order as query params. An empty input is not asserted, since the
// remote provider only sets a param when its value is non-empty.
func assertRemoteForwardsSearchOrder(t *testing.T, feature Feature, search, order string, call func(remote *RemoteProvider) error) {
	t.Helper()

	var gotQuery url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	remote := newTestRemoteProvider(t, server.URL)
	remote.Capabilities = Capabilities{{Feature: feature, Endpoint: "/parity"}}

	if err := call(remote); err != nil {
		t.Fatalf("remote call: %v", err)
	}
	if search != "" {
		if got := gotQuery.Get("search"); got != search {
			t.Errorf("remote forwarded search = %q, want %q (query %v)", got, search, gotQuery)
		}
	}
	if order != "" {
		if got := gotQuery.Get("order"); got != order {
			t.Errorf("remote forwarded order = %q, want %q (query %v)", got, order, gotQuery)
		}
	}
}

// --- performance profiles ---------------------------------------------------

// newLocalProviderWithProfiles stores performance profiles with the given names
// and returns a local provider backed by the same in-memory database.
func newLocalProviderWithProfiles(t *testing.T, names ...string) *DefaultLocalProvider {
	t.Helper()

	ppp := &PerformanceProfilePersister{DB: newMigratedDB(t)}
	for _, name := range names {
		id := mustUUID(t)
		if err := ppp.SavePerformanceProfile(id, &PerformanceProfile{ID: id, Name: name, Owner: mustUUID(t)}); err != nil {
			t.Fatalf("seed profile %q: %v", name, err)
		}
	}
	return &DefaultLocalProvider{PerformanceProfilesPersister: ppp}
}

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
	for _, tc := range listParitySearchOrderCases {
		t.Run(tc.name, func(t *testing.T) {
			local := newLocalProviderWithProfiles(t, tc.seed...)

			raw, err := local.GetPerformanceProfiles("", "0", "10", tc.search, tc.order)
			if err != nil {
				t.Fatalf("GetPerformanceProfiles: %v", err)
			}
			if got := performanceProfileNames(t, raw); !slices.Equal(got, tc.wantNames) {
				t.Errorf("local provider returned %v, want %v (search=%q order=%q): the input did not take effect",
					got, tc.wantNames, tc.search, tc.order)
			}
		})
	}
}

// TestProviderParity_GetPerformanceProfiles_Remote asserts the remote provider
// forwards the same search and order to its backend.
func TestProviderParity_GetPerformanceProfiles_Remote(t *testing.T) {
	for _, tc := range listParitySearchOrderCases {
		t.Run(tc.name, func(t *testing.T) {
			assertRemoteForwardsSearchOrder(t, PersistPerformanceProfiles, tc.search, tc.order, func(remote *RemoteProvider) error {
				_, err := remote.GetPerformanceProfiles("token", "0", "10", tc.search, tc.order)
				return err
			})
		})
	}
}

// --- environments -----------------------------------------------------------

// newLocalProviderWithEnvironments stores environments with the given names
// under one organization and returns a local provider backed by the same
// in-memory database.
func newLocalProviderWithEnvironments(t *testing.T, orgID uuid.UUID, names ...string) *DefaultLocalProvider {
	t.Helper()

	provider := newTestLocalProviderWithEnvironmentDB(t)
	for _, name := range names {
		payload := &environment.EnvironmentPayload{Name: name, OrgID: orgID}
		if _, err := provider.SaveEnvironment(nil, payload, "", false); err != nil {
			t.Fatalf("seed environment %q: %v", name, err)
		}
	}
	return provider
}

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

// TestProviderParity_GetEnvironments_Local asserts the local provider honours
// search and order, the same contract the remote provider already follows.
func TestProviderParity_GetEnvironments_Local(t *testing.T) {
	orgID := uuid.Must(uuid.NewV4())
	for _, tc := range listParitySearchOrderCases {
		t.Run(tc.name, func(t *testing.T) {
			local := newLocalProviderWithEnvironments(t, orgID, tc.seed...)

			raw, err := local.GetEnvironments("", "0", "10", tc.search, tc.order, "", "")
			if err != nil {
				t.Fatalf("GetEnvironments: %v", err)
			}
			if got := environmentNames(t, raw); !slices.Equal(got, tc.wantNames) {
				t.Errorf("local provider returned %v, want %v (search=%q order=%q): the input did not take effect",
					got, tc.wantNames, tc.search, tc.order)
			}
		})
	}
}

// TestProviderParity_GetEnvironments_Remote asserts the remote provider
// forwards the same search and order to its backend.
func TestProviderParity_GetEnvironments_Remote(t *testing.T) {
	for _, tc := range listParitySearchOrderCases {
		t.Run(tc.name, func(t *testing.T) {
			assertRemoteForwardsSearchOrder(t, PersistEnvironments, tc.search, tc.order, func(remote *RemoteProvider) error {
				_, err := remote.GetEnvironments("token", "0", "10", tc.search, tc.order, "", "")
				return err
			})
		})
	}
}

// --- designs (patterns), filters, applications -----------------------------

// GetMesheryPatterns, GetMesheryFilters and GetMesheryApplications already
// forward search and order on both providers: the local side passes them to its
// persister, and these tests pin the remote forwarding contract against
// regression. The local behaviour is recorded in the parity inventory that
// ships with the docs. GetMesheryPatterns additionally drops includeMetrics and
// populate on the local provider; that gap is tracked in the inventory rather
// than asserted here, since this change carries no fix for it.

func TestProviderParity_GetMesheryPatterns_Remote(t *testing.T) {
	for _, tc := range listParitySearchOrderCases {
		t.Run(tc.name, func(t *testing.T) {
			assertRemoteForwardsSearchOrder(t, PersistMesheryPatterns, tc.search, tc.order, func(remote *RemoteProvider) error {
				_, err := remote.GetMesheryPatterns("token", "0", "10", tc.search, tc.order, "", nil, "", nil)
				return err
			})
		})
	}
}

func TestProviderParity_GetMesheryFilters_Remote(t *testing.T) {
	for _, tc := range listParitySearchOrderCases {
		t.Run(tc.name, func(t *testing.T) {
			assertRemoteForwardsSearchOrder(t, PersistMesheryFilters, tc.search, tc.order, func(remote *RemoteProvider) error {
				_, err := remote.GetMesheryFilters("token", "0", "10", tc.search, tc.order, nil)
				return err
			})
		})
	}
}

func TestProviderParity_GetMesheryApplications_Remote(t *testing.T) {
	for _, tc := range listParitySearchOrderCases {
		t.Run(tc.name, func(t *testing.T) {
			assertRemoteForwardsSearchOrder(t, PersistMesheryApplications, tc.search, tc.order, func(remote *RemoteProvider) error {
				_, err := remote.GetMesheryApplications("token", "0", "10", tc.search, tc.order, "")
				return err
			})
		})
	}
}
