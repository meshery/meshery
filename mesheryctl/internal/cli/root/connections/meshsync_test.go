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

package connections

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"

	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshsync/pkg/model"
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
			URL:              "/api/system/meshsync/resources?page=0&pagesize=10",
			Fixture:          "meshsync.list.api.response.golden",
			ExpectedResponse: "meshsync.list.output.golden",
		},
		{
			Name:             "filters are sent as repeated query parameters",
			Args:             []string{"meshsync", "list", "--kind", "Pod", "--kind", "Service", "--namespace", "default", "--model", "kubernetes"},
			URL:              "/api/system/meshsync/resources?kind=Pod&kind=Service&model=kubernetes&namespace=default&page=0&pagesize=10",
			Fixture:          "meshsync.list.api.response.golden",
			ExpectedResponse: "meshsync.list.output.golden",
		},
		{
			Name:             "search and a page are sent",
			Args:             []string{"meshsync", "list", "--search", "nginx", "--page", "2", "--pagesize", "5"},
			URL:              "/api/system/meshsync/resources?page=1&pagesize=5&search=nginx",
			Fixture:          "meshsync.list.api.response.golden",
			ExpectedResponse: "meshsync.list.page.output.golden",
		},
		{
			Name:             "count only",
			Args:             []string{"meshsync", "list", "--count"},
			URL:              "/api/system/meshsync/resources?page=0&pagesize=10",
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
		utils.InvokeMesheryctlTestListCommand(t, update, ConnectionsCmd, []utils.MesheryListCommandTest{tt}, currDir, "connection")
	}
}

func TestMeshsyncResourceRows(t *testing.T) {
	rows, total := meshsyncResourceRows(nil)
	if len(rows) != 0 || total != 0 {
		t.Fatalf("nil page: got %d rows, total %d", len(rows), total)
	}

	rows, total = meshsyncResourceRows(&models.MeshSyncResourcesAPIResponse{
		TotalCount: 7,
		Resources:  []model.KubernetesResource{{ID: "r1", Kind: "Node", APIVersion: "v1"}},
	})
	if total != 7 {
		t.Errorf("total = %d, want 7", total)
	}
	want := []string{"r1", "N/A", "N/A", "Node", "v1"}
	if fmt.Sprint(rows) != fmt.Sprint([][]string{want}) {
		t.Errorf("rows = %v, want %v", rows, [][]string{want})
	}
}
