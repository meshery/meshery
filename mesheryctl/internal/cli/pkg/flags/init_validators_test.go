package mesheryctlflags

import (
	"context"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A command run through ExecuteContext must still see its caller's
// cancellation after the root installs the flag validator.
func TestInitValidatorsKeepsCallerContext(t *testing.T) {
	var childCtx context.Context
	root := &cobra.Command{
		Use: "root",
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			InitValidators(cmd)
			return nil
		},
	}
	root.AddCommand(&cobra.Command{
		Use: "child",
		RunE: func(cmd *cobra.Command, _ []string) error {
			childCtx = cmd.Context()
			return nil
		},
	})
	root.SetArgs([]string{"child"})

	type key struct{}
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), key{}, "caller"))
	require.NoError(t, root.ExecuteContext(ctx))
	require.NotNil(t, childCtx)

	validator, ok := childCtx.Value(FlagValidatorKey).(*FlagValidator)
	assert.True(t, ok)
	assert.NotNil(t, validator)
	assert.Equal(t, "caller", childCtx.Value(key{}))

	cancel()
	select {
	case <-childCtx.Done():
		assert.ErrorIs(t, childCtx.Err(), context.Canceled)
	default:
		t.Fatal("the command context did not observe its caller's cancellation")
	}
}

func TestInitValidatorsWithoutCallerContext(t *testing.T) {
	cmd := &cobra.Command{}
	InitValidators(cmd)
	_, ok := cmd.Context().Value(FlagValidatorKey).(*FlagValidator)
	assert.True(t, ok)
	assert.NoError(t, cmd.Context().Err())
}
