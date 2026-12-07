package design

import (
	"fmt"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/pkg/errors"
	"github.com/stretchr/testify/assert"
)

const designViewPublicUsageContract = `Usage: mesheryctl design view [design-name | ID] [flags]
Run 'mesheryctl design view --help' to see detailed help message`

func expectedUnexpectedViewArgs(extraArgs []string) error {
	return utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s): %q\n\n%s", extraArgs, designViewPublicUsageContract))
}

func TestViewCmdArgs(t *testing.T) {
	testCases := []struct {
		Name          string
		Args          []string
		AllFlag       bool
		ExpectError   bool
		ExpectedError error
	}{
		{
			Name:        "valid with single design name",
			Args:        []string{"my-design"},
			AllFlag:     false,
			ExpectError: false,
		},
		{
			Name:        "valid with single design ID",
			Args:        []string{"3817ec9a-1d83-4f6f-9154-0fd4408ba9f0"},
			AllFlag:     false,
			ExpectError: false,
		},
		{
			Name:        "valid with zero arguments and --all flag",
			Args:        []string{},
			AllFlag:     true,
			ExpectError: false,
		},
		{
			Name:          "invalid with single unexpected positional argument",
			Args:          []string{"my-design", "extra-arg"},
			AllFlag:       false,
			ExpectError:   true,
			ExpectedError: expectedUnexpectedViewArgs([]string{"extra-arg"}),
		},
		{
			Name:          "invalid with multiple unexpected positional arguments",
			Args:          []string{"my-design", "extra-arg1", "extra-arg2"},
			AllFlag:       false,
			ExpectError:   true,
			ExpectedError: expectedUnexpectedViewArgs([]string{"extra-arg1", "extra-arg2"}),
		},
		{
			Name:          "invalid with positional argument and --all flag",
			Args:          []string{"my-design"},
			AllFlag:       true,
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("--all flag cannot be used when [design-name|design-id] is specified")),
		},
		{
			Name:          "invalid with whitespace positional argument and --all flag",
			Args:          []string{"   "},
			AllFlag:       true,
			ExpectError:   true,
			ExpectedError: utils.ErrInvalidArgument(errors.New("--all flag cannot be used when [design-name|design-id] is specified")),
		},
		{
			Name:          "invalid with whitespace positional argument and no --all flag",
			Args:          []string{"   "},
			AllFlag:       false,
			ExpectError:   true,
			ExpectedError: ErrDesignNameOrIDNotSpecified(),
		},
		{
			Name:          "invalid with zero arguments and no --all flag",
			Args:          []string{},
			AllFlag:       false,
			ExpectError:   true,
			ExpectedError: ErrDesignNameOrIDNotSpecified(),
		},
	}

	for _, tc := range testCases {
		t.Run(tc.Name, func(t *testing.T) {
			designViewFlagsProvided.All = tc.AllFlag
			defer func() {
				designViewFlagsProvided = designViewFlags{
					OutputFormat: "yaml",
				}
			}()

			err := viewCmd.Args(viewCmd, tc.Args)
			if tc.ExpectError {
				assert.Error(t, err)
				utils.AssertMeshkitErrorsEqual(t, err, tc.ExpectedError)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
