package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/meshery/meshkit/models/catalog/v1alpha1"
)

// TestProviderParity_CatalogFilters checks that both providers narrow the
// design catalog by content class, technology and type.
func TestProviderParity_CatalogFilters(t *testing.T) {
	db := newMigratedDB(t)
	local := &DefaultLocalProvider{MesheryPatternPersister: &MesheryPatternPersister{DB: db}}
	seed := func(name, visibility string, data v1alpha1.CatalogData) {
		id := mustUUID(t)
		if err := db.Create(&MesheryPattern{ID: &id, Name: name, Visibility: visibility, CatalogData: data}).Error; err != nil {
			t.Fatalf("seed design %s: %v", name, err)
		}
	}
	mesh := v1alpha1.CatalogData{ContentClass: v1alpha1.Official, Type: "Deployment", Compatibility: []v1alpha1.CatalogDataCompatibility{"kubernetes", "istio"}}
	seed("mesh", Published, mesh)
	seed("metrics", Published, v1alpha1.CatalogData{ContentClass: v1alpha1.Verified, Type: "Observability", Compatibility: []v1alpha1.CatalogDataCompatibility{"kubernetes", "prometheus"}})
	seed("plain", Published, v1alpha1.CatalogData{})
	seed("secret", "private", mesh)

	for _, tc := range []struct {
		name string
		// page and size default to the first page of ten.
		page, size string
		// filters are the query params the remote provider must send.
		filters   url.Values
		want      []string
		wantTotal uint
	}{
		{name: "no filter", want: []string{"mesh", "metrics", "plain"}, wantTotal: 3},
		{name: "empty value", filters: url.Values{"class": {""}}, want: []string{"mesh", "metrics", "plain"}, wantTotal: 3},
		{name: "class", filters: url.Values{"class": {"official"}}, want: []string{"mesh"}, wantTotal: 1},
		{name: "a design without a class is community content", filters: url.Values{"class": {"community"}}, want: []string{"plain"}, wantTotal: 1},
		{name: "technology", filters: url.Values{"technology": {"prometheus"}}, want: []string{"metrics"}, wantTotal: 1},
		{name: "type, ignoring case", filters: url.Values{"type": {"deployment"}}, want: []string{"mesh"}, wantTotal: 1},
		{name: "any value of one filter", filters: url.Values{"technology": {"istio", "prometheus"}}, want: []string{"mesh", "metrics"}, wantTotal: 2},
		{name: "every filter must match", filters: url.Values{"class": {"official"}, "technology": {"prometheus"}}},
		{name: "second page of the matches", page: "1", size: "1", filters: url.Values{"technology": {"kubernetes"}}, want: []string{"metrics"}, wantTotal: 2},
		{name: "page past the matches", page: "5", size: "1", filters: url.Values{"technology": {"kubernetes"}}, wantTotal: 2},
		{name: "huge page and size", page: "9223372036854775807", size: "9223372036854775807", filters: url.Values{"technology": {"kubernetes"}}, wantTotal: 2},
		{name: "all matches without a page size", size: "0", filters: url.Values{"technology": {"kubernetes"}}, want: []string{"mesh", "metrics"}, wantTotal: 2},
	} {
		page, size := tc.page, tc.size
		if page == "" {
			page = "0"
		}
		if size == "" {
			size = "10"
		}
		list := func(p Provider) ([]byte, error) {
			return p.GetCatalogMesheryPatterns("token", page, size, "", "name asc", "", nil, tc.filters["class"], tc.filters["technology"], tc.filters["type"], nil, nil, nil)
		}

		t.Run(tc.name+"/local", func(t *testing.T) {
			raw, err := list(local)
			if err != nil {
				t.Fatalf("list the catalog: %v", err)
			}
			if got := patternNames(t, raw); !slices.Equal(got, tc.want) {
				t.Errorf("designs = %v, want %v", got, tc.want)
			}
			var body PatternsAPIResponse
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatalf("unmarshal the catalog page: %v", err)
			}
			if body.TotalCount != tc.wantTotal {
				t.Errorf("total count = %d, want %d", body.TotalCount, tc.wantTotal)
			}
		})
		t.Run(tc.name+"/remote", func(t *testing.T) {
			var query url.Values
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				query = r.URL.Query()
				_, _ = w.Write([]byte(`{}`))
			}))
			defer server.Close()

			remote := newTestRemoteProvider(t, server.URL)
			remote.Capabilities = Capabilities{{Feature: MesheryPatternsCatalog, Endpoint: "/parity"}}
			if _, err := list(remote); err != nil {
				t.Fatalf("remote call: %v", err)
			}
			for param, want := range tc.filters {
				if got := query[param]; !slices.Equal(got, want) {
					t.Errorf("remote forwarded %s = %v, want %v", param, got, want)
				}
			}
		})
	}
}
