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

		urlString := ""
		if isID {
			// if filter is a valid uuid, then directly fetch the filter
			urlString = "api/filter/" + filter
		}

		var selectedFilter *models.MesheryFilter
		var filterPage *models.MesheryFilterPage
		if isID {
			// Fetch single filter
			filter, err := api.Fetch[models.MesheryFilter](urlString)
			if err != nil {
				return err
			}
			selectedFilter = filter
		} else {
			searchTerm := filter
			if filterViewFlagsProvided.ViewAllFlag {
				searchTerm = ""
			}
			page, err := fetchFilterPages(searchTerm, api.Fetch[models.MesheryFilterPage])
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

// fetchFilterPages collects every page of filters, optionally narrowed by
// searchTerm. It preserves first-seen order and removes repeated filter IDs
// from overlapping pages. Completion is judged against the highest total
// reported by any page so a falling total cannot make a partial result look
// complete.
//
// An empty search term is used by --all. In that mode every row must have a
// valid ID so it can be deduplicated safely; malformed rows fail the export.
func fetchFilterPages(searchTerm string, fetch func(string) (*models.MesheryFilterPage, error)) (*models.MesheryFilterPage, error) {
	const requestedPageSize = 10000
	strictFilterIDs := searchTerm == ""
	result := &models.MesheryFilterPage{}
	seenIDs := make(map[string]struct{})
	var pageSize uint64

	for pageNum := 0; ; pageNum++ {
		query := fmt.Sprintf("api/filter?pagesize=%d", requestedPageSize)
		if searchTerm != "" {
			query += "&search=" + url.QueryEscape(searchTerm)
		}
		query += fmt.Sprintf("&page=%d", pageNum)

		page, err := fetch(query)
		if err != nil {
			return nil, err
		}
		if page == nil {
			err := fmt.Errorf("empty filter response")
			if strictFilterIDs {
				return nil, display.ErrPagination(err, pageNum)
			}
			return nil, err
		}

		if pageNum == 0 {
			pageSize = page.PageSize
			result.Page = page.Page
			result.PageSize = page.PageSize
			result.Filters = make([]*models.MesheryFilter, 0, len(page.Filters))
		} else if page.PageSize != pageSize {
			err := fmt.Errorf("filter page size changed")
			if strictFilterIDs {
				return nil, display.ErrPagination(err, pageNum)
			}
			return nil, err
		}

		if page.TotalCount > result.TotalCount {
			result.TotalCount = page.TotalCount
		}

		addedOnPage := 0
		for _, filter := range page.Filters {
			if filter == nil {
				if strictFilterIDs {
					return nil, display.ErrPagination(
						fmt.Errorf("invalid filter response: received a filter without an ID"),
						pageNum,
					)
				}
				continue
			}

			if filter.ID == nil {
				if strictFilterIDs {
					return nil, display.ErrPagination(
						fmt.Errorf("invalid filter response: received a filter without an ID"),
						pageNum,
					)
				}
			} else {
				id := filter.ID.String()
				if strictFilterIDs && filter.ID.IsNil() {
					return nil, display.ErrPagination(
						fmt.Errorf("invalid filter response: received a filter without an ID"),
						pageNum,
					)
				}
				if id != "" && id != "00000000-0000-0000-0000-000000000000" {
					if _, exists := seenIDs[id]; exists {
						continue
					}
					seenIDs[id] = struct{}{}
				}
			}

			result.Filters = append(result.Filters, filter)
			addedOnPage++
		}

		if len(result.Filters) >= result.TotalCount {
			return result, nil
		}
		if pageSize == 0 || len(page.Filters) == 0 || addedOnPage == 0 {
			if strictFilterIDs {
				return nil, display.ErrPagination(
					fmt.Errorf("incomplete filter export: received %d of %d filters", len(result.Filters), result.TotalCount),
					pageNum,
				)
			}
			return nil, fmt.Errorf("incomplete filter search results")
		}
	}
}

// fetchFilterSearch retains the search helper used by existing command tests.
func fetchFilterSearch(name string, fetch func(string) (*models.MesheryFilterPage, error)) (*models.MesheryFilterPage, error) {
	return fetchFilterPages(name, fetch)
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
