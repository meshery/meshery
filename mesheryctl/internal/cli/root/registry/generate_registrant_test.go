package registry

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Generation from registrant definitions is not implemented, so the command
// must refuse --registrant-def, with or without a credential, and must not
// advertise it in its examples.
func TestGenerateCmdRegistrantDefIsAnError(t *testing.T) {
	t.Cleanup(func() {
		for _, name := range []string{"registrant-def", "registrant-cred"} {
			flag := generateCmd.Flags().Lookup(name)
			_ = flag.Value.Set("")
			flag.Changed = false
		}
	})

	for _, args := range [][]string{
		{"--registrant-def", "connection-def.json"},
		{"--registrant-def", "connection-def.json", "--registrant-cred", "credential.json"},
	} {
		require.NoError(t, generateCmd.ParseFlags(args))

		err := generateCmd.PreRunE(generateCmd, nil)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "not yet supported")
	}

	assert.NotContains(t, generateCmd.Example, "registrant")
}
