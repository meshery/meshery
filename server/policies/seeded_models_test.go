package policies

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// seededModelDefDirs returns the definition directories the server seeds from
// the repository's models directory (seededDefinitionDirs).
func seededModelDefDirs(t *testing.T, root string) []seededModelDefDir {
	t.Helper()
	seeded, err := seededDefinitionDirs(filepath.Join(root, "models"))
	if err != nil {
		t.Fatal(err)
	}
	return seeded
}

// summarizeCounts renders a name->count map as "a (2), b (1)", sorted by name,
// and returns the total count.
func summarizeCounts(counts map[string]int) (int, string) {
	names := make([]string, 0, len(counts))
	total := 0
	for name, count := range counts {
		names = append(names, name)
		total += count
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s (%d)", name, counts[name]))
	}
	return total, strings.Join(parts, ", ")
}
