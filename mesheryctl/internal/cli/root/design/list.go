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

package design

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/spf13/cobra"
)

const listUsageMsg = "Usage: mesheryctl design list\nRun 'mesheryctl design list --help' to see detailed help message"

type designListFlags struct {
	Page         int    `json:"page" validate:"gte=1"`
	PageSize     int    `json:"pagesize" validate:"gte=1"`
	OutputFormat string `json:"outputFormat"`
}

var (
	verbose              bool
	designListFlagsInput designListFlags
	provider             string
)

var linkDocPatternList = map[string]string{
	"link":    "![pattern-list-usage](../../../images/patternList.png)",
	"caption": "Usage of mesheryctl design list",
}

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "List designs",
	Long: `Display list of all available designs.
Find more information at: https://docs.meshery.io/reference/mesheryctl/design/list
`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", listUsageMsg))
		}
		return nil
	},
	Example: `
// Display a list of all available designs
mesheryctl design list

// Display a list of all available designs with verbose output
mesheryctl design list --verbose

// Display a list of all available designs with specified page number (10 designs per page by default)
mesheryctl design list --page [page-number]

// Display a list of all available designs with custom page size (10 designs per page by default)
mesheryctl design list --pagesize [page-size]

// Display only the count of all available designs
mesheryctl design list --count

// Display designs as JSON for use in scripts
mesheryctl design list --output-format json
	`,
	Annotations: linkDocPatternList,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		if err := mesheryctlflags.ValidateCmdFlags(cmd, &designListFlagsInput); err != nil {
			return err
		}

		// Validate the format before the count shortcut so that an invalid
		// value such as "--count --output-format xml" still fails early
		// instead of silently falling back to the count. Table output is
		// handled separately and is not a ValidateOutputFormat value.
		outputFormat := strings.ToLower(designListFlagsInput.OutputFormat)
		if outputFormat != "table" {
			if err := display.ValidateOutputFormat(outputFormat); err != nil {
				return utils.ErrFlagsInvalid(fmt.Errorf("invalid output format %q: choose table, json, or yaml", designListFlagsInput.OutputFormat))
			}
		}

		// token flag is not provided
		if utils.TokenFlag == "" {
			// retrieve token from default location
			tokenPath, err := utils.GetCurrentAuthToken()
			if err != nil {
				return err
			}
			utils.TokenFlag = tokenPath
		}

		tokenObj, err := utils.ReadToken(utils.TokenFlag)
		if err != nil {
			return err
		}
		provider = tokenObj["meshery-provider"]
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		header := func(provider string) []string {
			if utils.IsLocalProvider(provider) {
				return []string{"DESIGN ID", "NAME", "CREATED", "UPDATED"}
			}
			return []string{"DESIGN ID", "OWNER", "NAME", "CREATED", "UPDATED"}
		}(provider)

		designData := display.DisplayDataAsync{
			UrlPath:          "api/pattern",
			DataType:         "design",
			Header:           header,
			Page:             designListFlagsInput.Page,
			PageSize:         designListFlagsInput.PageSize,
			IsPage:           cmd.Flags().Changed("page"),
			DisplayCountOnly: cmd.Flags().Changed("count"),
		}

		// Count and table output keep the existing interactive pagination behavior.
		if cmd.Flags().Changed("count") || strings.EqualFold(designListFlagsInput.OutputFormat, "table") {
			return display.ListAsyncPagination(designData, processDesignData)
		}

		query := url.Values{}
		query.Set("page", fmt.Sprint(designListFlagsInput.Page-1))
		query.Set("pagesize", fmt.Sprint(designListFlagsInput.PageSize))

		// Use the API's JSON object directly so zero-valued fields such as page 0
		// remain present in structured output, as they are in the response.
		designResponse, err := api.Fetch[map[string]any](fmt.Sprintf("api/pattern?%s", query.Encode()))
		if err != nil {
			return err
		}
		if *designResponse == nil {
			err := utils.ErrInvalidAPIResponse(fmt.Errorf("expected a designs page object, got null (%s)", utils.ErrInvalidAPIResponseCode))
			utils.Log.Error(err)
			return err
		}

		outputFormatterFactory := display.OutputFormatterFactory[map[string]any]{}
		outputFormatter, err := outputFormatterFactory.New(strings.ToLower(designListFlagsInput.OutputFormat), *designResponse)
		if err != nil {
			return err
		}
		return outputFormatter.Display()
	},
}

func processDesignData(data *models.PatternsAPIResponse) ([][]string, int64) {
	if data == nil {
		return nil, 0
	}
	var displayData [][]string
	for _, v := range data.Patterns {
		designId := utils.FormatUUID(v.ID, "N/A")

		// Hide only a design-file suffix; other dots belong to the name.
		designName := utils.TrimKnownExtension(v.Name, ".yaml", ".yml", ".json")
		createdAt := formatTimeToString(v.CreatedAt, verbose)
		updatedAt := formatTimeToString(v.UpdatedAt, verbose)

		if !utils.IsLocalProvider(provider) {
			owner := utils.FormatUUID(v.UserID, "null")
			if !verbose {
				owner = utils.TruncateID(owner)
			}
			displayData = append(displayData, []string{designId, owner, designName, createdAt, updatedAt})
		} else {
			displayData = append(displayData, []string{designId, designName, createdAt, updatedAt})
		}
	}
	return displayData, int64(data.TotalCount)
}

func formatTimeToString(t *time.Time, isVerbose bool) string {
	if isVerbose {
		return utils.FormatTime(t, "01-02-2006 15:04:05", "N/A")
	}
	return utils.FormatTime(t, "01-02-2006", "N/A")
}

func init() {
	listCmd.Flags().BoolVarP(&verbose, "verbose", "v", false, "(optional) Display full length owner identifiers and detailed timestamps")
	listCmd.Flags().IntVarP(&designListFlagsInput.Page, "page", "p", 1, "(optional) List next set of designs with --page")
	listCmd.Flags().IntVarP(&designListFlagsInput.PageSize, "pagesize", "", 10, "(optional) Number of designs to be displayed per page")
	listCmd.Flags().BoolP("count", "c", false, "(optional) Display count only")
	listCmd.Flags().StringVarP(&designListFlagsInput.OutputFormat, "output-format", "o", "table", "(optional) format to display in [table|json|yaml]")
}
