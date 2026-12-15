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

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

type designViewFlags struct {
	OutputFormat string
	All          bool
}

var designViewFlagsProvided designViewFlags

var linkDocPatternView = map[string]string{
	"link":    "![pattern-view-usage](../../../images/patternView.png)",
	"caption": "Usage of mesheryctl design view",
}

var designViewUsageMsg = `Usage: mesheryctl design view [design-name | ID] [flags]
Run 'mesheryctl design view --help' to see detailed help message`

var viewCmd = &cobra.Command{
	Use:   "view [design-name | ID]",
	Short: "Display design content",
	Long: `Display the content of a specific design based on name or id.
	For a single design, component and relationship counts go to stderr when available.
	Redirect stdout to save the original JSON or YAML output.
	Find more information at: https://docs.meshery.io/reference/mesheryctl/design/view`,
	Args: func(_ *cobra.Command, args []string) error {
		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s): %q\n\n%s", args[1:], designViewUsageMsg))
		}
		if len(args) > 0 && designViewFlagsProvided.All {
			return utils.ErrInvalidArgument(errors.New("--all flag cannot be used when [design-name|design-id] is specified"))
		}
		if (len(args) == 0 || strings.TrimSpace(args[0]) == "") && !designViewFlagsProvided.All {
			return ErrDesignNameOrIDNotSpecified()
		}
		return nil
	},
	Example: `
// view a design
mesheryctl design view [design-name | ID]
	`,
	Annotations: linkDocPatternView,
	RunE: func(cmd *cobra.Command, args []string) error {
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		design := ""
		isID := false

		if len(args) > 0 { // if design name or ID is provided
			design, isID, err = utils.ValidId(mctlCfg.GetBaseMesheryURL(), args[0], "pattern")
			if err != nil {
				return utils.ErrInvalidNameOrID(err)
			}
		}

		var designData interface{}
		var apiResponse *map[string]interface{}

		if designViewFlagsProvided.All { // all designs will be returned when --all flag is provided
			patterns, err := fetchAllDesigns()
			if err != nil {
				return err
			}
			designData = map[string]interface{}{"patterns": patterns}
		} else {
			urlPath := getDesignViewUrlPath(design, isID, designViewFlagsProvided.All)

			resp, err := api.Fetch[map[string]interface{}](urlPath)
			if err != nil {
				return err
			}
			apiResponse = resp

			if isID { // Only one design will be returned when searching by ID
				designData = *resp
			}
		}

		if !isID && !designViewFlagsProvided.All { // only the first match will be returned when searching by name
			patterns, ok := (*apiResponse)["patterns"]
			if !ok {
				return ErrDesignInvalidApiResponse("'patterns' field missing")
			}
			arr, ok := patterns.([]interface{})
			if !ok {
				return ErrDesignInvalidApiResponse("'patterns' field is not of expected type")
			}
			if len(arr) == 0 {
				return ErrDesignNotFound(design)
			}
			designData = arr[0]
		}

		outputFormatFactory := display.OutputFormatterFactory[interface{}]{}
		outputFormatter, err := outputFormatFactory.New(designViewFlagsProvided.OutputFormat, designData)
		if err != nil {
			return err
		}
		outputFormatter = outputFormatter.WithOutput(cmd.OutOrStdout())

		if err := outputFormatter.Display(); err != nil {
			return err
		}
		if !designViewFlagsProvided.All {
			design, _ := designData.(map[string]interface{})
			file, _ := design["patternFile"].(string)
			if summary := designSummary(file); summary != "" {
				cmd.PrintErrln(summary)
			}
		}
		return nil
	},
}

func getDesignViewUrlPath(design string, isID bool, viewAll bool) string {
	baseApiPath := "api/pattern"
	if isID {
		return fmt.Sprintf("%s/%s", baseApiPath, url.PathEscape(design))
	}

	queryParams := url.Values{}
	queryParams.Add("populate", "pattern_file")

	if viewAll {
		queryParams.Add("pagesize", "10000")
	}

	if !viewAll {
		queryParams.Add("search", design)
	}

	return fmt.Sprintf("%s?%s", baseApiPath, queryParams.Encode())
}

// fetchAllDesigns collects every design when --all is used. The server caps the
// page size, so a single request for a very large page can return only the first
// page of results; keep requesting pages until the reported totalCount is reached.
func fetchAllDesigns() ([]interface{}, error) {
	designs := []interface{}{}
	positions := map[string]int{}
	totalCount := 0
	for page := 0; ; page++ {
		urlPath := fmt.Sprintf("%s&page=%d", getDesignViewUrlPath("", false, true), page)
		apiResponse, err := api.Fetch[map[string]interface{}](urlPath)
		if err != nil {
			return nil, err
		}
		if apiResponse == nil {
			return nil, ErrDesignInvalidApiResponse("empty response")
		}
		patterns, ok := (*apiResponse)["patterns"]
		if !ok {
			return nil, ErrDesignInvalidApiResponse("'patterns' field missing")
		}
		arr, ok := patterns.([]interface{})
		if !ok {
			return nil, ErrDesignInvalidApiResponse("'patterns' field is not of expected type")
		}
		// Offset paging shifts when a design is updated mid-scan, so a page can
		// repeat a design already collected. Keep each design once and replace
		// the earlier copy with the fresher one.
		added := 0
		for _, pattern := range arr {
			if design, ok := pattern.(map[string]interface{}); ok {
				if id, ok := design["id"].(string); ok && id != "" {
					if pos, duplicate := positions[id]; duplicate {
						designs[pos] = pattern
						continue
					}
					positions[id] = len(designs)
				}
			}
			designs = append(designs, pattern)
			added++
		}
		// Keep the largest total the server reports: a later page can answer with
		// its own totalCount of 0, which must not make a short list look complete.
		if count, ok := (*apiResponse)["totalCount"].(float64); ok && int(count) > totalCount {
			totalCount = int(count)
		}
		if !fetchNextDesignPage(len(designs), totalCount, len(arr)) || (added == 0 && page >= totalCount) {
			break
		}
	}
	// A page can end the scan before totalCount is reached, for example when the
	// server reports three designs and then returns an empty page. Returning
	// that short list with exit code 0 is the silent truncation this command
	// exists to fix, so say so instead.
	if totalCount > 0 && len(designs) < totalCount {
		return nil, ErrDesignInvalidApiResponse(fmt.Sprintf("incomplete design list: received %d designs, but the server reported %d", len(designs), totalCount))
	}
	return designs, nil
}

// fetchNextDesignPage reports whether another page of designs should be requested.
func fetchNextDesignPage(collected, totalCount, pageLen int) bool {
	if pageLen == 0 || totalCount <= 0 {
		return false
	}
	return collected < totalCount
}

func init() {
	viewCmd.Flags().BoolVarP(&designViewFlagsProvided.All, "all", "a", false, "(optional) view all designs available")
	viewCmd.Flags().StringVarP(&designViewFlagsProvided.OutputFormat, "output-format", "o", "yaml", "(optional) format to display in [json|yaml]")
}
