package utils

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta3/component"
)

// svgAPIPrefix is the repository-relative directory under which
// writeSVGHelper stores registered SVGs, and therefore the only directory an
// SVG *path* stored in the registry may refer to.
var svgAPIPrefix = strings.TrimPrefix(UI, "../../")

// IsSVGMarkup reports whether v is inline SVG/XML markup rather than a path.
func IsSVGMarkup(v string) bool {
	return strings.HasPrefix(strings.TrimSpace(v), "<")
}

// svgPathWithinRoot maps a stored SVG path reference (as produced by
// getRelativePathForAPI, e.g. "ui/public/static/img/meshmodels/<model>/color/<kind>-color.svg")
// to a path relative to the SVG root directory (UI). It returns false for any
// reference that is absolute, not under the SVG directory, escapes it, or is
// not an .svg file.
func svgPathWithinRoot(v string) (string, bool) {
	if v == "" || filepath.IsAbs(v) || strings.ContainsRune(v, 0) {
		return "", false
	}
	rel, err := filepath.Rel(svgAPIPrefix, filepath.Clean(v))
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	if !strings.EqualFold(filepath.Ext(rel), ".svg") {
		return "", false
	}
	return rel, true
}

// IsSafeSVGReference reports whether v may be stored as an SVG field of a
// registered component or model: it must be empty, inline SVG markup, or a
// path inside the registry SVG directory. Anything else could later be
// dereferenced as a filesystem path when the model is exported (CWE-22).
func IsSafeSVGReference(v string) bool {
	if v == "" || IsSVGMarkup(v) {
		return true
	}
	_, ok := svgPathWithinRoot(v)
	return ok
}

// resolveSVG returns the SVG content for a stored SVG field. Inline markup is
// returned unchanged. A path is read only if it resolves inside the registry
// SVG directory; the read goes through an os.Root so symlinks cannot escape
// it either. Any other value is returned unchanged and is never read.
func resolveSVG(v string) string {
	if v == "" || IsSVGMarkup(v) {
		return v
	}
	rel, ok := svgPathWithinRoot(v)
	if !ok {
		return v
	}
	root, err := os.OpenRoot(UI)
	if err != nil {
		return v
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(rel)
	if err != nil {
		return v
	}
	return string(data)
}

// ReplaceComponentSVGData replaces SVG path references in a component's
// styles with the referenced SVG content, reading only from the registry SVG
// directory. It replaces component.ReplaceSVGData, which reads any path.
func ReplaceComponentSVGData(c *component.ComponentDefinition) {
	if c == nil || c.Styles == nil {
		return
	}
	c.Styles.SvgColor = resolveSVG(c.Styles.SvgColor)
	c.Styles.SvgWhite = resolveSVG(c.Styles.SvgWhite)
	c.Styles.SvgComplete = resolveSVG(c.Styles.SvgComplete)
}

// ReplaceModelSVGData replaces SVG path references in a model's metadata
// with the referenced SVG content, reading only from the registry SVG
// directory. It replaces model.ReplaceSVGData, which reads any path.
func ReplaceModelSVGData(m *model.ModelDefinition) {
	if m == nil || m.Metadata == nil {
		return
	}
	m.Metadata.SvgColor = resolveSVG(m.Metadata.SvgColor)
	m.Metadata.SvgWhite = resolveSVG(m.Metadata.SvgWhite)
}

// isSinglePathComponent reports whether s is a non-empty name that stays in
// its parent directory when joined onto it.
func isSinglePathComponent(s string) bool {
	return s != "" && s != "." && s != ".." && filepath.Base(s) == s && !strings.ContainsRune(s, 0)
}
