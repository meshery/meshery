package utils

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/meshery/schemas/models/core"
	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta3/component"
)

// setupSVGTree lays out a working directory two levels below a fake
// repository root (as the server runs from server/cmd), with one registered
// SVG under the UI SVG directory and a secret file outside it.
func setupSVGTree(t *testing.T) (secretPath string) {
	t.Helper()
	root := t.TempDir()
	cwd := filepath.Join(root, "server", "cmd")
	svgDir := filepath.Join(root, svgAPIPrefix, "istio", "color")
	for _, d := range []string{cwd, svgDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(svgDir, "pod-color.svg"), []byte("<svg>ok</svg>"), 0o644); err != nil {
		t.Fatal(err)
	}
	secretPath = filepath.Join(root, "secret.txt")
	if err := os.WriteFile(secretPath, []byte("TOP-SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A symlink inside the SVG directory must not lead out of it either.
	if err := os.Symlink(secretPath, filepath.Join(svgDir, "link-color.svg")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	return secretPath
}

func TestIsSafeSVGReference(t *testing.T) {
	cases := map[string]bool{
		"":                            true,
		"<svg></svg>":                 true,
		"  \n<?xml version=\"1.0\"?>": true,
		svgAPIPrefix + "/istio/color/pod-color.svg":           true,
		svgAPIPrefix + "/../../../etc/passwd":                 false,
		svgAPIPrefix + "/istio/../../../../../etc/passwd.svg": false,
		"../../../../etc/passwd":                              false,
		"/etc/passwd":                                         false,
		"server/config.yaml":                                  false,
		svgAPIPrefix + "/istio/color/notes.txt":               false,
	}
	for in, want := range cases {
		if got := IsSafeSVGReference(in); got != want {
			t.Errorf("IsSafeSVGReference(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestReplaceComponentSVGDataContainment(t *testing.T) {
	secret := setupSVGTree(t)

	c := &component.ComponentDefinition{Styles: &core.ComponentStyles{
		SvgColor:    svgAPIPrefix + "/istio/color/pod-color.svg",
		SvgWhite:    "../../secret.txt",
		SvgComplete: secret,
	}}
	ReplaceComponentSVGData(c)
	if c.Styles.SvgColor != "<svg>ok</svg>" {
		t.Errorf("contained SVG not inlined: %q", c.Styles.SvgColor)
	}
	if c.Styles.SvgWhite != "" || c.Styles.SvgComplete != "" {
		t.Errorf("out-of-root path not blanked: white=%q complete=%q", c.Styles.SvgWhite, c.Styles.SvgComplete)
	}

	link := &component.ComponentDefinition{Styles: &core.ComponentStyles{
		SvgColor: svgAPIPrefix + "/istio/color/link-color.svg",
	}}
	ReplaceComponentSVGData(link)
	if link.Styles.SvgColor != "" {
		t.Errorf("symlink inside the SVG directory escaped it: %q", link.Styles.SvgColor)
	}

	ReplaceComponentSVGData(&component.ComponentDefinition{}) // nil styles must not panic
}

func TestReplaceModelSVGDataContainment(t *testing.T) {
	setupSVGTree(t)

	hostile := "../../secret.txt"
	m := &model.ModelDefinition{Metadata: &model.ModelDefinition_Metadata{
		SvgColor:    "<svg>inline</svg>",
		SvgWhite:    svgAPIPrefix + "/../../secret.txt",
		SvgComplete: &hostile,
	}}
	ReplaceModelSVGData(m)
	if m.Metadata.SvgComplete != nil {
		t.Errorf("traversal svgComplete not cleared: %q", *m.Metadata.SvgComplete)
	}
	if m.Metadata.SvgColor != "<svg>inline</svg>" {
		t.Errorf("inline SVG altered: %q", m.Metadata.SvgColor)
	}
	if m.Metadata.SvgWhite != "" {
		t.Errorf("traversal path not blanked: %q", m.Metadata.SvgWhite)
	}

	ReplaceModelSVGData(&model.ModelDefinition{}) // nil metadata must not panic
}

func TestResolveSVGRejectsNonRegularAndOversize(t *testing.T) {
	setupSVGTree(t)
	dir := filepath.Join(UI, "istio", "color")
	if err := os.Mkdir(filepath.Join(dir, "dir-color.svg"), 0o755); err != nil {
		t.Fatal(err)
	}
	big := make([]byte, maxSVGFileSize+1)
	if err := os.WriteFile(filepath.Join(dir, "big-color.svg"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dir-color.svg", "big-color.svg"} {
		if got := resolveSVG(svgAPIPrefix + "/istio/color/" + name); got != "" {
			t.Errorf("resolveSVG(%s) returned %d bytes, want blank", name, len(got))
		}
	}
}

func TestWriteSVGHelperRejectsTraversal(t *testing.T) {
	setupSVGTree(t)
	for _, tc := range []struct{ dir, file string }{
		{"../../../escape", "pod"},
		{"istio", "../../../escape"},
		{"..", "pod"},
	} {
		c, w, cp := writeSVGHelper("<svg/>", "<svg/>", "<svg/>", tc.dir, tc.file)
		if c != "" || w != "" || cp != "" {
			t.Errorf("writeSVGHelper(%q, %q) wrote files", tc.dir, tc.file)
		}
	}
}
