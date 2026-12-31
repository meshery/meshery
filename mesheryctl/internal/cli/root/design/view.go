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
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/manifoldco/promptui"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	"github.com/meshery/meshery/mesheryctl/internal/cli/root/config"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const designViewPageSize = 10000

// designSearchPageSize is the page size the name search asks for. Without a
// total in the response it is also the end marker: a page holding fewer
// designs is the last one.
const designSearchPageSize = 10000

// designSearchMaxPages bounds fetchDesignSearch's pagination loop, matching
// the cap utils.GetID uses for the same risk: a total the returned designs
// never reach must not keep the loop requesting pages forever.
const designSearchMaxPages = 50

type designViewFlags struct {
	OutputFormat string
	All          bool
	ID           string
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
	Args: func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("id") {
			if len(args) != 0 || designViewFlagsProvided.All {
				return utils.ErrInvalidArgument(errors.New("--id cannot be combined with a positional argument or --all"))
			}
			id, err := uuid.FromString(designViewFlagsProvided.ID)
			if err != nil || id == uuid.Nil {
				return utils.ErrInvalidUUID(errors.New("--id requires a full, non-zero design UUID"))
			}
			return nil
		}
		if len(args) > 1 {
			return utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s): %q\n\n%s", args[1:], designViewUsageMsg))
		}
		if len(args) > 0 && designViewFlagsProvided.All {
			return utils.ErrInvalidArgument(errors.New("--all flag cannot be used when [design-name|design-id] is specified"))
		}
		if (len(args) == 0 || strings.TrimSpace(args[0]) == "") && !designViewFlagsProvided.All {
			return ErrDesignNameOrIDNotSpecified()
		}
		if len(args) > 0 {
			if id, err := uuid.FromString(args[0]); err == nil && id == uuid.Nil {
				return utils.ErrInvalidUUID(errors.New("design UUID cannot be all zeros"))
			}
		}
		return nil
	},
	Example: `
// view a design
mesheryctl design view [design-name | ID]

// fetch a design directly by UUID
mesheryctl design view --id 3817ec9a-1d83-4f6f-9154-0fd4408ba9f0
	`,
	Annotations: linkDocPatternView,
	PreRunE: func(cmd *cobra.Command, args []string) error {
		// Args has already validated the arguments. Reject the format before
		// any request, so a name shared by several designs does not prompt for
		// a design that cannot be displayed.
		if _, err := (&display.OutputFormatterFactory[interface{}]{}).New(designViewFlagsProvided.OutputFormat, nil); err != nil {
			return err
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		mctlCfg, err := config.GetMesheryCtl(viper.GetViper())
		if err != nil {
			return err
		}

		design := designViewFlagsProvided.ID
		if len(args) > 0 {
			design = args[0]
		}
		// Only names and prefixes need a list request to resolve the design.
		id, parseErr := uuid.FromString(design)
		isID := parseErr == nil
		if isID {
			design = id.String()
		} else if len(args) > 0 {
			design, isID, err = utils.ValidId(mctlCfg.GetBaseMesheryURL(), design, "pattern")
			if err != nil {
				return utils.ErrInvalidNameOrID(err)
			}
		}

		var designData interface{}

		if isID || designViewFlagsProvided.All {
			urlPath := getDesignViewUrlPath(design, isID, designViewFlagsProvided.All)

			apiResponse, err := api.Fetch[map[string]interface{}](urlPath)
			if err != nil {
				return err
			}

			if isID { // Only one design will be returned when searching by ID
				designData = *apiResponse
			} else {
				designs, err := collectDesignViewPages(urlPath, *apiResponse)
				if err != nil {
					return err
				}
				designData = map[string]any{"patterns": designs}
			}
		} else {
			patterns, err := fetchDesignSearch(design, api.Fetch[map[string]interface{}])
			if err != nil {
				return err
			}
			designData, err = selectDesignByName(patterns, design)
			if err != nil {
				return err
			}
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

// fetchDesignSearch collects every page of a name search. The server's search
// is a substring match and pages its results, so the design carrying the whole
// name can be on any page. Designs are kept as returned so that the output of
// design view is unchanged.
func fetchDesignSearch(name string, fetch func(string) (*map[string]interface{}, error)) ([]map[string]interface{}, error) {
	var designs []map[string]interface{}
	seen := map[string]bool{}
	for page := 0; page < designSearchMaxPages; page++ {
		queryParams := url.Values{}
		queryParams.Add("populate", "pattern_file")
		queryParams.Add("search", name)
		queryParams.Add("pagesize", strconv.Itoa(designSearchPageSize))
		queryParams.Add("page", strconv.Itoa(page))

		response, err := fetch("api/pattern?" + queryParams.Encode())
		if err != nil {
			return nil, err
		}
		if response == nil {
			return nil, ErrDesignInvalidApiResponse("empty response")
		}
		patterns, ok := (*response)["patterns"]
		if !ok {
			return nil, ErrDesignInvalidApiResponse("'patterns' field missing")
		}
		arr, ok := patterns.([]interface{})
		if !ok {
			return nil, ErrDesignInvalidApiResponse("'patterns' field is not of expected type")
		}

		added := 0
		for _, item := range arr {
			design, ok := item.(map[string]interface{})
			if !ok {
				return nil, ErrDesignInvalidApiResponse("design entry is not an object")
			}
			if id, _ := design["id"].(string); id != "" {
				if seen[id] {
					continue
				}
				seen[id] = true
			}
			designs = append(designs, design)
			added++
		}

		total, hasTotal, err := designSearchTotal(*response)
		if err != nil {
			return nil, err
		}
		if hasTotal {
			if len(designs) >= total {
				return designs, nil
			}
		} else if len(arr) < designSearchPageSize {
			// Without a total a short page is the only sign of the last one,
			// as in utils.GetID. Stopping after page 0 would miss a design on
			// page 1 when page 0 came back full.
			return designs, nil
		}
		// Each further page must add designs, or the loop would never end.
		if added == 0 {
			if hasTotal {
				return nil, ErrDesignInvalidApiResponse(fmt.Sprintf("search for %q returned %d of %d designs", name, len(designs), total))
			}
			return nil, ErrDesignInvalidApiResponse(fmt.Sprintf("search for %q repeated a full page of designs", name))
		}
	}
	return nil, ErrDesignInvalidApiResponse(fmt.Sprintf("search for %q did not complete within %d pages", name, designSearchMaxPages))
}

// designSearchTotal reads the number of designs matching a search, from the
// current "totalCount" field or the legacy "total_count" field. A total that
// is present but is not a count is an error: treating it as missing would
// stop after the first page and could miss the design with the name.
func designSearchTotal(response map[string]interface{}) (int, bool, error) {
	for _, key := range []string{"totalCount", "total_count"} {
		value, ok := response[key]
		if !ok || value == nil {
			continue
		}
		if total, ok := designSearchCount(value); ok {
			return total, true, nil
		}
		return 0, false, ErrDesignInvalidApiResponse(fmt.Sprintf("'%s' field is not a count: %v", key, value))
	}
	return 0, false, nil
}

// designSearchCount converts a decoded total to a count. The server sends a
// JSON number, which decodes to float64; the other types cover a provider
// whose client decodes differently. A negative total is rejected rather than
// returned, because the caller would read it as "every match is already in
// hand" and stop after the first page.
func designSearchCount(value interface{}) (int, bool) {
	switch n := value.(type) {
	case float64:
		// Bound by 1<<63 first, which float64 holds exactly, so the int64
		// conversion cannot overflow; an overflowing conversion yields an
		// implementation-defined result. Comparing against
		// float64(math.MaxInt) instead would reject the valid count
		// 2147483647 on a 32-bit build, where that conversion is exact.
		// mesheryctl ships linux/arm, so int is 32 bits there.
		if n != math.Trunc(n) || n < 0 || n >= 1<<63 {
			return 0, false
		}
		i := int64(n)
		return int(i), i == int64(int(i))
	case int:
		return n, n >= 0
	case int64:
		return int(n), n >= 0 && n == int64(int(n))
	case json.Number:
		i, err := n.Int64()
		if err != nil || i < 0 || i != int64(int(i)) {
			return 0, false
		}
		return int(i), true
	}
	return 0, false
}

// runDesignSelectPrompt draws the prompt on stderr: stdout carries the design,
// and `design view <name> -o json > design.json` must stay valid JSON.
var runDesignSelectPrompt = func(label string, items []string) (int, error) {
	prompt := promptui.Select{Label: label, Items: items, Stdout: os.Stderr}
	i, _, err := prompt.Run()
	if err != nil {
		return 0, utils.ErrPromptCancelled()
	}
	return i, nil
}

// selectDesignByName prefers case-sensitive whole-name matches, then falls
// back to case-insensitive whole-name matches. Designs whose name only
// contains name are ignored. Several designs with the name are offered for
// selection instead of picking one.
func selectDesignByName(designs []map[string]interface{}, name string) (map[string]interface{}, error) {
	var exact, folded []map[string]interface{}
	for _, design := range designs {
		designName, _ := design["name"].(string)
		if designName == name {
			exact = append(exact, design)
		} else if strings.EqualFold(designName, name) {
			folded = append(folded, design)
		}
	}
	matches := exact
	if len(matches) == 0 {
		matches = folded
	}
	switch len(matches) {
	case 0:
		return nil, ErrDesignNotFound(name)
	case 1:
		return matches[0], nil
	}
	items := make([]string, len(matches))
	for i, design := range matches {
		items[i] = fmt.Sprintf("Name: %v, ID: %v", design["name"], design["id"])
	}
	i, err := runDesignSelectPrompt("Select design", items)
	if err != nil {
		return nil, err
	}
	if i < 0 || i >= len(matches) {
		return nil, ErrDesignInvalidSelection(i, len(matches))
	}
	return matches[i], nil
}

func init() {
	viewCmd.Flags().StringVar(&designViewFlagsProvided.ID, "id", "", "Fetch a design directly by its full UUID without listing designs")
	viewCmd.Flags().BoolVarP(&designViewFlagsProvided.All, "all", "a", false, "(optional) view all designs available")
	viewCmd.Flags().StringVarP(&designViewFlagsProvided.OutputFormat, "output-format", "o", "yaml", "(optional) format to display in [json|yaml]")
}
