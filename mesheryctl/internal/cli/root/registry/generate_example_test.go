package registry

import (
	"strings"
	"testing"
)

// Every string flag shown in the help examples must be followed by a value,
// otherwise a copied example makes the flag consume the next flag as its value.
func TestGenerateExampleSpreadsheetCredHasValue(t *testing.T) {
	for _, line := range strings.Split(generateCmd.Example, "\n") {
		fields := strings.Fields(line)
		for i, field := range fields {
			if field != "--spreadsheet-cred" {
				continue
			}
			if i+1 >= len(fields) || strings.HasPrefix(fields[i+1], "-") {
				t.Errorf("--spreadsheet-cred has no value in example: %s", line)
			}
		}
	}
}
