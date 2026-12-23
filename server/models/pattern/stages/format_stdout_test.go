package stages

import (
	"io"
	"os"
	"testing"

	component "github.com/meshery/schemas/models/v1beta2/component"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
)

// TestFormatDoesNotWriteToStdout ensures the Format stage stays silent: it runs
// on every design deploy, so debug output would leak into server logs.
func TestFormatDoesNotWriteToStdout(t *testing.T) {
	comp := &component.ComponentDefinition{
		Configuration: map[string]interface{}{
			"CA Bundle": "bundle",
		},
	}
	data := &Data{Pattern: &pattern.PatternFile{
		Components: []*component.ComponentDefinition{comp},
	}}

	out := captureStdout(t, func() {
		Format()(data, nil, nil)
	})

	if out != "" {
		t.Fatalf("Format wrote to stdout: %q", out)
	}
	if got := comp.Configuration["caBundle"]; got != "bundle" {
		t.Fatalf("Format configuration = %#v, want de-formatted caBundle", comp.Configuration)
	}
}

// captureStdout replaces the process-wide os.Stdout. Tests that use it must
// not call t.Parallel, or the capture can pick up unrelated output.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Errorf("close pipe reader: %v", err)
		}
	}()
	os.Stdout = w
	defer func() { os.Stdout = old }()

	fn()
	if err := w.Close(); err != nil {
		t.Fatalf("close pipe: %v", err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read pipe: %v", err)
	}
	return string(out)
}
