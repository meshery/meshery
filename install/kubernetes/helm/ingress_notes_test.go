package helm

import (
	"path/filepath"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
)

func TestIngressNotesRenderTemplatedHost(t *testing.T) {
	chrt, err := loader.LoadDir(filepath.Join(".", "meshery"))
	if err != nil {
		t.Fatalf("load chart: %v", err)
	}
	values := map[string]any{
		"ingress": map[string]any{
			"enabled": true,
			"hosts": []any{map[string]any{
				"host":  "{{ .Release.Name }}.example.com",
				"paths": []any{map[string]any{"path": "/ui", "pathType": "Prefix"}},
			}},
		},
	}
	renderValues, err := chartutil.ToRenderValues(chrt, values, chartutil.ReleaseOptions{Name: "demo", Namespace: "meshery"}, nil)
	if err != nil {
		t.Fatalf("build render values: %v", err)
	}
	rendered, err := engine.Render(chrt, renderValues)
	if err != nil {
		t.Fatalf("render chart: %v", err)
	}

	const want = "http://demo.example.com/ui\n"
	// Checkouts with core.autocrlf=true have CRLF templates.
	notes := strings.ReplaceAll(rendered["meshery/templates/NOTES.txt"], "\r\n", "\n")
	if !strings.Contains(notes, want) {
		t.Errorf("NOTES.txt does not contain %q:\n%s", want, notes)
	}
}
