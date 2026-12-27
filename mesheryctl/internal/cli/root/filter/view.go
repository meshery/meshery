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
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/meshery/meshery/server/models"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/viewoutput"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type filterViewFlags struct {
	ViewAllFlag  bool   `json:"all" validate:"boolean"`
	OutputFormat string `json:"output-format" validate:"required,oneof=json yaml"`
	Save         bool   `json:"save" validate:"boolean"`
}

var filterViewFlagsProvided filterViewFlags

var viewCmd = &cobra.Command{
	Use:   "view",
	Short: "View filter(s)",
	Long: `Displays the contents of a specific filter based on name or id.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/filter/view`,
	Example: `
// View the specified WASM filter
// Provide a full filter name or a unique ID prefix.
mesheryctl filter view "[filter-name | ID]"

// View all filter files
mesheryctl filter view --all

// View all filter files in json
mesheryctl filter view --all --output-format json

// View all filter files in json and save it to a file
mesheryctl filter view --all --output-format json -s

// View multi-word named filter files. Multi-word filter names should be enclosed in quotes
mesheryctl filter view "filter name"
        `,
	Args: func(_ *cobra.Command, args []string) error {
		const errMsg = "Usage: mesheryctl filter view [filter-name | ID]\nRun 'mesheryctl filter view --help' to see detailed help message"
		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("accepts at most 1 arg, received %d\n\n%s", len(args), errMsg))
		}
		if len(args) > 0 && filterViewFlagsProvided.ViewAllFlag {
			return ErrViewAllWithName("view")
		}
		if (len(args) == 0 || args[0] == "") && !filterViewFlagsProvided.ViewAllFlag {
			return utils.ErrInvalidNameOrID(errors.New(errFilterNameOrIDNotProvided))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		// The output format is case-insensitive, as in the rest of the CLI;
		// the oneof tag below is not, so normalize the value first.
		filterViewFlagsProvided.OutputFormat = strings.ToLower(strings.TrimSpace(filterViewFlagsProvided.OutputFormat))
		return mesheryctlflags.ValidateCmdFlags(cmd, &filterViewFlagsProvided)
	},

	RunE: func(cmd *cobra.Command, args []string) error {

		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return utils.ErrLoadConfig(err)
		}

		filter := ""
		isID := false
		if len(args) > 0 {
			filter, isID, err = utils.ValidId(mctlCfg.GetBaseMesheryURL(), args[0], "filter")
			if err != nil {
				return utils.ErrInvalidNameOrID(err)
			}
		}

		var selectedFilter *models.MesheryFilter
		var filterPage *models.MesheryFilterPage
		if isID {
			// Fetch single filter
			filter, err := api.Fetch[models.MesheryFilter]("api/filter/" + filter)
			if err != nil {
				return err
			}
			selectedFilter = filter
		} else {
			page, err := fetchFilterPages(filter, filterViewFlagsProvided.ViewAllFlag, api.Fetch[models.MesheryFilterPage])
			if err != nil {
				return err
			}
			filterPage = page

			if !filterViewFlagsProvided.ViewAllFlag {
				selectedFilter, err = selectFilterByName(page.Filters, filter)
				if err != nil {
					return err
				}
			}
		}

		var data any

		if filterViewFlagsProvided.ViewAllFlag {
			data = filterPage
		} else {
			data = selectedFilter
		}

		savePath := ""

		if filterViewFlagsProvided.Save {
			var fileName string

			if filterViewFlagsProvided.ViewAllFlag {
				fileName = fmt.Sprintf(
					"filters_all.%s",
					strings.ToLower(filterViewFlagsProvided.OutputFormat),
				)
			} else {
				shortID := utils.TruncateID(utils.FormatUUID(selectedFilter.ID, "unknown"))

				sanitizedName := utils.SanitizeFileName(selectedFilter.Name)
				if sanitizedName == "" {
					sanitizedName = shortID
				}

				fileName = fmt.Sprintf(
					"filter_%s_%s.%s",
					sanitizedName,
					shortID,
					strings.ToLower(filterViewFlagsProvided.OutputFormat),
				)
			}

			savePath = filepath.Join(utils.MesheryFolder, fileName)
		}

		return viewoutput.HandleViewOutput(
			filterViewFlagsProvided.OutputFormat,
			data,
			cmd.OutOrStdout(),
			savePath,
		)

	},
}

// fetchFilterPages collects pages in provider order, preserving first-seen
// order and deduplicating IDs. Nil IDs are never deduplicated. With --all the
// zero UUID is deduplicated like any other ID, because the local provider can
// persist a filter under it; name search keeps its existing zero-UUID handling.
// Offset pagination cannot guarantee a consistent snapshot during concurrent
// mutations; cursor or snapshot support would be needed for that stronger
// guarantee.
func fetchFilterPages(searchTerm string, viewAll bool, fetch func(string) (*models.MesheryFilterPage, error)) (*models.MesheryFilterPage, error) {
	const requestedPageSize = 10000
	result := &models.MesheryFilterPage{}
	seenIDs := make(map[string]struct{})
	var pageSize uint64
	var maxTotalCount int

	for pageNum := 0; ; pageNum++ {
		query := fmt.Sprintf("api/filter?pagesize=%d", requestedPageSize)
		if !viewAll && searchTerm != "" {
			query += "&search=" + url.QueryEscape(searchTerm)
		}
		query += fmt.Sprintf("&page=%d", pageNum)

		page, err := fetch(query)
		if err != nil {
			if meshkiterrors.GetCode(err) == utils.ErrInactiveTokenCode {
				return nil, err
			}
			return nil, display.ErrPagination(err, pageNum)
		}
		if page == nil {
			return nil, display.ErrPagination(fmt.Errorf("empty filter response"), pageNum)
		}

		if pageNum == 0 {
			pageSize = page.PageSize
			result.Filters = make([]*models.MesheryFilter, 0, len(page.Filters))
		} else if page.PageSize != pageSize {
			return nil, display.ErrPagination(fmt.Errorf("filter page size changed"), pageNum)
		}

		// --all must complete against the highest observed total.
		// Name searches use the latest page's total because concurrent
		// deletions can legitimately reduce the number of matches.
		completionCount := page.TotalCount
		if viewAll {
			if page.TotalCount > maxTotalCount {
				maxTotalCount = page.TotalCount
			}
			completionCount = maxTotalCount
		}

		addedOnPage := 0
		for _, filter := range page.Filters {
			if filter == nil {
				continue
			}
			// SaveMesheryFilter assigns an ID only when the input ID is nil, so a
			// filter can be stored under the zero UUID. If --all skipped it here,
			// a zero-ID row repeated across offset pages would be counted twice
			// and could satisfy completionCount while another filter is missing.
			if filter.ID != nil && (viewAll || !filter.ID.IsNil()) {
				id := filter.ID.String()
				if _, exists := seenIDs[id]; exists {
					continue
				}
				seenIDs[id] = struct{}{}
			}
			result.Filters = append(result.Filters, filter)
			addedOnPage++
		}

		// Check completion before the empty-page/no-progress guard.
		// A falling total can make an empty terminal page successful
		// for a name search.
		if len(result.Filters) >= completionCount {
			result.Page = 0
			result.PageSize = uint64(len(result.Filters))
			result.TotalCount = len(result.Filters)
			return result, nil
		}

		if pageSize == 0 || len(page.Filters) == 0 || addedOnPage == 0 {
			err := fmt.Errorf(
				"incomplete filter results: received %d of %d filters",
				len(result.Filters),
				completionCount,
			)
			return nil, display.ErrPagination(err, pageNum)
		}
	}
}

var runFilterSelectPrompt = utils.RunSelectPrompt

// selectFilterByName prefers case-sensitive whole-name matches, then falls
// back to case-insensitive whole-name matches. Substring results are ignored.
func selectFilterByName(filters []*models.MesheryFilter, name string) (*models.MesheryFilter, error) {
	var exact, folded []*models.MesheryFilter
	for _, filter := range filters {
		if filter == nil {
			continue
		}
		if filter.Name == name {
			exact = append(exact, filter)
		} else if strings.EqualFold(filter.Name, name) {
			folded = append(folded, filter)
		}
	}
	matches := exact
	if len(matches) == 0 {
		matches = folded
	}
	if len(matches) == 0 {
		return nil, ErrFilterNotFound(name, "view")
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	items := make([]string, len(matches))
	for i, filter := range matches {
		items[i] = fmt.Sprintf("Name: %s, ID: %s", filter.Name, utils.FormatUUID(filter.ID, "unknown"))
	}
	i, err := runFilterSelectPrompt("Select filter", items)
	if err != nil {
		return nil, err
	}
	if i < 0 || i >= len(matches) {
		return nil, fmt.Errorf("invalid filter selection: %d", i)
	}
	return matches[i], nil
}

func init() {
	viewCmd.Flags().BoolVarP(&filterViewFlagsProvided.ViewAllFlag, "all", "a", false, "(optional) view all filters available")
	viewCmd.Flags().StringVarP(&filterViewFlagsProvided.OutputFormat, "output-format", "o", "yaml", "(optional) format to display in [json|yaml]")
	viewCmd.Flags().BoolVarP(&filterViewFlagsProvided.Save, "save", "s", false, "(optional) save output as a JSON/YAML file")
}
