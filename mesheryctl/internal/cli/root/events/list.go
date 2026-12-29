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

package events

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/api"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/models/events"
	"github.com/spf13/cobra"
)

const listUsageMsg = "Usage: mesheryctl event list\nRun 'mesheryctl event list --help' to see detailed help message"

// eventSeverities are the severities an event can have, most severe first.
var eventSeverities = []string{
	string(events.Emergency), string(events.Alert), string(events.Critical), string(events.Error),
	string(events.Warning), string(events.Informational), string(events.Debug), string(events.Success),
}

type cmdEventListFlags struct {
	Severity     []string `json:"severity"`
	Category     []string `json:"category"`
	Action       []string `json:"action"`
	Status       string   `json:"status" validate:"omitempty,oneof=read unread"`
	Search       string   `json:"search"`
	Count        bool     `json:"count" validate:"boolean"`
	Page         int      `json:"page" validate:"min=1"`
	PageSize     int      `json:"pagesize" validate:"min=1"`
	OutputFormat string   `json:"output-format" validate:"oneof=table json yaml"`
}

var eventListFlags cmdEventListFlags

var listEventCmd = &cobra.Command{
	Use:   "list",
	Short: "List events",
	Long: `List the events recorded by Meshery, newest first
Find more information at: https://docs.meshery.io/reference/mesheryctl/event/list`,
	Example: `
// List events
mesheryctl event list

// List only failures
mesheryctl event list --severity error,critical

// List the unread events about connections
mesheryctl event list --category connection --status unread

// List events that match a text
mesheryctl event list --search [text]

// List a specific page of events
mesheryctl event list --page 2 --pagesize 25

// Display the number of matching events
mesheryctl event list --severity error --count

// List events as JSON for use in scripts
mesheryctl event list --output-format json
`,
	Args: func(cmd *cobra.Command, args []string) error {
		if len(args) != 0 {
			return utils.ErrInvalidArgument(fmt.Errorf("too many arguments specified\n\n%s", listUsageMsg))
		}
		return nil
	},
	PreRunE: func(cmd *cobra.Command, args []string) error {
		eventListFlags.Status = strings.ToLower(strings.TrimSpace(eventListFlags.Status))
		eventListFlags.OutputFormat = strings.ToLower(strings.TrimSpace(eventListFlags.OutputFormat))
		if err := mesheryctlflags.ValidateCmdFlags(cmd, &eventListFlags); err != nil {
			return err
		}
		if err := validateEventFilters(cmd, &eventListFlags.Severity, &eventListFlags.Category, &eventListFlags.Action); err != nil {
			return err
		}
		return nil
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		query, err := eventListQuery(eventListFlags)
		if err != nil {
			return err
		}

		if eventListFlags.Count || eventListFlags.OutputFormat == "table" {
			return display.ListAsyncPagination(display.DisplayDataAsync{
				UrlPath:          fmt.Sprintf("%s?%s", eventsApiPath, query.Encode()),
				DataType:         "event",
				Header:           []string{"Created At", "Severity", "Status", "Category", "Action", "Description"},
				Page:             eventListFlags.Page,
				PageSize:         eventListFlags.PageSize,
				IsPage:           cmd.Flags().Changed("page"),
				DisplayCountOnly: eventListFlags.Count,
			}, eventRows)
		}

		query.Set("page", fmt.Sprint(eventListFlags.Page-1))
		query.Set("pagesize", fmt.Sprint(eventListFlags.PageSize))
		// Print the server's object as it is, metadata included: it holds the
		// cause and remediation of an error event.
		page, err := api.Fetch[map[string]any](fmt.Sprintf("%s?%s", eventsApiPath, query.Encode()))
		if err != nil {
			return err
		}
		if *page == nil {
			return utils.ErrInvalidAPIResponse(errors.New("expected an events page object, got null"))
		}
		factory := display.OutputFormatterFactory[map[string]any]{}
		formatter, err := factory.New(eventListFlags.OutputFormat, *page)
		if err != nil {
			return err
		}
		return formatter.Display()
	},
}

// validateEventFilters validates and normalizes severity, category and action
// filter flags shared by event list and event watch.
func validateEventFilters(cmd *cobra.Command, severity, category, action *[]string) error {
	// The server does not reject an unknown severity: it returns an empty
	// list, so a typo would look like there are no events.
	if cmd.Flags().Changed("severity") && len(*severity) == 0 {
		*severity = []string{""}
	}
	for i, s := range *severity {
		s = strings.ToLower(strings.TrimSpace(s))
		if !slices.Contains(eventSeverities, s) {
			return utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --severity '%s': valid values are %s", s, strings.Join(eventSeverities, " ")))
		}
		(*severity)[i] = s
	}
	// Category and action keep their case: the server matches them exactly
	// and stores the ones a client or an adapter reports as they are sent.
	for _, filter := range []struct {
		name   string
		values *[]string
	}{
		{name: "category", values: category},
		{name: "action", values: action},
	} {
		values := *filter.values
		if cmd.Flags().Changed(filter.name) && len(values) == 0 {
			values = []string{""}
		}
		for i, value := range values {
			values[i] = strings.TrimSpace(value)
			if values[i] == "" {
				return utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --%s '%s': must not be blank", filter.name, value))
			}
		}
		*filter.values = values
	}
	return nil
}

// eventListQuery returns the query for flags, without the page. The server
// reads severity, category and action as JSON arrays.
func eventListQuery(flags cmdEventListFlags) (url.Values, error) {
	query := url.Values{}
	query.Set("sort", "created_at")
	query.Set("order", "desc")
	for name, values := range map[string][]string{
		"severity": flags.Severity,
		"category": flags.Category,
		"action":   flags.Action,
	} {
		if len(values) == 0 {
			continue
		}
		encoded, err := json.Marshal(values)
		if err != nil {
			return nil, utils.ErrMarshal(err)
		}
		query.Set(name, string(encoded))
	}
	if flags.Status != "" {
		query.Set("status", flags.Status)
	}
	if flags.Search != "" {
		query.Set("search", flags.Search)
	}
	return query, nil
}

func eventRows(page *models.EventsResponse) ([][]string, int64) {
	rows := make([][]string, 0, len(page.Events))
	for _, event := range page.Events {
		if event == nil {
			continue
		}
		rows = append(rows, []string{
			utils.FormatTime(&event.CreatedAt, "2006-01-02 15:04:05", "N/A"),
			string(event.Severity),
			string(event.Status),
			event.Category,
			event.Action,
			// A description can span lines, which would break up the table.
			strings.Join(strings.Fields(event.Description), " "),
		})
	}
	return rows, page.TotalCount
}

func init() {
	flags := listEventCmd.Flags()
	flags.StringSliceVarP(&eventListFlags.Severity, "severity", "", nil, "(optional) Only events with these severities, comma-separated ["+strings.Join(eventSeverities, "|")+"]")
	flags.StringSliceVarP(&eventListFlags.Category, "category", "", nil, "(optional) Only events in these categories, comma-separated (for example connection)")
	flags.StringSliceVarP(&eventListFlags.Action, "action", "", nil, "(optional) Only events for these actions, comma-separated (for example deploy)")
	flags.StringVarP(&eventListFlags.Status, "status", "", "", "(optional) Only events with this status [read|unread]")
	flags.StringVarP(&eventListFlags.Search, "search", "", "", "(optional) Only events that match this text")
	flags.BoolVarP(&eventListFlags.Count, "count", "c", false, "(optional) Display count only")
	flags.IntVarP(&eventListFlags.Page, "page", "p", 1, "(optional) Page number of paginated results")
	flags.IntVarP(&eventListFlags.PageSize, "pagesize", "", 10, "(optional) Number of events per page")
	flags.StringVarP(&eventListFlags.OutputFormat, "output-format", "o", "table", "(optional) format to display in [table|json|yaml]")
}
