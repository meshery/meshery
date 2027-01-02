package utils

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestShellQuoteFor(t *testing.T) {
	tests := []struct {
		Name     string
		GOOS     string
		Input    string
		Expected string
	}{
		{Name: "given plain relative path on linux then unchanged", GOOS: "linux", Input: "models", Expected: "models"},
		{Name: "given plain absolute path on linux then unchanged", GOOS: "linux", Input: "/tmp/models-1.0_x", Expected: "/tmp/models-1.0_x"},
		{Name: "given path with a space on linux then single quoted", GOOS: "linux", Input: "with space/parent", Expected: "'with space/parent'"},
		{Name: "given model name with a space on darwin then single quoted", GOOS: "darwin", Input: "my model", Expected: "'my model'"},
		{Name: "given path with shell-special characters on linux then single quoted", GOOS: "linux", Input: "a$b;c", Expected: "'a$b;c'"},
		{Name: "given path with a single quote on linux then quote is escaped", GOOS: "linux", Input: "it's", Expected: `'it'\''s'`},
		{Name: "given empty path on linux then empty quotes", GOOS: "linux", Input: "", Expected: "''"},
		{Name: "given plain windows path on windows then unchanged", GOOS: "windows", Input: `C:\models\parent`, Expected: `C:\models\parent`},
		{Name: "given path with a space on windows then double quoted", GOOS: "windows", Input: `C:\my models\parent`, Expected: `"C:\my models\parent"`},
		{Name: "given model name with a space on windows then double quoted", GOOS: "windows", Input: "my model", Expected: `"my model"`},
		{Name: "given path with a single quote on windows then double quoted", GOOS: "windows", Input: "it's", Expected: `"it's"`},
		{Name: "given empty path on windows then empty quotes", GOOS: "windows", Input: "", Expected: `""`},
	}

	for _, tc := range tests {
		t.Run(tc.Name, func(t *testing.T) {
			require.Equal(t, tc.Expected, ShellQuoteFor(tc.GOOS, tc.Input))
		})
	}
}
