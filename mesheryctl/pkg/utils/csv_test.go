package utils

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewCSVReader(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    [][]string
	}{
		{name: "no BOM", content: "Model,Version\n", want: [][]string{{"Model", "Version"}}},
		{name: "BOM", content: "\ufeffModel,Version\n", want: [][]string{{"Model", "Version"}}},
		{name: "BOM before a quoted field", content: "\ufeff\"Model\",Version\n", want: [][]string{{"Model", "Version"}}},
		{name: "BOM only", content: "\ufeff", want: nil},
		{name: "shorter than a BOM", content: "xy", want: [][]string{{"xy"}}},
		{name: "BOM away from the start is kept", content: "Model,\ufeffVersion\n", want: [][]string{{"Model", "\ufeffVersion"}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NewCSVReader(strings.NewReader(tc.content)).ReadAll()
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
