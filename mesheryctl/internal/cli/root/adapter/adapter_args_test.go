package adapter

import (
	"bytes"
	"testing"

	"github.com/meshery/meshery/mesheryctl/pkg/utils"
	"github.com/meshery/meshkit/errors"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// AdapterCmd needs a parent: cobra rejects unknown arguments on a root
// command by itself, which would hide the behavior under test. This changes
// the shared AdapterCmd, so tests that use it must not run in parallel.
func executeAdapter(t *testing.T, args ...string) (string, error) {
	t.Helper()
	parent := &cobra.Command{Use: "mesheryctl"}
	parent.AddCommand(AdapterCmd)

	// Other tests leave their own writer on AdapterCmd, so set it here too.
	var out bytes.Buffer
	for _, c := range []*cobra.Command{parent, AdapterCmd} {
		c.SetOut(&out)
		c.SetErr(&out)
	}
	t.Cleanup(func() {
		parent.RemoveCommand(AdapterCmd)
		AdapterCmd.SetOut(nil)
		AdapterCmd.SetErr(nil)
	})
	parent.SetArgs(append([]string{"adapter"}, args...))
	err := parent.Execute()
	return out.String(), err
}

func TestAdapterRejectsUnknownSubcommand(t *testing.T) {
	_, err := executeAdapter(t, "deplyo", "linkerd")
	require.Error(t, err)
	assert.Equal(t, utils.ErrInvalidArgumentCode, errors.GetCode(err))
	assert.Contains(t, err.Error(), "'deplyo' is an invalid subcommand")
	assert.Contains(t, err.Error(), "Did you mean 'deploy'?")
}

func TestAdapterUnknownSubcommandWithoutACloseMatch(t *testing.T) {
	_, err := executeAdapter(t, "zzzzzz")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "Did you mean")
}

func TestAdapterWithoutArgumentsPrintsHelp(t *testing.T) {
	out, err := executeAdapter(t)
	require.NoError(t, err)
	assert.Contains(t, out, "mesheryctl adapter [command]")
}
