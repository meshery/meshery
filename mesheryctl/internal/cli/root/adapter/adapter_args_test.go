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
		{Name: "deploy", Cmd: deployCmd, UsageMsg: deployUsageMsg},
		{Name: "remove", Cmd: removeCmd, UsageMsg: removeUsageMsg},
		{Name: "validate", Cmd: validateCmd, UsageMsg: validateUsageMsg},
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
				ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s): %q\n\n%s", []string{"istio"}, c.UsageMsg)),
			},
			{
				Name:          c.Name + " invalid with unquoted multi-word mesh name",
				Args:          []string{"cilium", "service", "mesh"},
				ExpectError:   true,
				ExpectedError: utils.ErrInvalidArgument(fmt.Errorf("unexpected argument(s): %q\n\n%s", []string{"service", "mesh"}, c.UsageMsg)),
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
