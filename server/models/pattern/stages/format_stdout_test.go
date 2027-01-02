package stages

import (
	"testing"

	component "github.com/meshery/schemas/models/v1beta2/component"
	pattern "github.com/meshery/schemas/models/v1beta3/design"
)

// TestFormatDeFormatsReadableConfigurationWithoutStdout ensures the Format stage
// de-formats legacy dictionary keys such as "CA Bundle" without writing to
// stdout. Format runs on every design deploy, so debug output would leak into
// server logs.
func TestFormatDeFormatsReadableConfigurationWithoutStdout(t *testing.T) {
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
