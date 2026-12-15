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

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/viewoutput"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/schemas/models/core"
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
		if len(filter) == 0 {
			urlString = "api/filter?pagesize=10000"
		} else if isID {
			// if filter is a valid uuid, then directly fetch the filter
			urlString = "api/filter/" + filter
		} else {
			// else search filter by name
			urlString = "api/filter?pagesize=10000&search=" + url.QueryEscape(filter)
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
			var page *models.MesheryFilterPage
			if filterViewFlagsProvided.ViewAllFlag {
				page, err = api.Fetch[models.MesheryFilterPage](urlString)
			} else {
				page, err = fetchFilterSearch(filter)
			}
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

type filterSearchPage struct {
	models.MesheryFilterPage
	PageSize         *uint64 `json:"pageSize"`
	LegacyPageSize   uint64  `json:"page_size"`
	TotalCount       *int    `json:"totalCount"`
	LegacyTotalCount *int    `json:"total_count"`
}

// fetchFilterSearch counts distinct, nonzero IDs across overlapping pages.
// A lower total on a later page must not hide a stalled search, so selection
// requires as many IDs as the highest total the provider reported.
func fetchFilterSearch(name string) (*models.MesheryFilterPage, error) {
	const requestedPageSize = 10000
	const maxPages = 50 // Match utils.GetID if the provider keeps increasing the total.
	result := &models.MesheryFilterPage{}
	seen := make(map[core.Uuid]struct{})
	var pageSize uint64
	for pageNum := uint64(0); pageNum < maxPages; pageNum++ {
		query := fmt.Sprintf("api/filter?pagesize=%d&search=%s&page=%d", requestedPageSize, url.QueryEscape(name), pageNum)
		response, err := api.Fetch[*filterSearchPage](query)
		if err != nil {
			return nil, err
		}
		page := *response
		if page == nil {
			if pageNum == 0 {
				return result, nil
			}
			return nil, incompleteFilterSearch(pageNum, "empty response")
		}
		size := page.LegacyPageSize
		if page.PageSize != nil {
			size = *page.PageSize
		}
		if pageNum == 0 {
			pageSize = size
		} else if size != pageSize {
			return nil, incompleteFilterSearch(pageNum, "page size changed")
		}
		total := page.TotalCount
		if total == nil {
			total = page.LegacyTotalCount
		}
		if total == nil {
			return nil, incompleteFilterSearch(pageNum, "missing total count")
		}
		if *total < 0 {
			return nil, incompleteFilterSearch(pageNum, "negative total count")
		}
		result.TotalCount = max(result.TotalCount, *total)
		before := len(seen)
		for _, filter := range page.Filters {
			if filter == nil || filter.ID == nil || filter.ID.IsNil() {
				continue
			}
			id := *filter.ID
			if _, exists := seen[id]; exists {
				continue
			}
			seen[id] = struct{}{}
			result.Filters = append(result.Filters, filter)
		}
		found := len(seen)
		if found == result.TotalCount {
			return result, nil
		}
		if pageSize == 0 || found > result.TotalCount || found == before {
			return nil, incompleteFilterSearch(pageNum, fmt.Sprintf("unique filter count %d differs from advertised total %d", found, result.TotalCount))
		}
	}
	return nil, incompleteFilterSearch(maxPages-1, fmt.Sprintf("reached the %d-page limit with %d of %d unique filters", maxPages, len(seen), result.TotalCount))
}

func incompleteFilterSearch(page uint64, reason string) error {
	return display.ErrPagination(fmt.Errorf("incomplete filter search results: %s", reason), int(page))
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
