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

package environments

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1beta1/environment"
	"github.com/pkg/errors"

	"github.com/spf13/cobra"
)

var listUsageMsg = "Usage: mesheryctl environment list --orgId [orgId]\nRun 'mesheryctl environment list --help' to see detailed help message"

type environmentListFlags struct {
	Count        bool   `json:"count" validate:"boolean"`
	OrgID        string `json:"orgId"`
	Page         int    `json:"page" validate:"gte=1"`
	PageSize     int    `json:"pagesize" validate:"gte=1"`
	OutputFormat string `json:"outputFormat"`
	Search       string `json:"search"`
}

var environmentListFlagsProvided environmentListFlags

var listEnvironmentCmd = &cobra.Command{
	Use:   "list",
	Short: "List registered environments",
	Long: `List detailed information about registered environments.

JSON and YAML output show one page at a time. An empty page is valid.
A top-level null or extra data after the page produces an error on stderr
and leaves stdout empty.

JSON and YAML preserve the exact value of numbers, including integers
beyond the 64-bit range.

Find more information at: https://docs.meshery.io/reference/mesheryctl/environment/list`,
	Example: `
// List all registered environments
mesheryctl environment list --orgId [orgId]

// List count of all registered environments
mesheryctl environment list --orgId [orgId] --count

// List all registered environments at a specific page
mesheryctl environment list --orgId [orgId] --page [page]

// List all registered environments with a specific page size
mesheryctl environment list --orgId [orgId] --pagesize [pagesize]

// List environments as JSON for use in scripts
mesheryctl environment list --orgId [orgId] --output-format json

// List only the environments whose name contains a text
mesheryctl environment list --orgId [orgId] --search [text]
`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", listUsageMsg))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		environmentListFlagsProvided.OrgID = strings.TrimSpace(environmentListFlagsProvided.OrgID)
		if environmentListFlagsProvided.OrgID == "" {
			errMsg := "[ orgId ] isn't specified\n\n" + listUsageMsg
			return utils.ErrInvalidArgument(errors.New(errMsg))
		}

		if !utils.IsUUID(environmentListFlagsProvided.OrgID) {
			return utils.ErrInvalidUUID(fmt.Errorf("invalid orgId: %s", environmentListFlagsProvided.OrgID))
		}

		if err := mesheryctlflags.ValidateCmdFlags(cmd, &environmentListFlagsProvided); err != nil {
			return err
		}
		// Validate the format before the count shortcut so that an invalid
		// value such as "--count --output-format xml" still fails early
		// instead of silently falling back to the count. Table output is
		// handled separately and is not a ValidateOutputFormat value.
		outputFormat := strings.ToLower(environmentListFlagsProvided.OutputFormat)
		if outputFormat != "table" {
			if err := display.ValidateOutputFormat(outputFormat); err != nil {
				return utils.ErrFlagsInvalid(fmt.Errorf("invalid output format %q: choose table, json, or yaml", environmentListFlagsProvided.OutputFormat))
			}
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {

		data := display.DisplayDataAsync{
			UrlPath:          fmt.Sprintf("%s?orgId=%s", environmentApiPath, environmentListFlagsProvided.OrgID),
			DataType:         "environments",
			Header:           []string{"ID", "Name", "Organization ID", "Description", "Created At", "Updated At"},
			Page:             environmentListFlagsProvided.Page,
			PageSize:         environmentListFlagsProvided.PageSize,
			DisplayCountOnly: environmentListFlagsProvided.Count,
			IsPage:           cmd.Flags().Changed("page"),
			SearchTerm:       strings.TrimSpace(environmentListFlagsProvided.Search),
		}

		// Count and table output keep the existing interactive pagination behavior.
		if environmentListFlagsProvided.Count || strings.EqualFold(environmentListFlagsProvided.OutputFormat, "table") {
			return display.ListAsyncPagination(data, processEnvironmentData)
		}

		query := url.Values{}
		query.Set("orgId", environmentListFlagsProvided.OrgID)
		query.Set("page", fmt.Sprint(environmentListFlagsProvided.Page-1))
		query.Set("pagesize", fmt.Sprint(environmentListFlagsProvided.PageSize))
		if data.SearchTerm != "" {
			query.Set("search", data.SearchTerm)
		}
		// Use the API's JSON object directly so zero-valued fields such as page 0
		// remain present in structured output. Numbers are decoded as
		// json.Number because float64 silently rounds integers beyond 2^53 such
		// as metadata build IDs.
		payload, err := api.FetchData(fmt.Sprintf("%s?%s", environmentApiPath, query.Encode()))
		if err != nil {
			return err
		}
		var environmentResponse map[string]any
		decoder := json.NewDecoder(bytes.NewReader(payload))
		decoder.UseNumber()
		if err := decoder.Decode(&environmentResponse); err != nil {
			return utils.ErrUnmarshal(err)
		}
		// A single Decode stops after the first JSON value, so reject anything
		// that follows it instead of silently printing a truncated response.
		if _, trailingErr := decoder.Token(); trailingErr != io.EOF {
			return utils.ErrUnmarshal(fmt.Errorf("unexpected data after the environments page object"))
		}
		if environmentResponse == nil {
			err := utils.ErrInvalidAPIResponse(fmt.Errorf("expected an environments page object, got null (%s)", utils.ErrInvalidAPIResponseCode))
			utils.Log.Error(err)
			return err
		}

		outputFormatterFactory := display.OutputFormatterFactory[map[string]any]{}
		outputFormatter, err := outputFormatterFactory.New(strings.ToLower(environmentListFlagsProvided.OutputFormat), environmentResponse)
		if err != nil {
			return err
		}
		return outputFormatter.Display()
	},
}

func processEnvironmentData(environmentResponse *environment.EnvironmentPage) ([][]string, int64) {
	if environmentResponse == nil {
		return [][]string{}, 0
	}

	rows := [][]string{}
	for _, environment := range environmentResponse.Environments {
		description := "N/A"
		if strings.TrimSpace(environment.Description) != "" {
			description = environment.Description
		}
		row := []string{
			environment.ID.String(),
			environment.Name,
			environment.OrganizationID.String(),
			description,
			utils.FormatTime(&environment.CreatedAt, "2006-01-02 15:04:05", "N/A"),
			utils.FormatTime(&environment.UpdatedAt, "2006-01-02 15:04:05", "N/A"),
		}
		rows = append(rows, row)
	}
	return rows, int64(environmentResponse.TotalCount)
}

func init() {
	listEnvironmentCmd.Flags().BoolVarP(&environmentListFlagsProvided.Count, "count", "c", false, "(optional) Display count only")
	listEnvironmentCmd.Flags().StringVarP(&environmentListFlagsProvided.OrgID, "orgId", "", "", "Organization ID")
	listEnvironmentCmd.Flags().IntVarP(&environmentListFlagsProvided.Page, "page", "", 1, "(optional) Page number of paginated results")
	listEnvironmentCmd.Flags().IntVarP(&environmentListFlagsProvided.PageSize, "pagesize", "", 10, "(optional) Number of results per page")
	listEnvironmentCmd.Flags().StringVarP(&environmentListFlagsProvided.OutputFormat, "output-format", "o", "table", "(optional) format to display in [table|json|yaml]")
	listEnvironmentCmd.Flags().StringVarP(&environmentListFlagsProvided.Search, "search", "", "", "(optional) list only the environments whose name contains this text")
}
