package adapter

import (
	"fmt"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
)

// TestAdapterSubcommandsArgs verifies that adapter deploy, remove, and validate
// reject more than one positional argument upfront.
func TestAdapterSubcommandsArgs(t *testing.T) {
	cmds := []struct {
		Name     string
		Cmd      *cobra.Command
		UsageMsg string
	}{
		{
			Name: "deploy",
			Cmd:  deployCmd,
			UsageMsg: `Usage: mesheryctl adapter deploy [mesh-name] [flags]
Run 'mesheryctl adapter deploy --help' to see detailed help message`,
		},
		{
			Name: "remove",
			Cmd:  removeCmd,
			UsageMsg: `Usage: mesheryctl adapter remove [mesh-name] [flags]
Run 'mesheryctl adapter remove --help' to see detailed help message`,
		},
		{
			Name: "validate",
			Cmd:  validateCmd,
			UsageMsg: `Usage: mesheryctl adapter validate [mesh-name] [flags]
Run 'mesheryctl adapter validate --help' to see detailed help message`,
		},
	}

	for _, c := range cmds {
		tests := []struct {
			Name          string
			Args          []string
			ExpectError   bool
			ExpectedError error
		}{
			{
				Name:        c.Name + " valid with no positional arguments",
				Args:        []string{},
				ExpectError: false,
			},
			{
				Name:        c.Name + " valid with one mesh name",
				Args:        []string{"linkerd"},
				ExpectError: false,
			},
			{
				Name:        c.Name + " valid with single quoted multi-word mesh name",
				Args:        []string{"cilium service mesh"},
				ExpectError: false,
			},
			{
				Name:          c.Name + " invalid with extra positional argument",
				Args:          []string{"linkerd", "istio"},
				ExpectError:   true,
				ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s): [\"istio\"]\nHint: enclose multi-word mesh names in quotes (for example: mesheryctl adapter %s \"cilium service mesh\").\n\n%s", c.Name, c.UsageMsg)),
			},
			{
				Name:          c.Name + " invalid with unquoted multi-word mesh name",
				Args:          []string{"cilium", "service", "mesh"},
				ExpectError:   true,
				ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s): [\"service\" \"mesh\"]\nHint: enclose multi-word mesh names in quotes (for example: mesheryctl adapter %s \"cilium service mesh\").\n\n%s", c.Name, c.UsageMsg)),
			},
		}

		for _, tt := range tests {
			t.Run(tt.Name, func(t *testing.T) {
				err := c.Cmd.Args(c.Cmd, tt.Args)
				if tt.ExpectError {
					assert.Error(t, err)
					utils.AssertMeshkitErrorsEqual(t, err, tt.ExpectedError)
				} else {
					assert.NoError(t, err)
				}
			})
		}
	}
}
