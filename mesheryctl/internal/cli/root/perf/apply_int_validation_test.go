package perf

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseOptionalIntFlag(t *testing.T) {
	t.Run("empty string returns 0 without error", func(t *testing.T) {
		val, err := parseOptionalIntFlag("qps", "")
		require.NoError(t, err)
		assert.Equal(t, 0, val)
	})

	t.Run("valid integer parses", func(t *testing.T) {
		val, err := parseOptionalIntFlag("concurrent-requests", "12")
		require.NoError(t, err)
		assert.Equal(t, 12, val)
	})

	t.Run("non-numeric value returns error", func(t *testing.T) {
		_, err := parseOptionalIntFlag("qps", "abc")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid qps")
	})
}
