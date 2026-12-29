package connections

import (
	"testing"
)

func TestTrimFilterValues(t *testing.T) {
	tests := []struct {
		name     string
		input    []string
		expected []string
	}{
		{
			name:     "trim whitespace",
			input:    []string{" kubernetes "},
			expected: []string{"kubernetes"},
		},
		{
			name:     "remove blank values",
			input:    []string{"  "},
			expected: []string{},
		},
		{
			name:     "comma-separated with spaces",
			input:    []string{"kubernetes, prometheus"},
			expected: []string{"kubernetes", "prometheus"},
		},
		{
			name:     "multiple commas with mixed whitespace",
			input:    []string{" a , b , c "},
			expected: []string{"a", "b", "c"},
		},
		{
			name:     "comma-separated with blank parts",
			input:    []string{"kubernetes, , prometheus"},
			expected: []string{"kubernetes", "prometheus"},
		},
		{
			name:     "multiple values in slice",
			input:    []string{" a ", "b, c"},
			expected: []string{"a", "b", "c"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := trimFilterValues(tt.input)
			if len(result) != len(tt.expected) {
				t.Errorf("length mismatch: got %d, want %d", len(result), len(tt.expected))
				t.Errorf("got: %v", result)
				t.Errorf("want: %v", tt.expected)
				return
			}
			for i, v := range result {
				if v != tt.expected[i] {
					t.Errorf("at index %d: got %q, want %q", i, v, tt.expected[i])
				}
			}
		})
	}
}
