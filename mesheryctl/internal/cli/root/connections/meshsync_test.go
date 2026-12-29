package connections

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func TestMeshsyncList(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	// Each URL carries its full query: the mock only answers the exact
	// request, so a filter that is dropped or misspelled fails the case.
	tests := []utils.MesheryListCommandTest{
		{
			Name:             "list the discovered resources",
			Args:             []string{"meshsync", "list"},
			URL:              "/api/system/meshsync/resources?clusterIds=%5B%22a1b2c3d4-0000-4000-8000-000000000001%22%5D&page=0&pagesize=10",
			Fixture:          "meshsync.list.api.response.golden",
			ExpectedResponse: "meshsync.list.output.golden",
		},
		{
			Name:             "filters are sent as repeated query parameters",
			Args:             []string{"meshsync", "list", "--kind", "Pod", "--kind", "Service", "--namespace", "default", "--model", "kubernetes"},
			URL:              "/api/system/meshsync/resources?clusterIds=%5B%22a1b2c3d4-0000-4000-8000-000000000001%22%5D&kind=Pod&kind=Service&model=kubernetes&namespace=default&page=0&pagesize=10",
			Fixture:          "meshsync.list.api.response.golden",
			ExpectedResponse: "meshsync.list.output.golden",
		},
		{
			Name:             "search and a page are sent",
			Args:             []string{"meshsync", "list", "--search", "nginx", "--page", "2", "--pagesize", "5"},
			URL:              "/api/system/meshsync/resources?clusterIds=%5B%22a1b2c3d4-0000-4000-8000-000000000001%22%5D&page=1&pagesize=5&search=nginx",
			Fixture:          "meshsync.list.api.response.golden",
			ExpectedResponse: "meshsync.list.page.output.golden",
		},
		{
			Name:             "filters are trimmed and empty ones skipped",
			Args:             []string{"meshsync", "list", "--kind", " Pod ", "--kind", " ", "--namespace", "default "},
			URL:              "/api/system/meshsync/resources?clusterIds=%5B%22a1b2c3d4-0000-4000-8000-000000000001%22%5D&kind=Pod&namespace=default&page=0&pagesize=10",
			Fixture:          "meshsync.list.api.response.golden",
			ExpectedResponse: "meshsync.list.output.golden",
		},
		{
			Name:             "an empty element of a comma-separated filter is skipped",
			Args:             []string{"meshsync", "list", "--kind", "Pod,,Service"},
			URL:              "/api/system/meshsync/resources?clusterIds=%5B%22a1b2c3d4-0000-4000-8000-000000000001%22%5D&kind=Pod&kind=Service&page=0&pagesize=10",
			Fixture:          "meshsync.list.api.response.golden",
			ExpectedResponse: "meshsync.list.output.golden",
		},
		{
			Name:             "count only",
			Args:             []string{"meshsync", "list", "--count"},
			URL:              "/api/system/meshsync/resources?clusterIds=%5B%22a1b2c3d4-0000-4000-8000-000000000001%22%5D&page=0&pagesize=10",
			Fixture:          "meshsync.list.api.response.golden",
			ExpectedResponse: "meshsync.list.count.output.golden",
		},
		{
			Name:          "a page below 1 is rejected",
			Args:          []string{"meshsync", "list", "--page", "0"},
			Fixture:       "meshsync.list.api.response.golden",
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --page '0'")),
		},
		{
			Name:          "arguments are rejected",
			Args:          []string{"meshsync", "list", "extra"},
			Fixture:       "meshsync.list.api.response.golden",
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("too many arguments specified\n\nUsage: mesheryctl connection meshsync list [flags]\nRun 'mesheryctl connection meshsync list --help' to see detailed help message")),
		},
		{
			Name:          "an unknown subcommand is an error",
			Args:          []string{"meshsync", "show"},
			Fixture:       "meshsync.list.api.response.golden",
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("'show' is an invalid subcommand. Use 'mesheryctl connection meshsync --help' to display usage guide")),
		},
	}

	mesheryctlflags.InitValidators(ConnectionsCmd)
	clearFilters := func() {
		meshsyncListFlagsProvided.Kind = nil
		meshsyncListFlagsProvided.Namespace = nil
		meshsyncListFlagsProvided.Model = nil
		meshsyncListFlagsProvided.Search = ""
	}
	t.Cleanup(clearFilters)
	for _, tt := range tests {
		// Slice flags append on a reused command, so clear them per case.
		clearFilters()
		// The connections with no server ID or the all-zero one are left out;
		// the cluster registered twice is asked for once.
		httpmock.RegisterResponder("GET", utils.MesheryEndpoint+"/"+connectionApiPath+"?kind=kubernetes&pagesize=all", httpmock.NewStringResponder(200,
			`{"connections":[{"name":"kind","metadata":{"kubernetesServerId":"a1b2c3d4-0000-4000-8000-000000000001"}},{"name":"new","metadata":{}},{"name":"unreachable","metadata":{"kubernetesServerId":"00000000-0000-0000-0000-000000000000"}},{"name":"kind-again","metadata":{"kubernetesServerId":"a1b2c3d4-0000-4000-8000-000000000001"}}]}`))
		utils.InvokeMesheryctlTestListCommand(t, update, ConnectionsCmd, []utils.MesheryListCommandTest{tt}, currDir, "connection")
	}
}

// With no Kubernetes connection that has a server ID, the command says so
// instead of asking the server for no cluster and showing an empty table.
func TestMeshsyncListWithoutClusters(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	mesheryctlflags.InitValidators(ConnectionsCmd)
	httpmock.RegisterResponder("GET", utils.MesheryEndpoint+"/"+connectionApiPath+"?kind=kubernetes&pagesize=all", httpmock.NewStringResponder(200,
		`{"connections":[{"name":"new","metadata":{}},{"name":"unreachable","metadata":{"kubernetesServerId":"00000000-0000-0000-0000-000000000000"}}]}`))
	utils.InvokeMesheryctlTestListCommand(t, update, ConnectionsCmd, []utils.MesheryListCommandTest{{
		Name:             "no cluster registered yet",
		Args:             []string{"meshsync", "list"},
		URL:              "/api/system/meshsync/resources?clusterIds=%5B%5D&page=0&pagesize=10",
		Fixture:          "meshsync.list.api.response.golden",
		ExpectedResponse: "meshsync.list.noclusters.output.golden",
	}}, currDir, "connection")
}
