package connections

import (
	"fmt"
	"path/filepath"
	"runtime"
	"testing"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/schemas/models/v1beta3/connection"
	"github.com/stretchr/testify/require"
)

func TestConnectionListCmd(t *testing.T) {
	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	// test scenarios for fetching data
	tests := []utils.MesheryListCommandTest{
		{
			Name:             "given all requirements met when running mesheryctl connection list then a list of available connections are displayed",
			Args:             []string{"list"},
			URL:              "/api/integrations/connections",
			Fixture:          "list.connection.api.response.golden",
			ExpectedResponse: "list.connection.output.golden",
			ExpectError:      false,
			IsOutputGolden:   true,
		},
		{
			Name:             "given a --count flag provided when running mesheryctl connection list --count then the total count of connections is displayed",
			Args:             []string{"list", "--count"},
			URL:              "/api/integrations/connections",
			Fixture:          "list.connection.api.response.golden",
			ExpectedResponse: "list.count.connection.output.golden",
			ExpectError:      false,
			IsOutputGolden:   true,
		},
		{
			Name:             "given a --kind flag provided when running mesheryctl connection list --kind valid-kind then the list of connections with specified kind is displayed",
			Args:             []string{"list", "--kind", "kubernetes"},
			URL:              "/api/integrations/connections",
			Fixture:          "list.connection.kind.api.response.golden",
			ExpectedResponse: "list.kind.connection.output.golden",
			ExpectError:      false,
			IsOutputGolden:   true,
		},
		{
			Name:             "given a --status flag provided when running mesheryctl connection list --status valid-status then the list of connections with specified status is displayed",
			Args:             []string{"list", "--status", "connected"},
			URL:              "/api/integrations/connections",
			Fixture:          "list.connection.status.api.response.golden",
			ExpectedResponse: "list.status.connection.output.golden",
			ExpectError:      false,
			IsOutputGolden:   true,
		},
		{
			Name:             "given a --page flag provided when running mesheryctl connection list --page page-number then the list of connections with specified page is displayed",
			Args:             []string{"list", "--page", "1"},
			URL:              "/api/integrations/connections",
			Fixture:          "list.connection.page.api.response.golden",
			ExpectedResponse: "list.page.connection.output.golden",
			ExpectError:      false,
			IsOutputGolden:   true,
		},
		{
			Name:             "given a --pagesize flag provided when running mesheryctl connection list --pagesize page-size-number then the list of connections with specified pagesize is displayed",
			Args:             []string{"list", "--pagesize", "3"},
			URL:              "/api/integrations/connections",
			Fixture:          "list.connection.pagesize.api.response.golden",
			ExpectedResponse: "list.pagesize.connection.output.golden",
			ExpectError:      false,
			IsOutputGolden:   true,
		},
		{
			Name:             "given a --status flag and --kind flag provided when running mesheryctl connection list --kind valid-kind --status valid-status then the list of connections with specified kind and status is displayed",
			Args:             []string{"list", "--status", "connected", "--kind", "kubernetes"},
			URL:              "/api/integrations/connections",
			Fixture:          "list.connection.status.kind.api.response.golden",
			ExpectedResponse: "list.status.kind.connection.output.golden",
			ExpectError:      false,
			IsOutputGolden:   true,
		},
		{
			Name:             "given a --kind flag and --count flag provided when running mesheryctl connection list --kind valid-kind --count then the total count of connections with specified kind is displayed",
			Args:             []string{"list", "--kind", "meshery", "--count"},
			URL:              "/api/integrations/connections",
			Fixture:          "list.connection.kind.count.api.response.golden",
			ExpectedResponse: "list.kind.count.connection.output.golden",
			ExpectError:      false,
			IsOutputGolden:   true,
		},
		{
			Name:             "given --page 0 when running mesheryctl connection list then an invalid flag error is returned",
			Args:             []string{"list", "--page", "0"},
			ExpectedResponse: "",
			Fixture:          "list.connection.api.response.golden",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --page '0'")),
		},
		{
			Name:             "given a negative --page when running mesheryctl connection list then an invalid flag error is returned",
			Args:             []string{"list", "--page", "-1"},
			ExpectedResponse: "",
			Fixture:          "list.connection.api.response.golden",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --page '-1'")),
		},
		{
			Name:             "given --pagesize 0 when running mesheryctl connection list then an invalid flag error is returned",
			Args:             []string{"list", "--pagesize", "0"},
			ExpectedResponse: "",
			Fixture:          "list.connection.api.response.golden",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --pagesize '0'")),
		},
		{
			Name:             "given a negative --pagesize when running mesheryctl connection list then an invalid flag error is returned",
			Args:             []string{"list", "--pagesize", "-1"},
			ExpectedResponse: "",
			Fixture:          "list.connection.api.response.golden",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --pagesize '-1'")),
		},
		{
			Name:             "given --pagesize above 100 when running mesheryctl connection list then an invalid flag error is returned",
			Args:             []string{"list", "--pagesize", "101"},
			ExpectedResponse: "",
			Fixture:          "list.connection.api.response.golden",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --pagesize '101'")),
		},
	}

	mesheryctlflags.InitValidators(ConnectionsCmd)
	utils.InvokeMesheryctlTestListCommand(t, update, ConnectionsCmd, tests, currDir, "connection")
}

func TestConnectionListOutputFormats(t *testing.T) {
	currDir := utils.CallerDir(t)
	mesheryctlflags.InitValidators(ConnectionsCmd)

	tests := []utils.MesheryListCommandTest{
		{
			Name:             "JSON output retains the empty first page and its totals",
			Args:             []string{"list", "--output-format", "json"},
			URL:              "/api/integrations/connections?page=0&pagesize=10",
			Fixture:          "list.connection.api.empty.response.golden",
			ExpectedResponse: "list.connection.json.golden",
		},
		{
			Name:             "YAML output fetches one requested page with all filters",
			Args:             []string{"list", "-o", "yaml", "--page", "2", "--pagesize", "1", "--kind", "kubernetes", "--kind", "meshery", "--status", "connected", "--status", "disconnected"},
			URL:              "/api/integrations/connections?kind=kubernetes&kind=meshery&page=1&pagesize=1&status=connected&status=disconnected",
			Fixture:          "list.connection.structured.page.api.response.golden",
			ExpectedResponse: "list.connection.yaml.golden",
		},
		{
			Name:             "--search is sent trimmed with the table request",
			Args:             []string{"list", "--search", " prod "},
			URL:              "/api/integrations/connections?page=0&pagesize=10&search=prod",
			Fixture:          "list.connection.api.response.golden",
			ExpectedResponse: "list.connection.output.golden",
		},
		{
			Name:             "--search is sent with the filters of a structured request",
			Args:             []string{"list", "-o", "yaml", "--page", "2", "--pagesize", "1", "--kind", "kubernetes", "--kind", "meshery", "--status", "connected", "--status", "disconnected", "--search", "prod"},
			URL:              "/api/integrations/connections?kind=kubernetes&kind=meshery&page=1&pagesize=1&search=prod&status=connected&status=disconnected",
			Fixture:          "list.connection.structured.page.api.response.golden",
			ExpectedResponse: "list.connection.yaml.golden",
		},
		{
			Name:             "a blank --search is not sent",
			Args:             []string{"list", "--search", "   "},
			URL:              "/api/integrations/connections?page=0&pagesize=10",
			Fixture:          "list.connection.api.response.golden",
			ExpectedResponse: "list.connection.output.golden",
		},
		{
			Name:             "--count counts only the connections matching --search",
			Args:             []string{"list", "--count", "--search", "prod"},
			URL:              "/api/integrations/connections?page=0&pagesize=10&search=prod",
			Fixture:          "list.connection.search.api.response.golden",
			ExpectedResponse: "list.count.connection.search.output.golden",
		},
		{
			Name:             "count takes precedence over structured output",
			Args:             []string{"list", "--count", "--output-format", "json"},
			URL:              "/api/integrations/connections?page=0&pagesize=10",
			Fixture:          "list.connection.api.response.golden",
			ExpectedResponse: "list.count.connection.output.golden",
		},
		{
			Name:          "count rejects an unsupported output format",
			Args:          []string{"list", "--count", "--output-format", "xml"},
			Fixture:       "list.connection.api.response.golden",
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(fmt.Errorf("invalid output format %q: choose table, json, or yaml", "xml")),
		},
		{
			Name:          "structured output rejects a null page",
			Args:          []string{"list", "--output-format", "json"},
			URL:           "/api/integrations/connections?page=0&pagesize=10",
			Fixture:       "list.connection.null.api.response.golden",
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidAPIResponse(fmt.Errorf("expected a connections page object, got null (%s)", utils.ErrInvalidAPIResponseCode)),
		},
	}

	clearFilters := func() {
		connectionListFlagsProvided.Kind = nil
		connectionListFlagsProvided.Status = nil
		connectionListFlagsProvided.Search = ""
	}
	t.Cleanup(clearFilters)
	for _, tt := range tests {
		// Give each case a fresh mock registry and clear slice flags, which the
		// shared flag reset appends to when called on a reused command.
		clearFilters()
		utils.InvokeMesheryctlTestListCommand(t, update, ConnectionsCmd, []utils.MesheryListCommandTest{tt}, currDir, "connection")
	}
}

func TestProcessConnectionDataNilPage(t *testing.T) {
	rows, total := processConnectionData(nil)
	require.NotNil(t, rows)
	require.Empty(t, rows)
	require.Zero(t, total)
}

func TestProcessConnectionDataSparsePage(t *testing.T) {
	page := &connection.ConnectionPage{
		TotalCount:  12,
		Connections: []*connection.Connection{nil, {Name: "first"}, nil, {Name: "second"}},
	}
	rows, total := processConnectionData(page)
	require.Equal(t, int64(12), total)
	require.Len(t, rows, 2)
	require.Equal(t, "first", rows[0][1])
	require.Equal(t, "second", rows[1][1])
}

func TestProcessConnectionDataAllNullEntries(t *testing.T) {
	rows, total := processConnectionData(&connection.ConnectionPage{
		TotalCount:  4,
		Connections: []*connection.Connection{nil, nil},
	})
	require.NotNil(t, rows)
	require.Empty(t, rows)
	require.Equal(t, int64(4), total)
}
