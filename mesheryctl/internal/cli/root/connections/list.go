package connections

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1beta3/connection"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
)

type connectionListFlags struct {
	Count        bool     `json:"count" validate:"boolean"`
	Kind         []string `json:"kind"`
	Status       []string `json:"status"`
	PageSize     int      `json:"pagesize" validate:"gte=1,lte=100"`
	Page         int      `json:"page" validate:"gte=1"`
	OutputFormat string   `json:"outputFormat"`
	Search       string   `json:"search"`
}

var connectionListFlagsProvided connectionListFlags

var listConnectionsCmd = &cobra.Command{
	Use:   "list",
	Short: "List all the connections",
	Long: "List all available connections.\n" +
		"JSON and YAML output contain one page of results.\n" +
		"--count takes precedence over the selected format.\n" +
		"Find more information at: https://docs.meshery.io/reference/mesheryctl/connection/list",
	Example: `
// List all the connections
mesheryctl connection list

// List all the connections with page number
mesheryctl connection list --page [page-number]

// List all the connections matching a specific kind and status
mesheryctl connection list --kind [kind] --status [status]

// List all the connections matching a set of kinds and statuses
mesheryctl connection list --kind [kind] --kind [kind] --status [status] --status [status]

// List only the connections whose name contains a text
mesheryctl connection list --search [text]

// List all the connections matching a set of kinds using comma-separated values (whitespace is trimmed)
mesheryctl connection list --kind "kubernetes, prometheus"

// Display total count of all available connections
mesheryctl connection list --count

// List connections as JSON for use in scripts
mesheryctl connection list --output-format json

// Print a specific page of connections as YAML
mesheryctl connection list --output-format yaml --page 2 --pagesize 5
`,

	Args: func(_ *cobra.Command, args []string) error {
		const errMsg = "Usage: mesheryctl connection list \nRun 'mesheryctl connection list --help' to see detailed help message"
		if len(args) != 0 {
			return utils.ErrInvalidArgument(errors.New(errMsg))
		}
		return nil
	},

	PreRunE: func(cmd *cobra.Command, args []string) error {
		// A blank filter is no filter, and padding would be sent to the
		// server as part of the value.
		connectionListFlagsProvided.Kind = trimFilterValues(connectionListFlagsProvided.Kind)
		connectionListFlagsProvided.Status = trimFilterValues(connectionListFlagsProvided.Status)
		if err := mesheryctlflags.ValidateCmdFlags(cmd, &connectionListFlagsProvided); err != nil {
			return err
		}
		format := connectionListFlagsProvided.OutputFormat
		if !strings.EqualFold(format, "table") && display.ValidateOutputFormat(format) != nil {
			return utils.ErrFlagsInvalid(fmt.Errorf("invalid output format %q: choose table, json, or yaml", format))
		}
		return nil
	},

	RunE: func(cmd *cobra.Command, args []string) error {
		querySearch := url.Values{}

		// Filters are repeated query params (kind=a&kind=b, status=x&status=y),
		// the standard convention across the API — no JSON encoding.
		for _, kind := range connectionListFlagsProvided.Kind {
			querySearch.Add("kind", kind)
		}
		for _, status := range connectionListFlagsProvided.Status {
			querySearch.Add("status", status)
		}
		search := strings.TrimSpace(connectionListFlagsProvided.Search)
		if search != "" {
			querySearch.Set("search", search)
		}

		format := connectionListFlagsProvided.OutputFormat
		if !connectionListFlagsProvided.Count && !strings.EqualFold(format, "table") {
			querySearch.Set("page", fmt.Sprint(connectionListFlagsProvided.Page-1))
			querySearch.Set("pagesize", fmt.Sprint(connectionListFlagsProvided.PageSize))

			// Preserve the API page object, including zero values and extra fields.
			page, err := api.Fetch[map[string]json.RawMessage](connectionApiPath + "?" + querySearch.Encode())
			if err != nil {
				return err
			}
			if *page == nil {
				err := utils.ErrInvalidAPIResponse(fmt.Errorf("expected a connections page object, got null (%s)", utils.ErrInvalidAPIResponseCode))
				return err
			}

			factory := display.OutputFormatterFactory[map[string]json.RawMessage]{}
			formatter, err := factory.New(format, *page)
			if err != nil {
				return err
			}
			return formatter.WithOutput(cmd.OutOrStdout()).Display()
		}

		urlPath := connectionApiPath
		if len(querySearch) > 0 {
			urlPath += fmt.Sprintf("?%s", querySearch.Encode())
		}
		utils.Log.Debug("Final URL: ", urlPath)

		header := []string{"id", "Name", "Type", "Kind", "Status"}

		data := display.DisplayDataAsync{
			UrlPath:          urlPath,
			DataType:         "connection",
			Header:           header,
			Page:             connectionListFlagsProvided.Page,
			PageSize:         connectionListFlagsProvided.PageSize,
			IsPage:           cmd.Flags().Changed("page"),
			DisplayCountOnly: connectionListFlagsProvided.Count,
		}

		return display.ListAsyncPagination(data, processConnectionData)
	},
}

// trimFilterValues splits on commas, trims each part, and drops blank ones.
func trimFilterValues(values []string) []string {
	trimmed := make([]string, 0, len(values))
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			if part = strings.TrimSpace(part); part != "" {
				trimmed = append(trimmed, part)
			}
		}
	}
	return trimmed
}

func processConnectionData(connectionsResponse *connection.ConnectionPage) ([][]string, int64) {
	rows := [][]string{}
	for _, connection := range connectionsResponse.Connections {
		row := getConnectionDetail(connection)
		rows = append(rows, row)
	}
	return rows, int64(connectionsResponse.TotalCount)
}

func getConnectionDetail(connection *connection.Connection) []string {
	data := make([]string, 5)

	data[0] = connection.ID.String()

	data[1] = connection.Name
	if connection.Name == "" {
		data[1] = "N/A"
	}

	data[2] = connection.ConnectionType

	data[3] = connection.Kind

	data[4] = string(connection.Status)
	if string(connection.Status) == "" {
		data[4] = "N/A"
	}

	return data
}

func init() {
	listConnectionsCmd.Flags().BoolVarP(&connectionListFlagsProvided.Count, "count", "c", false, "Display the count of total available connections")
	listConnectionsCmd.Flags().StringSliceVarP(&connectionListFlagsProvided.Kind, "kind", "k", []string{}, "Filter connections by kind")
	listConnectionsCmd.Flags().IntVarP(&connectionListFlagsProvided.Page, "page", "p", 1, "Page number")
	listConnectionsCmd.Flags().IntVarP(&connectionListFlagsProvided.PageSize, "pagesize", "", 10, "Number of connections per page (max 100)")
	listConnectionsCmd.Flags().StringSliceVarP(&connectionListFlagsProvided.Status, "status", "s", []string{}, "Filter connections by status")
	listConnectionsCmd.Flags().StringVarP(&connectionListFlagsProvided.OutputFormat, "output-format", "o", "table", "Display format [table|json|yaml]")
	listConnectionsCmd.Flags().StringVarP(&connectionListFlagsProvided.Search, "search", "", "", "List only the connections whose name contains this text")
}
