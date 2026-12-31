package models

import (
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/meshery/meshkit/models/catalog/v1alpha1"
)

// TestProviderParity_CatalogFilters checks that both providers narrow the
// design catalog by content class, technology and type.
func TestProviderParity_CatalogFilters(t *testing.T) {
	type filters struct{ class, technology, patternType []string }
	list := func(p Provider, in listInputs, f filters) (any, error) {
		return p.GetCatalogMesheryPatterns("token", in.page, in.size, "", "name asc", "", nil, f.class, f.technology, f.patternType, nil, nil, nil)
	}
	all := listInputs{page: "0", size: "10"}

	seed := func(t *testing.T, s *parityStore, name, visibility string, data v1alpha1.CatalogData) {
		t.Helper()
		s.create(t, &MesheryPattern{ID: uuidPtr(mustUUID(t)), Name: name, Visibility: visibility, CatalogData: data})
	}
	mesh := v1alpha1.CatalogData{ContentClass: v1alpha1.Official, Type: "Deployment", Compatibility: []v1alpha1.CatalogDataCompatibility{"kubernetes", "istio"}}
	store := newParityStore(t)
	seed(t, store, "mesh", Published, mesh)
	seed(t, store, "metrics", Published, v1alpha1.CatalogData{ContentClass: v1alpha1.Verified, Type: "Observability", Compatibility: []v1alpha1.CatalogDataCompatibility{"kubernetes", "prometheus"}})
	seed(t, store, "plain", Published, v1alpha1.CatalogData{})
	seed(t, store, "secret", "private", mesh)

	for _, tc := range []struct {
		name  string
		in    listInputs
		f     filters
		want  []string
		query url.Values
	}{
		{"no filter", all, filters{}, []string{"mesh", "metrics", "plain"}, url.Values{}},
		{"class", all, filters{class: []string{"official"}}, []string{"mesh"}, url.Values{"class": {"official"}}},
		{"a design without a class is community content", all, filters{class: []string{"community"}}, []string{"plain"}, url.Values{"class": {"community"}}},
		{"technology", all, filters{technology: []string{"prometheus"}}, []string{"metrics"}, url.Values{"technology": {"prometheus"}}},
		{"type, ignoring case", all, filters{patternType: []string{"deployment"}}, []string{"mesh"}, url.Values{"type": {"deployment"}}},
		{"any value of one filter", all, filters{technology: []string{"istio", "prometheus"}}, []string{"mesh", "metrics"}, url.Values{"technology": {"istio", "prometheus"}}},
		{"every filter must match", all, filters{class: []string{"official"}, technology: []string{"prometheus"}}, nil, url.Values{"class": {"official"}, "technology": {"prometheus"}}},
		{"second page of the matches", listInputs{page: "1", size: "1"}, filters{technology: []string{"kubernetes"}}, []string{"metrics"}, url.Values{"technology": {"kubernetes"}}},
	} {
		t.Run(tc.name+"/local", func(t *testing.T) {
			page, err := list(store.DefaultLocalProvider, tc.in, tc.f)
			if got := namesIn(t, "patterns", page, err); !slices.Equal(got, tc.want) {
				t.Errorf("designs = %v, want %v", got, tc.want)
			}
		})
		t.Run(tc.name+"/remote", func(t *testing.T) {
			assertForwards(t, MesheryPatternsCatalog, tc.query, func(p Provider, _ *http.Request) (any, error) {
				return list(p, tc.in, tc.f)
			})
		})
	}
}
