package filter

import (
	"encoding/binary"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/server/models"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"github.com/stretchr/testify/require"
)

func paginationFilter(number uint32) *models.MesheryFilter {
	id := core.Uuid{6: 0x40, 8: 0x80}
	binary.BigEndian.PutUint32(id[12:], number)
	return &models.MesheryFilter{ID: &id, Name: "auth"}
}

func searchFilterPages(t *testing.T, name string, pages ...models.MesheryFilterPage) (*models.MesheryFilterPage, error) {
	t.Helper()
	var requested []url.Values
	mockFilterAPI(t, func(req *http.Request) (*http.Response, error) {
		query := req.URL.Query()
		requested = append(requested, query)
		page, err := strconv.Atoi(query.Get("page"))
		if err != nil || page < 0 || page >= len(pages) || len(requested) > len(pages) {
			return nil, fmt.Errorf("unexpected filter search request: %s", req.URL)
		}
		response := pages[page]
		response.Page = uint64(page)
		return httpmock.NewJsonResponse(http.StatusOK, response)
	})
	got, err := fetchFilterSearch(name)
	require.Len(t, requested, len(pages), "number of search requests")
	for i, query := range requested {
		require.Equal(t, name, query.Get("search"))
		require.Equal(t, strconv.Itoa(i), query.Get("page"), "requested page")
	}
	return got, err
}

func requireIncompleteFilterPages(t *testing.T, pages ...models.MesheryFilterPage) {
	t.Helper()
	got, err := searchFilterPages(t, "auth", pages...)
	require.Nil(t, got)
	require.ErrorContains(t, err, "incomplete filter search results")
	require.Equal(t, display.ErrPaginationCode, mkerrors.GetCode(err))
}

func TestFetchFilterSearchOverlappingPages(t *testing.T) {
	a, b, c, d := paginationFilter(4), paginationFilter(2), paginationFilter(1), paginationFilter(3)
	wantIDs := []core.Uuid{*a.ID, *b.ID, *c.ID, *d.ID}
	repeatedB := paginationFilter(2)
	repeatedB.Name = "auth renamed"

	for _, tt := range []struct {
		name       string
		firstTotal int
		laterTotal int
	}{
		{"fixed total", 4, 4},
		{"increasing total", 3, 4},
		{"decreasing total", 4, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := searchFilterPages(t, "auth",
				models.MesheryFilterPage{PageSize: 2, TotalCount: tt.firstTotal, Filters: []*models.MesheryFilter{a, b}},
				models.MesheryFilterPage{PageSize: 2, TotalCount: tt.laterTotal, Filters: []*models.MesheryFilter{repeatedB, c}},
				models.MesheryFilterPage{PageSize: 2, TotalCount: tt.laterTotal, Filters: []*models.MesheryFilter{d}},
			)
			require.NoError(t, err)
			require.NotNil(t, got)
			require.Equal(t, len(wantIDs), got.TotalCount)
			require.Len(t, got.Filters, len(wantIDs))
			for i, want := range wantIDs {
				row := got.Filters[i]
				require.NotNil(t, row)
				require.NotNil(t, row.ID)
				require.Equalf(t, want, *row.ID, "ID at index %d", i)
			}
			require.Equal(t, "auth", got.Filters[1].Name)
		})
	}
}

func TestFetchFilterSearchIncompletePages(t *testing.T) {
	t.Run("negative total on empty page", func(t *testing.T) {
		requireIncompleteFilterPages(t, models.MesheryFilterPage{PageSize: 1, TotalCount: -1})
	})
	const size = 10000
	first := models.MesheryFilterPage{PageSize: size, TotalCount: size + 1, Filters: make([]*models.MesheryFilter, size)}
	for i := range first.Filters {
		first.Filters[i] = paginationFilter(uint32(i + 1))
	}
	t.Run("first page exceeds total", func(t *testing.T) {
		page := first
		page.TotalCount = size - 1
		requireIncompleteFilterPages(t, page)
	})
	for _, tt := range []struct {
		name    string
		total   int
		filters []*models.MesheryFilter
	}{
		{"replayed last ID", size + 1, []*models.MesheryFilter{paginationFilter(size)}},
		{"only missing IDs", size + 1, []*models.MesheryFilter{nil, {Name: "auth"}}},
		{"only zero UUID", size + 1, []*models.MesheryFilter{{ID: new(core.Uuid), Name: "auth"}}},
		{"empty page", size + 1, nil},
		{"empty page with decreased total", size, nil},
		{"later page exceeds total", size + 1, []*models.MesheryFilter{paginationFilter(size), paginationFilter(size + 1), paginationFilter(size + 2)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			next := models.MesheryFilterPage{PageSize: size, TotalCount: tt.total, Filters: tt.filters}
			requireIncompleteFilterPages(t, first, next)
		})
	}
}

func TestFetchFilterSearchStallsAfterGrowthAndDecrease(t *testing.T) {
	requireIncompleteFilterPages(t,
		models.MesheryFilterPage{PageSize: 1, TotalCount: 2, Filters: []*models.MesheryFilter{paginationFilter(1)}},
		models.MesheryFilterPage{PageSize: 1, TotalCount: 4, Filters: []*models.MesheryFilter{paginationFilter(2)}},
		models.MesheryFilterPage{PageSize: 1, TotalCount: 3, Filters: []*models.MesheryFilter{paginationFilter(3)}},
		models.MesheryFilterPage{PageSize: 1, TotalCount: 3, Filters: []*models.MesheryFilter{paginationFilter(3)}},
	)
}

func TestFetchFilterSearchLegacyPages(t *testing.T) {
	a, b, c := paginationFilter(1), paginationFilter(2), paginationFilter(3)
	rows := map[string][]*models.MesheryFilter{"0": {a, b}, "1": {b, c}}
	var requested []string
	mockFilterAPI(t, func(req *http.Request) (*http.Response, error) {
		page := req.URL.Query().Get("page")
		requested = append(requested, page)
		if rows[page] == nil || len(requested) > 2 {
			return nil, fmt.Errorf("unexpected page %q", page)
		}
		return httpmock.NewJsonResponse(http.StatusOK, map[string]any{
			"page_size": 2, "total_count": 3, "filters": rows[page],
		})
	})
	got, err := fetchFilterSearch("auth")
	require.NoError(t, err)
	require.Equal(t, []string{"0", "1"}, requested)
	require.Len(t, got.Filters, 3)
	require.Equal(t, []*core.Uuid{a.ID, b.ID, c.ID}, []*core.Uuid{got.Filters[0].ID, got.Filters[1].ID, got.Filters[2].ID})
}

func TestFetchFilterSearchPageLimit(t *testing.T) {
	pages := make([]models.MesheryFilterPage, 50)
	for i := range pages {
		pages[i] = models.MesheryFilterPage{
			PageSize: 1, TotalCount: i + 2, Filters: []*models.MesheryFilter{paginationFilter(uint32(i + 1))},
		}
	}
	got, err := searchFilterPages(t, "auth", pages...)
	require.Nil(t, got)
	require.ErrorContains(t, err, "50-page limit")
	require.Equal(t, display.ErrPaginationCode, mkerrors.GetCode(err))

	pages[49].TotalCount = 50
	got, err = searchFilterPages(t, "auth", pages...)
	require.NoError(t, err)
	require.Len(t, got.Filters, 50)
}
