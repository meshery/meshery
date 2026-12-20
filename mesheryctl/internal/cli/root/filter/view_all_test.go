// Copyright Meshery Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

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

// numberedFilters returns filters with deterministic IDs for pagination tests.
func numberedFilters(first, last int) []*models.MesheryFilter {
	filters := make([]*models.MesheryFilter, 0, last-first+1)
	for n := first; n <= last; n++ {
		id := core.Uuid{6: 0x40, 8: 0x80}
		binary.BigEndian.PutUint32(id[12:], uint32(n))
		filters = append(filters, &models.MesheryFilter{
			ID:   &id,
			Name: "filter-" + strconv.Itoa(n),
		})
	}
	return filters
}

// runViewAll invokes the actual command against a paginated HTTP stub. The
// stub serves pages in order and returns an empty page after the supplied set.
func runViewAll(t *testing.T, pages []models.MesheryFilterPage) (string, string, int, error) {
	t.Helper()
	require.NotEmpty(t, pages)

	mesheryctlflags.InitValidators(FilterCmd)
	mesheryDir := utils.IsolateMesheryHome(t)

	requests := 0
	httpmock.RegisterResponder(http.MethodGet, utils.MesheryEndpoint+"/api/filter", func(req *http.Request) (*http.Response, error) {
		requests++

		pageNumber := 0
		if raw := req.URL.Query().Get("page"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil {
				return nil, err
			}
			pageNumber = parsed
		}

		page := models.MesheryFilterPage{
			TotalCount: pages[len(pages)-1].TotalCount,
			Filters:    []*models.MesheryFilter{},
		}
		if pageNumber < len(pages) {
			page = pages[pageNumber]
		}
		page.Page = uint64(pageNumber)
		return httpmock.NewJsonResponse(http.StatusOK, page)
	})

	output, err := utils.RunMesheryctlCommand(t, utils.MesheryCommandRun{
		Cmd:        FilterCmd,
		Args:       []string{"view", "--all", "--output-format", "json", "--save"},
		CommandDir: utils.CallerDir(t),
	})
	return output, filepath.Join(mesheryDir, "filters_all.json"), requests, err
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
			pages: []models.MesheryFilterPage{{PageSize: 10000, TotalCount: 0, Filters: []*models.MesheryFilter{}}},
		},
		{
			name:  "single page",
			pages: []models.MesheryFilterPage{{PageSize: 10000, TotalCount: 2, Filters: numberedFilters(1, 2)}},
			want:  numberedFilters(1, 2),
		},
		{
			name: "one filter beyond the requested page size",
			pages: []models.MesheryFilterPage{
				{PageSize: 10000, TotalCount: 10001, Filters: numberedFilters(1, 10000)},
				{PageSize: 10000, TotalCount: 10001, Filters: numberedFilters(10001, 10001)},
			},
			want: numberedFilters(1, 10001),
		},
		{
			name: "overlapping pages retain each ID once",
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
			output, savedPath, requests, err := runViewAll(t, tt.pages)
			require.NoError(t, err)
			require.Equal(t, len(tt.pages), requests)

			saved, readErr := os.ReadFile(savedPath)
			require.NoError(t, readErr)
			requireExportedFilters(t, []byte(output), tt.want)
			requireExportedFilters(t, saved, tt.want)
		})
	}
}

func TestFilterViewAllRejectsIncompleteExport(t *testing.T) {
	tests := []struct {
		name  string
		pages []models.MesheryFilterPage
	}{
		{
			name: "provider stops returning filters",
			pages: []models.MesheryFilterPage{
				{PageSize: 2, TotalCount: 3, Filters: numberedFilters(1, 2)},
			},
		},
		{
			name: "provider repeats a page",
			pages: []models.MesheryFilterPage{
				{PageSize: 2, TotalCount: 3, Filters: numberedFilters(1, 2)},
				{PageSize: 2, TotalCount: 3, Filters: numberedFilters(1, 2)},
			},
		},
		{
			name: "falling total does not hide an incomplete export",
			pages: []models.MesheryFilterPage{
				{PageSize: 2, TotalCount: 4, Filters: numberedFilters(1, 2)},
				{PageSize: 2, TotalCount: 3, Filters: numberedFilters(4, 4)},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output, savedPath, _, err := runViewAll(t, tt.pages)
			require.ErrorContains(t, err, "incomplete filter export")
			require.Equal(t, display.ErrPaginationCode, mkerrors.GetCode(err))
			require.NotContains(t, output, "filter-1")

			_, statErr := os.Stat(savedPath)
			require.True(t, os.IsNotExist(statErr), "partial export must not be saved")
		})
	}
}

func TestFilterViewAllRejectsFiltersWithoutID(t *testing.T) {
	withoutID := &models.MesheryFilter{Name: "filter-without-id"}
	tests := []struct {
		name  string
		pages []models.MesheryFilterPage
	}{
		{
			name: "ID-less row repeated across pages",
			pages: []models.MesheryFilterPage{
				{PageSize: 2, TotalCount: 4, Filters: append(numberedFilters(1, 1), withoutID)},
				{PageSize: 2, TotalCount: 4, Filters: append(numberedFilters(2, 2), withoutID)},
			},
		},
		{
			name: "ID-less row on an otherwise complete page",
			pages: []models.MesheryFilterPage{
				{PageSize: 2, TotalCount: 2, Filters: append(numberedFilters(1, 1), withoutID)},
			},
		},
		{
			name: "all-zero ID",
			pages: []models.MesheryFilterPage{
				{PageSize: 2, TotalCount: 1, Filters: []*models.MesheryFilter{{ID: &core.Uuid{}, Name: "filter-zero-id"}}},
			},
		},
		{
			name: "null filter entry",
			pages: []models.MesheryFilterPage{
				{PageSize: 2, TotalCount: 1, Filters: []*models.MesheryFilter{nil}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			output, savedPath, _, err := runViewAll(t, tt.pages)
			require.ErrorContains(t, err, "filter without an ID")
			require.Equal(t, display.ErrPaginationCode, mkerrors.GetCode(err))
			require.NotContains(t, output, "\"filters\"")

			_, statErr := os.Stat(savedPath)
			require.True(t, os.IsNotExist(statErr), "invalid response must not be saved")
		})
	}
}
