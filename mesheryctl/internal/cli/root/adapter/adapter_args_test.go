package adapter

import (
	"testing"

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
				Name:        c.Name + " invalid with extra positional argument",
				Args:        []string{"linkerd", "istio"},
				ExpectError: true,
			},
			{
				Name:        c.Name + " invalid with unquoted multi-word mesh name",
				Args:        []string{"cilium", "service", "mesh"},
				ExpectError: true,
			},
		}

		for _, tt := range tests {
			t.Run(tt.Name, func(t *testing.T) {
				err := c.Cmd.Args(c.Cmd, tt.Args)
				if tt.ExpectError {
					assert.Error(t, err)
					// Verify that unexpected trailing arguments are included in the error output
					if len(tt.Args) > 1 {
						errStr := err.Error()
						for i := 1; i < len(tt.Args); i++ {
							assert.Contains(t, errStr, tt.Args[i], "Error message should contain unexpected argument: %s", tt.Args[i])
						}
						assert.Contains(t, errStr, "unexpected argument(s)", "Error message should indicate unexpected arguments")
					}
				} else {
					assert.NoError(t, err)
				}
			})
		}
	}
}
