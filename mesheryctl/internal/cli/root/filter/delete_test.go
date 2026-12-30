package filter

import (
	"errors"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	meshkiterrors "github.com/meshery/meshkit/errors"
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
					Response:     "delete.filter.list.api.response.golden",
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
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000&search=RolloutAndIstio",
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "delete.rollout.output.golden",
			ExpectError:      false,
		}, {
			Name: "Delete unique name prefix",
			Args: []string{"delete", "Rollout"},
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
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000&search=Rollout",
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "delete.rollout.output.golden",
			ExpectError:      false,
		}, {
			Name: "Delete padded Kuma-Test ID",
			Args: []string{"delete", "  c0c6035a-b1b9-412d-aab2-4ed1f1d51f84  "},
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
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "delete.kuma.output.golden",
			ExpectError:      false,
		}, {
			Name: "Delete padded RolloutAndIstio name",
			Args: []string{"delete", "  RolloutAndIstio  "},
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
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000&search=RolloutAndIstio",
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectedResponse: "delete.rollout.output.golden",
			ExpectError:      false,
		}, {
			Name: "Delete unknown padded name trims error",
			Args: []string{"delete", "  no-such-filter  "},
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "delete.filter.list.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError:   true,
			ExpectedError: ErrFilterNotFound("no-such-filter", "delete"),
		}, {
			Name: "Delete ambiguous name prefix",
			Args: []string{"delete", "dup"},
			URLs: []utils.MockURL{
				{
					Method:       "GET",
					URL:          testContext.BaseURL + "/api/filter?pagesize=10000",
					Response:     "delete.filter.ambiguous.api.response.golden",
					ResponseCode: 200,
				},
			},
			ExpectError: true,
			ExpectedError: utils.ErrInvalidNameOrID(
				utils.ErrAmbiguousName("dup", []string{"dup-a", "dup-b"}, []string{"11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"})),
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
			name:          "Empty argument fails",
			args:          []string{""},
			expectedError: utils.ErrInvalidArgument(errors.New("filter name or ID not provided\n\n" + usage)),
		},
		{
			name:          "Whitespace-only argument fails",
			args:          []string{"   "},
			expectedError: utils.ErrInvalidArgument(errors.New("filter name or ID not provided\n\n" + usage)),
		},
		{
			name:          "Tabs and newlines fail",
			args:          []string{"\t\n "},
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

func TestErrDeleteFilterSeparatesCause(t *testing.T) {
	err := ErrDeleteFilter(errors.New("Response Status Code 500"), "RolloutAndIstio", "delete")

	assert.Equal(t, "failed to delete filter RolloutAndIstio: Response Status Code 500", meshkiterrors.GetLDescription(err))
}
