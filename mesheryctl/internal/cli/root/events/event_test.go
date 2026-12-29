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
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	"github.com/meshery/meshery/mesheryctl/internal/cli/pkg/display"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var update = flag.Bool("update", false, "update golden files")

// eventsURL returns the path of a page of events with the given filters, given
// as name and value pairs.
func eventsURL(page, pageSize int, filters ...string) string {
	query := url.Values{}
	query.Set("sort", "created_at")
	query.Set("order", "desc")
	query.Set("page", fmt.Sprint(page))
	query.Set("pagesize", fmt.Sprint(pageSize))
	for i := 0; i < len(filters); i += 2 {
		query.Set(filters[i], filters[i+1])
	}
	return "/api/system/events?" + query.Encode()
}

// runListTests runs each case on its own: it starts without responders, so a
// request with another query fails, and without the previous case's filters.
func runListTests(t *testing.T, tests []utils.MesheryListCommandTest) {
	t.Helper()
	_, filename, _, ok := runtime.Caller(0)
	require.True(t, ok)
	mesheryctlflags.InitValidators(EventCmd)
	for _, tt := range tests {
		resetFilters()
		utils.InvokeMesheryctlTestListCommand(t, update, EventCmd, []utils.MesheryListCommandTest{tt}, filepath.Dir(filename), "event")
	}
	resetFilters()
}

// resetFilters clears the slice flags: resetting one to its default "[]" makes
// it hold that text.
func resetFilters() {
	eventListFlags.Severity, eventListFlags.Category, eventListFlags.Action = nil, nil, nil
}

func TestEventList(t *testing.T) {
	const response = "list.event.response.golden"
	runListTests(t, []utils.MesheryListCommandTest{
		{
			Name:             "newest events first",
			Args:             []string{"list"},
			URL:              eventsURL(0, 10),
			Fixture:          response,
			ExpectedResponse: "list.event.golden",
		},
		{
			Name: "every filter reaches the server",
			Args: []string{"list", "--severity", "error, Critical", "--category", "connection, Pattern", "--action", "update, create", "--status", " Unread", "--output-format", "Table ", "--search", "prod & dev"},
			URL: eventsURL(0, 10, "severity", `["error","critical"]`, "category", `["connection","Pattern"]`,
				"action", `["update","create"]`, "status", "unread", "search", "prod & dev"),
			Fixture:          response,
			ExpectedResponse: "list.event.golden",
		},
		{
			Name:             "a repeated filter flag adds values",
			Args:             []string{"list", "--severity", "error", "--severity", "alert"},
			URL:              eventsURL(0, 10, "severity", `["error","alert"]`),
			Fixture:          response,
			ExpectedResponse: "list.event.golden",
		},
		{
			Name:             "requested page",
			Args:             []string{"list", "--page", "2", "--pagesize", "25"},
			URL:              eventsURL(1, 25),
			Fixture:          response,
			ExpectedResponse: "list.event.page2.golden",
		},
		{
			Name:             "count only",
			Args:             []string{"list", "--count", "--output-format", "json"},
			URL:              eventsURL(0, 10),
			Fixture:          response,
			ExpectedResponse: "list.event.count.golden",
		},
		{
			Name:             "no events",
			Args:             []string{"list"},
			URL:              eventsURL(0, 10),
			Fixture:          "list.event.empty.response.golden",
			ExpectedResponse: "list.event.empty.golden",
		},
		{
			Name:             "JSON keeps the fields the table leaves out",
			Args:             []string{"list", "--output-format", "JSON", "--page", "3"},
			URL:              eventsURL(2, 10),
			Fixture:          response,
			ExpectedResponse: "list.event.json.golden",
		},
		{
			Name:             "YAML",
			Args:             []string{"list", "--output-format", "yaml", "--severity", "error"},
			URL:              eventsURL(0, 10, "severity", `["error"]`),
			Fixture:          response,
			ExpectedResponse: "list.event.yaml.golden",
		},
	})
}

func TestEventRejectsInvalidInput(t *testing.T) {
	const severities = "emergency alert critical error warning informational debug success"
	for name, tt := range map[string]struct {
		args []string
		want error
	}{
		"no subcommand":      {[]string{}, utils.ErrInvalidArgument(errors.New("no subcommand specified. Usage: mesheryctl event [subcommand]\nRun 'mesheryctl event --help' to see detailed help message"))},
		"unknown subcommand": {[]string{"stream"}, utils.ErrInvalidArgument(errors.New("'stream' is an invalid subcommand. Please provide required options from [list, watch]. Use 'mesheryctl event --help' to display usage guide"))},
		"extra argument":     {[]string{"list", "error"}, utils.ErrInvalidArgument(errors.New("too many arguments specified\n\n" + listUsageMsg))},
		"unknown severity":   {[]string{"list", "--severity", "error,eror"}, utils.ErrFlagsInvalid(errors.New("Invalid value for --severity 'eror': valid values are " + severities))},
		"trailing comma":     {[]string{"list", "--category", "connection,"}, utils.ErrFlagsInvalid(errors.New("Invalid value for --category '': must not be blank"))},
		"empty category":     {[]string{"list", "--category", ""}, utils.ErrFlagsInvalid(errors.New("Invalid value for --category '': must not be blank"))},
		"blank action":       {[]string{"list", "--action", " "}, utils.ErrFlagsInvalid(errors.New("Invalid value for --action ' ': must not be blank"))},
		"empty severity":     {[]string{"list", "--severity", ""}, utils.ErrFlagsInvalid(errors.New("Invalid value for --severity '': valid values are " + severities))},
		"unknown status":     {[]string{"list", "--status", "new"}, utils.ErrFlagsInvalid(errors.New("Invalid value for --status 'new': valid values are read unread"))},
		"page 0":             {[]string{"list", "--page", "0"}, utils.ErrFlagsInvalid(errors.New("Invalid value for --page '0'"))},
		"page size 0":        {[]string{"list", "--pagesize", "0"}, utils.ErrFlagsInvalid(errors.New("Invalid value for --pagesize '0'"))},
		"output format":      {[]string{"list", "--output-format", "xml"}, utils.ErrFlagsInvalid(errors.New("Invalid value for --output-format 'xml': valid values are table json yaml"))},
	} {
		t.Run(name, func(t *testing.T) {
			_ = utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			mesheryctlflags.InitValidators(EventCmd)
			resetFilters()
			defer resetFilters()
			defer utils.ResetCommandFlags(EventCmd, t)

			EventCmd.SetArgs(tt.args)
			err := EventCmd.Execute()
			require.Error(t, err)
			utils.AssertMeshkitErrorsEqual(t, err, tt.want)
			assert.Zero(t, httpmock.GetTotalCallCount(), "nothing is sent to the server")
		})
	}
}

func TestEventListServerFailure(t *testing.T) {
	for name, tt := range map[string]struct {
		format, body string
		status       int
		wantCode     string
	}{
		"failed table": {"table", "database is locked", http.StatusInternalServerError, display.ErrPaginationCode},
		"failed JSON":  {"json", "database is locked", http.StatusInternalServerError, utils.ErrMesheryServerInternalErrorCode},
		"null as JSON": {"json", "null", http.StatusOK, utils.ErrInvalidAPIResponseCode},
	} {
		t.Run(name, func(t *testing.T) {
			context := utils.InitTestEnvironment(t)
			defer utils.StopMockery(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)
			utils.TokenFlag = utils.GetToken(t)
			mesheryctlflags.InitValidators(EventCmd)
			resetFilters()
			defer resetFilters()
			defer utils.ResetCommandFlags(EventCmd, t)

			httpmock.RegisterResponder(http.MethodGet, context.BaseURL+eventsURL(0, 10), httpmock.NewStringResponder(tt.status, tt.body))
			EventCmd.SetArgs([]string{"list", "--output-format", tt.format})
			err := EventCmd.Execute()
			require.Error(t, err)
			assert.Equal(t, tt.wantCode, meshkiterrors.GetCode(err))
		})
	}
}
