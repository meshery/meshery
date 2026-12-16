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

const designViewPageSize = 10000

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

		urlPath := getDesignViewUrlPath(design, isID, designViewFlagsProvided.All)

		apiResponse, err := api.Fetch[map[string]interface{}](urlPath)
		if err != nil {
			return err
		}

		var designData interface{}

		if isID { // Only one design will be returned when searching by ID
			designData = *apiResponse
		}

		if designViewFlagsProvided.All {
			designs, err := collectDesignViewPages(urlPath, *apiResponse)
			if err != nil {
				return err
			}
			designData = map[string]any{"patterns": designs}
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

// collectDesignViewPages keeps provider-specific fields intact for JSON and YAML.
// Collect the full list before writing anything to stdout.
func collectDesignViewPages(path string, first map[string]any) ([]any, error) {
	var total, initialTotal int64
	designs := make([]any, 0)
	positions := make(map[string]int)
	page := first
	for n := 1; ; n++ {
		reported, ok := utils.ParseTotalCount(page)
		if !ok || reported < 0 {
			return nil, ErrDesignInvalidApiResponse("'totalCount' field is missing or invalid")
		}
		if n == 1 {
			initialTotal = reported
		}
		total = max(total, reported)
		rows, ok := page["patterns"].([]any)
		if !ok && (page["patterns"] != nil || total != 0) {
			return nil, ErrDesignInvalidApiResponse("'patterns' field is not of expected type")
		}
		before := len(designs)
		for _, row := range rows {
			pattern, _ := row.(map[string]any)
			id, _ := pattern["id"].(string)
			if id == "" {
				return nil, ErrDesignInvalidApiResponse("invalid design in 'patterns'")
			}
			if i, seen := positions[id]; seen {
				designs[i] = row
				continue
			}
			positions[id] = len(designs)
			designs = append(designs, row)
		}
		collected := int64(len(designs))
		if collected == total {
			return designs, nil
		}
		// Bound the scan even if new designs keep arriving between requests.
		if len(designs) == before || collected > total || int64(n) > initialTotal {
			return nil, ErrDesignInvalidApiResponse(fmt.Sprintf("incomplete design list: received %d designs, but the server reported %d", collected, total))
		}
		next, err := api.Fetch[map[string]any](fmt.Sprintf("%s&page=%d", path, n))
		if err != nil {
			return nil, err
		}
		page = *next
	}
}

func getDesignViewUrlPath(design string, isID bool, viewAll bool) string {
	baseApiPath := "api/pattern"
	if isID {
		return fmt.Sprintf("%s/%s", baseApiPath, url.PathEscape(design))
	}

	queryParams := url.Values{}
	queryParams.Add("populate", "pattern_file")

	if viewAll {
		queryParams.Add("pagesize", fmt.Sprint(designViewPageSize))
	}

	if !viewAll {
		queryParams.Add("search", design)
	}

	return fmt.Sprintf("%s?%s", baseApiPath, queryParams.Encode())
}

func init() {
	viewCmd.Flags().BoolVarP(&designViewFlagsProvided.All, "all", "a", false, "(optional) view all designs available")
	viewCmd.Flags().StringVarP(&designViewFlagsProvided.OutputFormat, "output-format", "o", "yaml", "(optional) format to display in [json|yaml]")
}
