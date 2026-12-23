package relationships

import (
	"fmt"
	"net/http"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
)

func expectedSearchMissingFlagsError() error {
	return utils.ErrFlagsInvalid(fmt.Errorf(
		"at least one of [--kind, --subtype, --type, --model] is required\n\n" +
			"Usage: mesheryctl relationship search [--kind <kind>] [--type <type>] [--subtype <subtype>] [--model <model>]\n" +
			"Run 'mesheryctl relationship search --help'",
	))
}

func TestSearch_WithoutFlags(t *testing.T) {
	mesheryctlflags.InitValidators(RelationshipCmd)

	// setup current context
	utils.SetupContextEnv(t)

	// test scenarios for fetching data
	tests := []struct {
		Name          string
		Args          []string
		ExpectError   bool
		ExpectedError error
	}{
		{
			Name:          "Search with missing arguments",
			Args:          []string{"search"},
			ExpectError:   true,
			ExpectedError: expectedSearchMissingFlagsError(),
		},
	}

	// run tests
	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			mesheryctlflags.InitValidators(RelationshipCmd)
			RelationshipCmd.SetArgs(tt.Args)
			err := RelationshipCmd.Execute()

			if err != nil {
				if tt.ExpectError {
					utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
					return
				}
				t.Fatal(err)
			}

			if tt.ExpectError {
				t.Fatalf("expected an error but command succeeded")
			}
		})
		t.Log("Search experimental relationship test passed")
	}

	utils.StopMockery(t)
}

func TestSearch_WithFlags(t *testing.T) {
	mesheryctlflags.InitValidators(RelationshipCmd)

	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	// test scenarios for fetching data
	tests := []utils.MesheryListCommandTest{
		{
			Name:             "Search registered relationships matching result(s) found",
			Args:             []string{"search", "--model", "kubernetes"},
			URL:              "/api/registry/models/kubernetes/relationships",
			Fixture:          "search.relationship.api.response.matching.result.golden",
			ExpectedResponse: "search.relationship.output.matching.result.golden",
			ExpectError:      false,
			IsOutputGolden:   true,
		},
		{
			Name:             "Search registered relationships no matching result(s) found",
			Args:             []string{"search", "--model", "kubernetes"},
			URL:              "/api/registry/models/kubernetes/relationships",
			Fixture:          "search.relationship.api.response.no.matching.result.golden",
			ExpectedResponse: "search.relationship.output.no.matching.result.golden",
			ExpectError:      false,
			IsOutputGolden:   true,
		},
		{
			Name:             "Search registered relationships with --page 0",
			Args:             []string{"search", "--model", "kubernetes", "--page", "0"},
			Fixture:          "search.relationship.api.response.matching.result.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --page '0'")),
		},
		{
			Name:             "Search registered relationships with a negative --page",
			Args:             []string{"search", "--model", "kubernetes", "--page", "-1"},
			Fixture:          "search.relationship.api.response.matching.result.golden",
			ExpectedResponse: "",
			ExpectError:      true,
			IsOutputGolden:   false,
			ExpectedError:    utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --page '-1'")),
		},
		{
			Name:          "Search registered relationships with --pagesize 0",
			Args:          []string{"search", "--model", "kubernetes", "--pagesize", "0"},
			Fixture:       "search.relationship.api.response.matching.result.golden",
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --pagesize '0'")),
		},
		{
			Name:          "Search registered relationships with a negative --pagesize",
			Args:          []string{"search", "--model", "kubernetes", "--pagesize", "-1"},
			Fixture:       "search.relationship.api.response.matching.result.golden",
			ExpectError:   true,
			ExpectedError: utils.ErrFlagsInvalid(fmt.Errorf("Invalid value for --pagesize '-1'")),
		},
	}

	mesheryctlflags.InitValidators(RelationshipCmd)
	utils.InvokeMesheryctlTestListCommand(t, update, RelationshipCmd, tests, currDir, "relationships")
}

func TestSearchPageSizeRequest(t *testing.T) {
	for _, tt := range []struct {
		name         string
		args         []string
		wantPageSize string
	}{
		{name: "default", args: []string{"search", "--model", "kubernetes", "--page", "1"}, wantPageSize: "10"},
		{name: "custom", args: []string{"search", "--model", "kubernetes", "--page", "1", "--pagesize", "25"}, wantPageSize: "25"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testContext := utils.InitTestEnvironment(t)
			t.Cleanup(func() {
				utils.StopMockery(t)
				utils.ResetCommandFlags(RelationshipCmd, t)
			})
			mesheryctlflags.InitValidators(RelationshipCmd)
			utils.TokenFlag = utils.GetToken(t)
			_ = utils.SetupMeshkitLoggerTesting(t, false)

			var gotPageSize, gotPage string
			response := utils.NewGoldenFile(t, "search.relationship.api.response.matching.result.golden", "fixtures").Load()
			httpmock.RegisterResponder(http.MethodGet, testContext.BaseURL+"/api/registry/models/kubernetes/relationships", func(req *http.Request) (*http.Response, error) {
				gotPageSize = req.URL.Query().Get("pagesize")
				gotPage = req.URL.Query().Get("page")
				return httpmock.NewStringResponse(http.StatusOK, response), nil
			})

			RelationshipCmd.SetArgs(tt.args)
			if err := RelationshipCmd.Execute(); err != nil {
				t.Fatal(err)
			}
			// CLI page 1 maps to page 0 in the server's zero-based pagination API.
			if gotPageSize != tt.wantPageSize || gotPage != "0" {
				t.Fatalf("request used page=%q pagesize=%q; want page=0 pagesize=%s", gotPage, gotPageSize, tt.wantPageSize)
			}
		})
	}
}
