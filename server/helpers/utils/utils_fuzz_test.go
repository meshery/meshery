package utils

import (
	"path/filepath"
	"strings"
	"testing"
)

// FuzzSanitizeFileName checks that the result is always a safe temp-file
// pattern: no path separators, and always carrying the "-*" wildcard.
func FuzzSanitizeFileName(f *testing.F) {
	f.Add("")
	f.Add(".")
	f.Add("..")
	f.Add("/")
	f.Add("design.yaml")
	f.Add("my-chart.tar.gz")
	f.Add("noextension")
	f.Add(".hidden")
	f.Add("trailing.")
	f.Add("../../etc/passwd")
	f.Add("/abs/path/file.json")
	f.Add("a/b/c.d/e")

	f.Fuzz(func(t *testing.T, fileName string) {
		got := SanitizeFileName(fileName)

		if strings.ContainsRune(got, filepath.Separator) {
			t.Fatalf("SanitizeFileName(%q) = %q contains a path separator", fileName, got)
		}
		if !strings.Contains(got, "-*") {
			t.Fatalf("SanitizeFileName(%q) = %q is missing the \"-*\" wildcard", fileName, got)
		}
	})
}
