package helpers

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHTTPRunnerResults_UnmarshalJSON(t *testing.T) {
	t.Run("decodes RetCodes float64 counts and ActualDuration", func(t *testing.T) {
		raw := []byte(`{
			"RequestedQPS": 10,
			"ActualDuration": 1.5,
			"RetCodes": {"200": 42, "500": 3}
		}`)
		var res HTTPRunnerResults
		require.NoError(t, json.Unmarshal(raw, &res))
		assert.Equal(t, "10", res.RequestedQPS)
		assert.Equal(t, 1500*time.Millisecond, res.ActualDuration)
		assert.Equal(t, map[int]int64{200: 42, 500: 3}, res.RetCodes)
	})

	t.Run("handles missing RetCodes and ActualDuration without panicking", func(t *testing.T) {
		raw := []byte(`{"RequestedQPS": 5}`)
		var res HTTPRunnerResults
		require.NoError(t, json.Unmarshal(raw, &res))
		assert.Equal(t, "5", res.RequestedQPS)
		assert.Empty(t, res.RetCodes)
		assert.Zero(t, res.ActualDuration)
	})

	t.Run("rejects malformed RetCodes type", func(t *testing.T) {
		raw := []byte(`{"RequestedQPS": 5, "RetCodes": "not-a-map"}`)
		var res HTTPRunnerResults
		err := json.Unmarshal(raw, &res)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "RetCodes")
	})

	t.Run("rejects non-numeric RetCodes key", func(t *testing.T) {
		raw := []byte(`{"RequestedQPS": 5, "RetCodes": {"abc": 1}}`)
		var res HTTPRunnerResults
		err := json.Unmarshal(raw, &res)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "RetCodes key")
	})

	t.Run("rejects malformed ActualDuration type", func(t *testing.T) {
		raw := []byte(`{"RequestedQPS": 5, "ActualDuration": "1.5s"}`)
		var res HTTPRunnerResults
		err := json.Unmarshal(raw, &res)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ActualDuration")
	})
}

func TestFortioLoadTest_NilOptions(t *testing.T) {
	res, runnerRes, err := FortioLoadTest(nil, nil)
	require.Error(t, err)
	assert.Nil(t, res)
	assert.Nil(t, runnerRes)

	_, err = sharedHTTPOptions(nil)
	require.Error(t, err)
}
