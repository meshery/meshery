package handlers

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	_model "github.com/meshery/schemas/models/v1beta1/model"
	"github.com/meshery/schemas/models/v1beta3/component"
)

// meshmodelSVGPathPrefix is the repository-relative prefix that registration
// stores in the svg* fields of models and components when an icon lives on
// disk rather than inline.
const meshmodelSVGPathPrefix = "ui/public/static/img/meshmodels/"

// maxMeshmodelSVGSize caps how much of a single SVG file export will inline.
const maxMeshmodelSVGSize = 1 << 20 // 1 MiB

// meshmodelSVGRootDir is the only directory model export may read SVG files
// from. It is relative to server/cmd, the server's working directory (the same
// base the registry uses, see utils.UI). A variable so tests can point it at a
// fixture directory.
var meshmodelSVGRootDir = filepath.Join("..", "..", "ui", "public", "static", "img", "meshmodels")

var errUnsafeSVGPath = errors.New("svg path is not a file under " + meshmodelSVGPathPrefix)

// readMeshmodelSVG returns the contents of the SVG file that a stored svg*
// field points at. It replaces meshkit's utils.ReadSVGData for export, which
// concatenated the stored string onto a base directory and read whatever that
// resolved to, so a stored "../" path disclosed any file the server could read
// (CWE-22). Here the path must carry the meshmodels prefix and an .svg
// extension, and it is opened through an os.Root confined to the meshmodels
// directory, which refuses ".." components and symlinks that leave it. Only a
// regular file of at most maxMeshmodelSVGSize bytes is read.
func readMeshmodelSVG(storedPath string) (string, error) {
	if !strings.HasPrefix(storedPath, meshmodelSVGPathPrefix) {
		return "", fmt.Errorf("%w: %q", errUnsafeSVGPath, storedPath)
	}
	rel := strings.TrimPrefix(storedPath, meshmodelSVGPathPrefix)
	if strings.ContainsRune(rel, 0) || !strings.EqualFold(filepath.Ext(rel), ".svg") {
		return "", fmt.Errorf("%w: %q", errUnsafeSVGPath, storedPath)
	}
	rel = filepath.FromSlash(rel)
	if !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%w: %q", errUnsafeSVGPath, storedPath)
	}

	root, err := os.OpenRoot(meshmodelSVGRootDir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()

	f, err := root.Open(rel)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %q is not a regular file", errUnsafeSVGPath, storedPath)
	}
	if info.Size() > maxMeshmodelSVGSize {
		return "", fmt.Errorf("svg file %q exceeds %d bytes", storedPath, maxMeshmodelSVGSize)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxMeshmodelSVGSize+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxMeshmodelSVGSize {
		return "", fmt.Errorf("svg file %q exceeds %d bytes", storedPath, maxMeshmodelSVGSize)
	}
	return string(data), nil
}

// hydrateSVGField replaces *field with the SVG it points at. Empty fields and
// fields that already hold inline SVG markup are left alone. A field whose
// path is rejected or unreadable is cleared, so a hostile path is not carried
// in the archive to a consumer that might later resolve it.
func hydrateSVGField(field *string) error {
	if field == nil || *field == "" || strings.HasPrefix(strings.TrimSpace(*field), "<") {
		return nil
	}
	svg, err := readMeshmodelSVG(*field)
	if err != nil {
		*field = ""
		return err
	}
	*field = svg
	return nil
}

// hydrateModelSVGs inlines the model's metadata SVGs for export.
func hydrateModelSVGs(m *_model.ModelDefinition) error {
	if m == nil || m.Metadata == nil {
		return nil
	}
	return errors.Join(
		hydrateSVGField(&m.Metadata.SvgColor),
		hydrateSVGField(&m.Metadata.SvgWhite),
	)
}

// hydrateComponentSVGs inlines a component's style SVGs for export.
func hydrateComponentSVGs(c *component.ComponentDefinition) error {
	if c == nil || c.Styles == nil {
		return nil
	}
	return errors.Join(
		hydrateSVGField(&c.Styles.SvgColor),
		hydrateSVGField(&c.Styles.SvgWhite),
		hydrateSVGField(&c.Styles.SvgComplete),
	)
}
