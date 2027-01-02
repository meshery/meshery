package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/server/models/pattern/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const minimalValidPatternYAML = `name: test-pattern
schemaVersion: designs.meshery.io/v1beta1
components: []
`

func TestAddMetadataForPatterns_GuardsNilInputs(t *testing.T) {
	var nilMC *ContentModifier
	body := []byte(`{"patterns":[]}`)
	assert.Error(t, nilMC.AddMetadataForPatterns(context.Background(), &body))

	mc := NewContentModifier("tok", nil, nil, "user-1")
	assert.Error(t, mc.AddMetadataForPatterns(context.Background(), nil))

	msg, ok := nilMC.isPatternSupported(context.Background(), minimalValidPatternYAML)
	assert.False(t, ok)
	assert.NotEmpty(t, msg)
}

func TestAddMetadataForPatterns_NilPatternElementDoesNotPanic(t *testing.T) {
	mc := NewContentModifier("tok", nil, nil, "user-1")
	var gotPatternName string
	mc.processPattern = func(opts *core.ProcessPatternOptions) (map[string]interface{}, error) {
		gotPatternName = opts.Pattern.Name
		return map[string]interface{}{"messages": "supported"}, nil
	}

	raw := []byte(`{"patterns":[null,{"name":"valid","patternFile":` + mustJSONString(t, minimalValidPatternYAML) + `}]}`)
	err := mc.AddMetadataForPatterns(context.Background(), &raw)
	require.NoError(t, err)
	assert.Equal(t, "test-pattern", gotPatternName)

	var out struct {
		Patterns []map[string]interface{} `json:"patterns"`
	}
	require.NoError(t, json.Unmarshal(raw, &out))
	require.Len(t, out.Patterns, 2)
	assert.Nil(t, out.Patterns[0])
	assert.Equal(t, true, out.Patterns[1]["canSupport"])
	assert.Equal(t, "supported", out.Patterns[1]["errmsg"])
}

func TestAddMetadataForPatterns_InvalidPatternFileSetsUnsupported(t *testing.T) {
	mc := NewContentModifier("tok", nil, nil, "user-1")
	mc.processPattern = func(_ *core.ProcessPatternOptions) (map[string]interface{}, error) {
		return nil, errors.New("dry run failed")
	}

	raw := []byte(`{"patterns":[{"name":"bad","patternFile":` + mustJSONString(t, minimalValidPatternYAML) + `}]}`)
	err := mc.AddMetadataForPatterns(context.Background(), &raw)
	require.NoError(t, err)

	var out struct {
		Patterns []map[string]interface{} `json:"patterns"`
	}
	require.NoError(t, json.Unmarshal(raw, &out))
	require.Len(t, out.Patterns, 1)
	assert.Equal(t, false, out.Patterns[0]["canSupport"])
	assert.Equal(t, "dry run failed", out.Patterns[0]["errmsg"])
}

func TestAddMetadataForPatterns_CancelledContextReturnsError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var called atomic.Bool
	mc := NewContentModifier("tok", nil, nil, "user-1")
	mc.processPattern = func(_ *core.ProcessPatternOptions) (map[string]interface{}, error) {
		called.Store(true)
		return map[string]interface{}{"messages": "ok"}, nil
	}

	raw := []byte(`{"patterns":[{"name":"p1","patternFile":` + mustJSONString(t, minimalValidPatternYAML) + `}]}`)
	err := mc.AddMetadataForPatterns(ctx, &raw)
	assert.ErrorIs(t, err, context.Canceled)
	assert.False(t, called.Load())
}

func TestAddMetadataForPatterns_BoundsConcurrency(t *testing.T) {
	const totalPatterns = 20
	var active atomic.Int32
	var maxActive atomic.Int32

	mc := NewContentModifier("tok", nil, nil, "user-1")
	mc.processPattern = func(_ *core.ProcessPatternOptions) (map[string]interface{}, error) {
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
		active.Add(-1)
		return map[string]interface{}{"messages": "ok"}, nil
	}

	items := make([]map[string]interface{}, totalPatterns)
	for i := range items {
		items[i] = map[string]interface{}{
			"name":         "pattern",
			"patternFile": minimalValidPatternYAML,
		}
	}
	raw, err := json.Marshal(map[string]interface{}{"patterns": items})
	require.NoError(t, err)

	err = mc.AddMetadataForPatterns(context.Background(), &raw)
	require.NoError(t, err)
	assert.LessOrEqual(t, int(maxActive.Load()), maxPatternMetadataConcurrency)
	assert.Greater(t, int(maxActive.Load()), 0)
}

func mustJSONString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	require.NoError(t, err)
	return string(b)
}
