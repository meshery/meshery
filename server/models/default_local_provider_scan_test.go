package models

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/meshery/meshkit/utils/walker"
)

// A malformed non-root YAML in a recursive scan must be recorded with its
// path and error so the caller can report it, while the interceptor still
// returns the error that lets the walk skip the file (and fail the scan
// when the rejected file is the root).
func TestPatternScanInterceptorRecordsSkippedFiles(t *testing.T) {
	var mu sync.Mutex
	result := make([]MesheryPattern, 0)
	skipped := make([]skippedScanFile, 0)
	intercept := patternScanInterceptor("meshery", "meshery", "master", &mu, &result, &skipped)

	if err := intercept(walker.File{Name: "good.yaml", Path: "patterns/good.yaml", Content: "name: good\n"}); err != nil {
		t.Fatalf("good pattern: unexpected error %v", err)
	}
	if len(result) != 1 || result[0].Name != "good" {
		t.Fatalf("good pattern: result = %+v", result)
	}

	err := intercept(walker.File{Name: "bad.yaml", Path: "patterns/nested/bad.yaml", Content: "not-a-name: true\n"})
	if err == nil {
		t.Fatal("malformed pattern: expected the rejection error to be returned")
	}
	if len(skipped) != 1 {
		t.Fatalf("malformed pattern: skipped = %+v", skipped)
	}
	if skipped[0].Path != "patterns/nested/bad.yaml" {
		t.Errorf("skipped path = %q, want patterns/nested/bad.yaml", skipped[0].Path)
	}
	if !errors.Is(skipped[0].Err, ErrPatternFileName) {
		t.Errorf("skipped error = %v, want ErrPatternFileName", skipped[0].Err)
	}
	if got := skipped[0].String(); !strings.HasPrefix(got, "patterns/nested/bad.yaml: ") {
		t.Errorf("skipped String() = %q, want path-prefixed report", got)
	}

	if err := intercept(walker.File{Name: "notes.txt", Path: "patterns/notes.txt", Content: "name: ignored\n"}); err != nil {
		t.Fatalf("non-YAML file: unexpected error %v", err)
	}
	if len(result) != 1 || len(skipped) != 1 {
		t.Fatalf("non-YAML file changed result/skipped: %d/%d", len(result), len(skipped))
	}
}

func TestFilterScanInterceptorRecordsSkippedFiles(t *testing.T) {
	var mu sync.Mutex
	result := make([]MesheryFilter, 0)
	skipped := make([]skippedScanFile, 0)
	intercept := filterScanInterceptor("meshery", "meshery", "master", &mu, &result, &skipped)

	if err := intercept(walker.File{Name: "good.yml", Path: "filters/good.yml", Content: "name: good\n"}); err != nil {
		t.Fatalf("good filter: unexpected error %v", err)
	}
	if len(result) != 1 || result[0].Name != "good" {
		t.Fatalf("good filter: result = %+v", result)
	}

	err := intercept(walker.File{Name: "bad.yml", Path: "filters/nested/bad.yml", Content: "name: [unclosed\n"})
	if err == nil {
		t.Fatal("malformed filter: expected the rejection error to be returned")
	}
	if len(skipped) != 1 || skipped[0].Path != "filters/nested/bad.yml" || skipped[0].Err == nil {
		t.Fatalf("malformed filter: skipped = %+v", skipped)
	}

	if err := intercept(walker.File{Name: "README.md", Path: "filters/README.md", Content: "name: ignored\n"}); err != nil {
		t.Fatalf("non-YAML file: unexpected error %v", err)
	}
	if len(result) != 1 || len(skipped) != 1 {
		t.Fatalf("non-YAML file changed result/skipped: %d/%d", len(result), len(skipped))
	}
}

func TestSortSkippedScanFiles(t *testing.T) {
	skipped := []skippedScanFile{{Path: "b/bad.yaml"}, {Path: "a/bad.yaml"}}
	sortSkippedScanFiles(skipped)
	if skipped[0].Path != "a/bad.yaml" || skipped[1].Path != "b/bad.yaml" {
		t.Fatalf("skipped not sorted by path: %+v", skipped)
	}
	// A nil logger must not panic when a scan reports skipped files.
	logSkippedScanFiles(nil, "pattern", skipped)
}
