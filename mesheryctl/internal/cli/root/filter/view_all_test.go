package filter

import (
	"encoding/binary"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/schemas/models/core"
	"github.com/stretchr/testify/require"
)

// numberedFilters returns filters whose IDs encode the numbers first..last.
func numberedFilters(first, last int) []*models.MesheryFilter {
	filters := make([]*models.MesheryFilter, 0, last-first+1)
	for n := first; n <= last; n++ {
		id := core.Uuid{6: 0x40, 8: 0x80}
		binary.BigEndian.PutUint32(id[12:], uint32(n))
		filters = append(filters, &models.MesheryFilter{ID: &id, Name: "filter-" + strconv.Itoa(n)})
	}
	return filters
}

// runViewAll runs `filter view --all -o json --save` against a server that
// answers page N with pages[N], and an empty page beyond the last one. It
// returns stdout, the path the export is saved to, and the request count.
func runViewAll(t *testing.T, pages []models.MesheryFilterPage) (string, string, int, error) {
	t.Helper()
	mesheryctlflags.InitValidators(FilterCmd)
	mesheryDir := utils.IsolateMesheryHome(t)

	requests := 0
	httpmock.RegisterResponder(http.MethodGet, utils.MesheryEndpoint+"/api/filter", func(req *http.Request) (*http.Response, error) {
		requests++
		// The server treats an absent page as the first one.
		n := 0
		if raw := req.URL.Query().Get("page"); raw != "" {
			var err error
			if n, err = strconv.Atoi(raw); err != nil {
				return nil, err
			}
		}
		page := models.MesheryFilterPage{TotalCount: pages[len(pages)-1].TotalCount, Filters: []*models.MesheryFilter{}}
		if n < len(pages) {
			page = pages[n]
		}
		page.Page = uint64(n)
		return httpmock.NewJsonResponse(http.StatusOK, page)
	})

	out, err := utils.RunMesheryctlCommand(t, utils.MesheryCommandRun{
		Cmd:        FilterCmd,
		Args:       []string{"view", "--all", "--output-format", "json", "--save"},
		CommandDir: utils.CallerDir(t),
	})
	return out, filepath.Join(mesheryDir, "filters_all.json"), requests, err
}

func requireExportedFilters(t *testing.T, raw []byte, want []*models.MesheryFilter) {
	t.Helper()
	var got models.MesheryFilterPage
	require.NoError(t, json.Unmarshal(raw, &got))
	require.Equal(t, len(want), got.TotalCount)
	require.Len(t, got.Filters, len(want))
	for i := range want {
		require.Equal(t, want[i].ID, got.Filters[i].ID, "filter at index %d", i)
	}
}

func TestFilterViewAllExportsEveryPage(t *testing.T) {
	tests := []struct {
		name  string
		pages []models.MesheryFilterPage
		want  []*models.MesheryFilter
	}{
		{
			name:  "no filters",
			pages: []models.MesheryFilterPage{{PageSize: 10000, Filters: []*models.MesheryFilter{}}},
		},
		{
			name:  "single page",
			pages: []models.MesheryFilterPage{{PageSize: 10000, TotalCount: 2, Filters: numberedFilters(1, 2)}},
			want:  numberedFilters(1, 2),
		},
		{
			name: "one filter past the requested page size",
			pages: []models.MesheryFilterPage{
				{PageSize: 10000, TotalCount: 10001, Filters: numberedFilters(1, 10000)},
				{PageSize: 10000, TotalCount: 10001, Filters: numberedFilters(10001, 10001)},
			},
			want: numberedFilters(1, 10001),
		},
		{
			name: "filter repeated after one is added between requests",
			pages: []models.MesheryFilterPage{
				{PageSize: 2, TotalCount: 3, Filters: numberedFilters(1, 2)},
				{PageSize: 2, TotalCount: 4, Filters: numberedFilters(2, 3)},
				{PageSize: 2, TotalCount: 4, Filters: numberedFilters(4, 4)},
			},
			want: numberedFilters(1, 4),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, savedPath, requests, err := runViewAll(t, tt.pages)
			require.NoError(t, err)
			require.Equal(t, len(tt.pages), requests)
			saved, err := os.ReadFile(savedPath)
			require.NoError(t, err)
			requireExportedFilters(t, []byte(out), tt.want)
			requireExportedFilters(t, saved, tt.want)
		})
	}
}

func TestFilterViewAllRejectsIncompleteExport(t *testing.T) {
	tests := []struct {
		name  string
		pages []models.MesheryFilterPage
	}{
		{"server stops returning filters", []models.MesheryFilterPage{
			{PageSize: 2, TotalCount: 3, Filters: numberedFilters(1, 2)},
		}},
		{"server repeats the same page", []models.MesheryFilterPage{
			{PageSize: 2, TotalCount: 3, Filters: numberedFilters(1, 2)},
			{PageSize: 2, TotalCount: 3, Filters: numberedFilters(1, 2)},
		}},
		{"deletion between requests hides a filter", []models.MesheryFilterPage{
			{PageSize: 2, TotalCount: 4, Filters: numberedFilters(1, 2)},
			{PageSize: 2, TotalCount: 3, Filters: numberedFilters(4, 4)},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, savedPath, _, err := runViewAll(t, tt.pages)
			require.ErrorContains(t, err, "incomplete filter export")
			require.Equal(t, display.ErrPaginationCode, mkerrors.GetCode(err))
			require.NotContains(t, out, "filter-1")
			require.NoFileExists(t, savedPath)
		})
	}
}

func TestFilterViewAllRejectsFiltersWithoutID(t *testing.T) {
	withoutID := &models.MesheryFilter{Name: "filter-without-id"}
	tests := []struct {
		name  string
		pages []models.MesheryFilterPage
	}{
		// Counting the repeated row would reach the total with filter 3 missing.
		{"repeated across pages", []models.MesheryFilterPage{
			{PageSize: 2, TotalCount: 4, Filters: append(numberedFilters(1, 1), withoutID)},
			{PageSize: 2, TotalCount: 4, Filters: append(numberedFilters(2, 2), withoutID)},
		}},
		{"missing ID on an otherwise complete page", []models.MesheryFilterPage{
			{PageSize: 2, TotalCount: 2, Filters: append(numberedFilters(1, 1), withoutID)},
		}},
		{"all-zero ID", []models.MesheryFilterPage{
			{PageSize: 2, TotalCount: 1, Filters: []*models.MesheryFilter{{ID: &core.Uuid{}, Name: "filter-zero-id"}}},
		}},
		{"null entry", []models.MesheryFilterPage{
			{PageSize: 2, TotalCount: 1, Filters: []*models.MesheryFilter{nil}},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, savedPath, _, err := runViewAll(t, tt.pages)
			require.ErrorContains(t, err, "filter without an ID")
			require.Equal(t, display.ErrPaginationCode, mkerrors.GetCode(err))
			require.NotContains(t, out, `"filters"`)
			require.NoFileExists(t, savedPath)
		})
	}
}
