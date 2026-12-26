package registry

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Generation from registrant definitions is not implemented, so the command
// must refuse --registrant-def and --registrant-cred, together or alone, and
// must not advertise them in its examples.
func TestGenerateCmdRegistrantDefIsAnError(t *testing.T) {
	reset := func() {
		for _, name := range []string{"registrant-def", "registrant-cred", "directory"} {
			flag := generateCmd.Flags().Lookup(name)
			_ = flag.Value.Set("")
			flag.Changed = false
		}
	}
	t.Cleanup(reset)

	for _, args := range [][]string{
		{"--registrant-cred", "credential.json", "--directory", "models-dir"},
		{"--registrant-def", "connection-def.json"},
		{"--registrant-def", "connection-def.json", "--registrant-cred", "credential.json"},
	} {
		reset()
		require.NoError(t, generateCmd.ParseFlags(args))

		err := generateCmd.PreRunE(generateCmd, nil)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "not yet supported")
	}

	assert.NotContains(t, generateCmd.Example, "registrant")
}
