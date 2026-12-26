package perf

import (
	"fmt"
	"testing"

	"github.com/meshery/meshkit/errors"
	"github.com/stretchr/testify/assert"
)

func TestErrPerformanceProfileResultSeparatesCause(t *testing.T) {
	err := ErrPerformanceProfileResult(fmt.Errorf("profile not found"))

	assert.Equal(t, "Unable to display performance Profile: profile not found", errors.GetLDescription(err))
}

func TestErrFailUnmarshalSeparatesCause(t *testing.T) {
	prevCmdUsed := cmdUsed
	cmdUsed = "profile"
	t.Cleanup(func() { cmdUsed = prevCmdUsed })

	err := ErrFailUnmarshal(fmt.Errorf("invalid character 'o' in literal null (expecting 'u')"))

	assert.Equal(t, "Failed to unmarshal response body: invalid character 'o' in literal null (expecting 'u')", errors.GetLDescription(err))
	assert.Equal(t, "Ensure a valid JSON is provided for processing.\nSee https://docs.meshery.io/reference/mesheryctl/perf/profile for usage details\n", errors.GetRemedy(err))
}
