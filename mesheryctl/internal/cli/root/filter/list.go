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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type filterListFlags struct {
	Count    bool `json:"count" validate:"boolean"`
	Page     int  `json:"page" validate:"gte=1"`
	PageSize int  `json:"pagesize" validate:"gte=1"`
	Verbose  bool `json:"verbose" validate:"boolean"`
	Catalog  bool `json:"catalog" validate:"boolean"`
}

var filterListFlagsProvided filterListFlags

var listUsageMsg = "Usage: mesheryctl filter list [filter-name]\nRun 'mesheryctl filter list --help' to see detailed help message"

var listCmd = &cobra.Command{
	Use:   "list [filter-name]",
	Short: "List filters",
	Long: `Display list of all available filter files.
	With --catalog, list the filters published to the catalog instead.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/filter/list`,
	Example: `
// List all WASM filter files present
mesheryctl filter list

// Search for filter
mesheryctl filter list Test

// Search for filter with space
mesheryctl filter list 'Test Filter'

// List the filters published to the catalog
mesheryctl filter list --catalog
	`,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		return mesheryctlflags.ValidateCmdFlags(cmd, &filterListFlagsProvided)
	},
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", listUsageMsg))
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		if _, err := config.GetMesheryCtl(viper.GetViper()); err != nil {
			return err
		}
		previousToken := utils.TokenFlag
		defer func() { utils.TokenFlag = previousToken }()
		if utils.TokenFlag == "" {
			tokenPath, err := utils.GetCurrentAuthToken()
			if err != nil {
				return utils.ErrAttachAuthToken(err)
			}
			utils.TokenFlag = tokenPath
		}

		tokenObj, err := utils.ReadToken(utils.TokenFlag)
		if err != nil {
			if meshkiterrors.GetCode(err) == utils.ErrUnauthenticatedCode {
				return err
			}
			return utils.ErrReadToken(err)
		}
		isLocal := utils.IsLocalProvider(tokenObj["meshery-provider"])

		flags := filterListFlagsProvided
		opts := display.DisplayDataAsync{
			UrlPath:  filterListPath(flags.Catalog),
			DataType: "filter",
			Header:   filterHeader(isLocal),
			Page:     flags.Page,
			PageSize: flags.PageSize,
			IsPage:   cmd.Flags().Changed("page"),
		}
		if len(args) > 0 {
			opts.SearchTerm = args[0]
		}
		err = display.ListAsyncPagination(opts, func(response *models.FiltersAPIResponse) ([][]string, int64) {
			if flags.Count {
				return nil, int64(response.TotalCount)
			}
			if response.TotalCount == 0 {
				if len(args) > 0 {
					utils.Log.Info("No WASM Filter to display with name :", args[0])
				} else {
					utils.Log.Info("No WASM Filter to display")
				}
			}
			return processFilterData(response, flags.Verbose, isLocal)
		})
		if err == nil {
			return nil
		}
		switch meshkiterrors.GetCode(err) {
		case utils.ErrUnauthenticatedCode:
			return err
		case "", strings.Join(meshkiterrors.NoneString, ""):
			return utils.ErrHandlePagination(err)
		default:
			return ErrFetchFilter(err)
		}
	},
}

// fetchFilters needs only one page for "filter --count" because it includes the total.
func fetchFilters(baseURL string, catalog bool, searchString string, pageSize, pageNumber int) (*models.FiltersAPIResponse, error) {
	// Decode into a value, not a pointer: a response body of null leaves a value as
	// an empty page, but would leave a pointer nil for the callers to crash on.
	var response models.FiltersAPIResponse

	endpoint := baseURL + "/api/filter"
	if catalog {
		endpoint += "/catalog"
	}

	endpoint = fmt.Sprintf("%s?pagesize=%d&page=%d", endpoint, pageSize, pageNumber)
	if searchString != "" {
		endpoint = endpoint + "&search=" + url.QueryEscape(searchString)
	}

	req, err := utils.NewRequest("GET", endpoint, nil)
	if err != nil {
		if meshkiterrors.GetCode(err) == utils.ErrUnauthenticatedCode {
			return nil, err
		}
		return nil, utils.ErrCreatingRequest(err)
	}

	resp, err := utils.MakeRequest(req)
	if err != nil {
		return nil, utils.ErrRequestResponse(err)
	}

	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, errors.Wrap(err, utils.FilterListError("failed to read response body"))
	}

	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("Server returned with status code: " + fmt.Sprint(resp.StatusCode) + "\n" + "Response: " + string(body))
	}

	err = json.Unmarshal(body, &response)
	if err != nil {
		return nil, utils.ErrUnmarshal(err)
	}
	return &response, nil
}

func init() {
	listCmd.Flags().BoolVarP(&filterListFlagsProvided.Count, "count", "c", false, "(optional) Display count only")
	listCmd.Flags().IntVarP(&filterListFlagsProvided.Page, "page", "p", 1, "(optional) List next set of filters with --page (default = 1)")
	listCmd.Flags().IntVarP(&filterListFlagsProvided.PageSize, "pagesize", "s", 25, "(optional) Number of filters per page (default = 25)")
	listCmd.Flags().BoolVarP(&filterListFlagsProvided.Verbose, "verbose", "v", false, "Display full length user and filter file identifiers")
	listCmd.Flags().BoolVarP(&filterListFlagsProvided.Catalog, "catalog", "", false, "(optional) List the filters published to the catalog instead of your own")
}

// filterListPath returns the endpoint to list from: the catalog with --catalog,
// otherwise the user's own filters.
func filterListPath(catalog bool) string {
	if catalog {
		return "api/filter/catalog"
	}
	return "api/filter"
}

func filterHeader(isLocal bool) []string {
	if isLocal {
		return []string{"FILTER ID", "NAME", "CREATED", "UPDATED"}
	}
	return []string{"FILTER ID", "OWNER", "NAME", "CREATED", "UPDATED"}
}

func processFilterData(response *models.FiltersAPIResponse, isVerbose, isLocal bool) ([][]string, int64) {
	if response == nil {
		return nil, 0
	}

	var data [][]string
	for _, v := range response.Filters {
		filterID := utils.FormatUUID(v.ID, "N/A")
		if !isVerbose {
			filterID = utils.TruncateID(filterID)
		}
		// Hide only a filter-file suffix; other dots belong to the name.
		filterName := utils.TrimKnownExtension(v.Name, ".wasm", ".yaml", ".yml", ".json")
		createdAt := formatFilterTime(v.CreatedAt, isVerbose)
		updatedAt := formatFilterTime(v.UpdatedAt, isVerbose)

		if isLocal {
			data = append(data, []string{filterID, filterName, createdAt, updatedAt})
			continue
		}

		owner := "null"
		if v.Owner != nil {
			owner = *v.Owner
			if !isVerbose {
				owner = utils.TruncateID(owner)
			}
		}
		data = append(data, []string{filterID, owner, filterName, createdAt, updatedAt})
	}

	return data, int64(response.TotalCount)
}

// formatFilterTime uses the same zero-padded layouts as design list, so a time
// such as 10:05:03 is not shown as 10:5:3.
func formatFilterTime(t *time.Time, isVerbose bool) string {
	layout := "01-02-2006"
	if isVerbose {
		layout = "01-02-2006 15:04:05"
	}
	return utils.FormatTime(t, layout, "N/A")
}
