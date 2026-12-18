package models

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/meshery/meshkit/logger"
	"github.com/meshery/meshkit/utils/walker"
)

// malformedScanYAML fails YAML decoding in both GetPatternName and
// GetFilterName.
const malformedScanYAML = "name: [unclosed\n"

type skippedScanWarnSpy struct {
	logger.Handler
	mu       sync.Mutex
	warnings []error
}

func (s *skippedScanWarnSpy) Warn(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.warnings = append(s.warnings, err)
}

func (s *skippedScanWarnSpy) recordedWarnings() []error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]error(nil), s.warnings...)
}

// TestPatternScanInterceptorRecordsSkippedFiles pins the recursive-scan
// contract from #25937: a malformed non-root YAML is recorded with its
// repository-relative path and error, the interceptor still returns the
// error so the walker keeps its root-failure semantics, and the valid
// patterns around it still collect.
func TestPatternScanInterceptorRecordsSkippedFiles(t *testing.T) {
	scan := &githubRepoScan[MesheryPattern]{results: make([]MesheryPattern, 0)}
	intercept := patternScanInterceptor("owner", "repo", "designs/**", "master", scan)

	files := []walker.File{
		{Name: "good.yaml", Path: "/tmp/meshkit-walker-1/designs/good.yaml", Content: "name: good\n"},
		{Name: "bad.yaml", Path: "/tmp/meshkit-walker-1/designs/nested/bad.yaml", Content: malformedScanYAML},
		{Name: "notes.txt", Path: "/tmp/meshkit-walker-1/designs/notes.txt", Content: malformedScanYAML},
		{Name: "also-good.yml", Path: "/tmp/meshkit-walker-1/designs/also-good.yml", Content: "name: also-good\n"},
	}
	for _, file := range files {
		err := intercept(file)
		if file.Name == "bad.yaml" {
			if err == nil {
				t.Fatal("interceptor returned nil for a malformed YAML; the walker would no longer fail a malformed root file")
			}
			continue
		}
		if err != nil {
			t.Fatalf("interceptor(%s) returned error: %v", file.Name, err)
		}
	}

	if len(scan.results) != 2 || scan.results[0].Name != "good" || scan.results[1].Name != "also-good" {
		t.Fatalf("results = %+v, want the two valid patterns in order", scan.results)
	}
	if len(scan.skipped) != 1 {
		t.Fatalf("skipped = %+v, want exactly the malformed YAML", scan.skipped)
	}
	if scan.skipped[0].path != "designs/nested/bad.yaml" {
		t.Errorf("skipped path = %q, want repository-relative %q", scan.skipped[0].path, "designs/nested/bad.yaml")
	}
	if scan.skipped[0].err == nil {
		t.Error("skipped entry carries no rejection error")
	}
}

// TestFilterScanInterceptorRecordsSkippedFiles is the filter half of the
// #25937 contract.
func TestFilterScanInterceptorRecordsSkippedFiles(t *testing.T) {
	scan := &githubRepoScan[MesheryFilter]{results: make([]MesheryFilter, 0)}
	intercept := filterScanInterceptor("owner", "repo", "filters/**", "master", scan)

	files := []walker.File{
		{Name: "bad.yaml", Path: "/tmp/meshkit-walker-1/filters/bad.yaml", Content: malformedScanYAML},
		{Name: "good.yaml", Path: "/tmp/meshkit-walker-1/filters/good.yaml", Content: "name: good-filter\n"},
	}
	for _, file := range files {
		err := intercept(file)
		if file.Name == "bad.yaml" && err == nil {
			t.Fatal("interceptor returned nil for a malformed YAML; the walker would no longer fail a malformed root file")
		}
		if file.Name == "good.yaml" && err != nil {
			t.Fatalf("interceptor(%s) returned error: %v", file.Name, err)
		}
	}

	if len(scan.results) != 1 || scan.results[0].Name != "good-filter" {
		t.Fatalf("results = %+v, want the one valid filter", scan.results)
	}
	if len(scan.skipped) != 1 || scan.skipped[0].path != "filters/bad.yaml" || scan.skipped[0].err == nil {
		t.Fatalf("skipped = %+v, want filters/bad.yaml with its rejection error", scan.skipped)
	}
}

func TestScanDisplayPath(t *testing.T) {
	tests := []struct {
		name string
		root string
		file walker.File
		want string
	}{
		{
			name: "recursive clone path anchors on the root",
			root: "designs/**",
			file: walker.File{Name: "bad.yaml", Path: "/tmp/meshkit-walker-1/designs/nested/bad.yaml"},
			want: "designs/nested/bad.yaml",
		},
		{
			name: "root file",
			root: "designs/bad.yaml",
			file: walker.File{Name: "bad.yaml", Path: "/tmp/meshkit-walker-1/designs/bad.yaml"},
			want: "designs/bad.yaml",
		},
		{
			name: "empty root names the file",
			root: "",
			file: walker.File{Name: "bad.yaml", Path: "/tmp/meshkit-walker-1/bad.yaml"},
			want: "bad.yaml",
		},
		{
			name: "already relative path passes through",
			root: "designs/**",
			file: walker.File{Name: "bad.yaml", Path: "designs/bad.yaml"},
			want: "designs/bad.yaml",
		},
		{
			name: "leading slash root",
			root: "/designs/**",
			file: walker.File{Name: "bad.yaml", Path: "/tmp/meshkit-walker-1/designs/bad.yaml"},
			want: "designs/bad.yaml",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := scanDisplayPath(tt.root, tt.file); got != tt.want {
				t.Errorf("scanDisplayPath(%q, %+v) = %q, want %q", tt.root, tt.file, got, tt.want)
			}
		})
	}
}

// TestLogSkippedScanFilesReportsEachFile pins the reporting half: a summary
// plus one warning per skipped file naming its path and error, and silence
// when nothing was skipped or no logger is configured.
func TestLogSkippedScanFilesReportsEachFile(t *testing.T) {
	spy := &skippedScanWarnSpy{Handler: newTestLogger(t)}
	skipped := []skippedScanFile{
		{path: "designs/bad.yaml", err: errors.New("yaml: line 1: did not find expected ',' or ']'")},
		{path: "designs/worse.yml", err: ErrPatternFileName},
	}

	logSkippedScanFiles(spy, "pattern", "owner", "repo", "master", skipped)

	warnings := spy.recordedWarnings()
	if len(warnings) != 3 {
		t.Fatalf("warnings = %v, want a summary plus one per skipped file", warnings)
	}
	if !strings.Contains(warnings[0].Error(), "2 pattern file(s) skipped") ||
		!strings.Contains(warnings[0].Error(), "owner/repo") {
		t.Errorf("summary warning = %q, want the count and repository", warnings[0])
	}
	if !strings.Contains(warnings[1].Error(), "designs/bad.yaml") ||
		!strings.Contains(warnings[1].Error(), "did not find expected") {
		t.Errorf("first skipped warning = %q, want path and rejection error", warnings[1])
	}
	if !strings.Contains(warnings[2].Error(), "designs/worse.yml") {
		t.Errorf("second skipped warning = %q, want its path", warnings[2])
	}
	if !errors.Is(warnings[2], ErrPatternFileName) {
		t.Errorf("second skipped warning does not wrap the rejection error: %v", warnings[2])
	}

	quiet := &skippedScanWarnSpy{Handler: newTestLogger(t)}
	logSkippedScanFiles(quiet, "pattern", "owner", "repo", "master", nil)
	if got := quiet.recordedWarnings(); len(got) != 0 {
		t.Errorf("warnings for an empty skipped list = %v, want none", got)
	}
	logSkippedScanFiles(nil, "pattern", "owner", "repo", "master", skipped)
}

var _ logger.Handler = (*skippedScanWarnSpy)(nil)
