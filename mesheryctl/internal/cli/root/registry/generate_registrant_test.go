package registry

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Generation from registrant definitions is not implemented, so the command
// must fail instead of exiting successfully without generating anything.
func TestGenerateCmdRegistrantDefIsAnError(t *testing.T) {
	previousDef, previousCwd, previousOutput, previousRegistry := pathToRegistrantConnDefinition, cwd, outputLocation, registryLocation
	t.Cleanup(func() {
		pathToRegistrantConnDefinition, cwd, outputLocation, registryLocation = previousDef, previousCwd, previousOutput, previousRegistry
	})
	pathToRegistrantConnDefinition = "connection-def.json"

	err := generateCmd.RunE(generateCmd, nil)

	require.Error(t, err)
	assert.Contains(t, err.Error(), "not yet supported")
}
