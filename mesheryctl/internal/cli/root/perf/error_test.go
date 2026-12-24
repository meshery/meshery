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
	err := ErrFailUnmarshal(fmt.Errorf("invalid character 'o' in literal null (expecting 'u')"))

	assert.Equal(t, "Failed to unmarshal response body: invalid character 'o' in literal null (expecting 'u')", errors.GetLDescription(err))
	assert.NotContains(t, errors.GetRemedy(err), "..")
	assert.Contains(t, errors.GetRemedy(err), "processing.\nSee https://docs.meshery.io/reference/mesheryctl/perf")
}
