package filter

import (
	"errors"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/stretchr/testify/assert"
)

func TestDeleteCmd(t *testing.T) {
	// create a test helper
	testContext := utils.NewTestHelper(t)

	// get current directory
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("Not able to get current working directory")
	}
	currDir := filepath.Dir(filename)

	testcase := []utils.MesheryMultiURLCommamdTest{
		{
			Name: "Delete Kuma-Test",
			Args: []string{"delete", "c0c6035a-b1b9-412d-aab2-4ed1f1d51f84"},
			URLs: []utils.MockURL{
				{
					Method:       "DELETE",
					URL:          testContext.BaseURL + "/api/filter/c0c6035a-b1b9-412d-aab2-4ed1f1d51f84",
					Response:     "delete.kuma.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "filter.list.api.response.golden",
					ResponseCode: 200,
				},
				{
					// GetID paginates: the page-0 fixture reports
					// totalCount 5 with 2 items, so a second page is
					// requested. The empty page lets the lookup conclude.
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000&page=1",
					Response:     "filter.list.empty.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "delete.kuma.output.golden",
			ExpectError:      false,
		}, {
			Name: "Delete RolloutAndIstio",
			Args: []string{"delete", "RolloutAndIstio"},
			URLs: []utils.MockURL{
				{
					Method:       "DELETE",
					URL:          testContext.BaseURL + "/api/filter/d0e09134-acb6-4c71-b051-3d5611653f70",
					Response:     "delete.rollout.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "filter.list.api.response.golden",
					ResponseCode: 200,
				},
				{
					// GetID paginates: the page-0 fixture reports
					// totalCount 5 with 2 items, so a second page is
					// requested. The empty page lets the lookup conclude.
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000&page=1",
					Response:     "filter.list.empty.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "delete.rollout.output.golden",
			ExpectError:      false,
		}, {
			Name: "Delete exact name that is also a prefix of another name",
			Args: []string{"delete", "envoy"},
			URLs: []utils.MockURL{
				{
					Method:       "DELETE",
					URL:          testContext.BaseURL + "/api/filter/1b4e28ba-2fa1-4d3b-a3f5-ef19b5a7633b",
					Response:     "delete.envoy.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "delete.prefix.filter.list.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "delete.envoy.output.golden",
			ExpectError:      false,
		}, {
			Name: "Delete with a name prefix shared by more than one filter",
			Args: []string{"delete", "env"},
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "delete.prefix.filter.list.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidNameOrID(utils.ErrAmbiguousName("env", "filter", []string{"envoy", "envoy-wasm"})),
		}, {
			Name: "Delete with a name shared by more than one filter",
			Args: []string{"delete", "envoy"},
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "delete.duplicate.name.filter.list.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: true,
			ExpectedError: utils.ErrInvalidNameOrID(utils.ErrAmbiguousName("envoy", "filter", []string{
				"1b4e28ba-2fa1-4d3b-a3f5-ef19b5a7633b",
				"9c1f6a2e-3b4d-4e5f-8a6b-7c8d9e0f1a2b",
			})),
		}, {
			Name: "Delete with a name prefix whose second match is on a later page",
			Args: []string{"delete", "env"},
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "delete.paged.prefix.page0.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000&page=1",
					Response:     "delete.paged.prefix.page1.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidNameOrID(utils.ErrAmbiguousName("env", "filter", []string{"envoy", "envoy-wasm"})),
		},
	}

	// Run tests
	utils.RunMesheryctlMultiURLTests(t, update, FilterCmd, testcase, currDir, "filter", func() {})
}

func TestDeleteCmdArgs(t *testing.T) {
	const usage = "Usage: mesheryctl filter delete [filter-name | ID]\nRun 'mesheryctl filter delete --help' to see detailed help message"
	tests := []struct {
		name          string
		args          []string
		expectedError error
	}{
		{
			name:          "Zero arguments fails",
			args:          []string{},
			expectedError: utils.ErrInvalidArgument(errors.New("filter name or ID not provided\n\n" + usage)),
		},
		{
			name: "One argument succeeds",
			args: []string{"filter-name"},
		},
		{
			name:          "Multiple arguments fails",
			args:          []string{"filterA", "filterB"},
			expectedError: utils.ErrInvalidArgument(errors.New("expected exactly one positional argument, got 2\n\n" + usage)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := deleteCmd.Args(deleteCmd, tt.args)
			if tt.expectedError != nil {
				utils.AssertMeshkitErrorsEqual(t, err, tt.expectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
