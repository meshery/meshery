package relationships

import (
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jarcoal/httpmock"
	mesheryctlflags "github.com/meshery/meshery/mesheryctl/internal/cli/pkg/flags"
	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/require"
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
		{
			Name:          "Search with only blank filters",
			Args:          []string{"search", "--kind", "   ", "--model", " "},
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
			Name:             "Search registered relationships with a padded --model",
			Args:             []string{"search", "--model", " kubernetes "},
			URL:              "/api/registry/models/kubernetes/relationships",
			Fixture:          "search.relationship.api.response.matching.result.golden",
			ExpectedResponse: "search.relationship.output.matching.result.golden",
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
	}

	mesheryctlflags.InitValidators(RelationshipCmd)
	utils.InvokeMesheryctlTestListCommand(t, update, RelationshipCmd, tests, currDir, "relationships")
}

// TestSearch_TrimsPaddedQueryFilters checks that --kind, --type and --subtype,
// which are sent as query parameters rather than in the path, reach the server
// trimmed.
func TestSearch_TrimsPaddedQueryFilters(t *testing.T) {
	testContext := utils.InitTestEnvironment(t)
	_ = utils.SetupMeshkitLoggerTesting(t, false)
	defer utils.StopMockery(t)
	defer utils.ResetCommandFlags(RelationshipCmd, t)
	mesheryctlflags.InitValidators(RelationshipCmd)
	utils.TokenFlag = utils.GetToken(t)

	var query url.Values
	httpmock.RegisterResponder("GET", testContext.BaseURL+"/api/registry/relationships", func(req *http.Request) (*http.Response, error) {
		query = req.URL.Query()
		return httpmock.NewStringResponse(200, `{"page":0,"page_size":10,"total_count":0,"relationships":[]}`), nil
	})

	RelationshipCmd.SetArgs([]string{"search", "--kind", " edge ", "--type", " parent ", "--subtype", " alias "})
	require.NoError(t, RelationshipCmd.Execute())

	require.Equal(t, "edge", query.Get("kind"))
	require.Equal(t, "parent", query.Get("type"))
	require.Equal(t, "alias", query.Get("subType"))
}
