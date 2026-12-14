package designcompat

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"

	"github.com/meshery/meshkit/files"
	"github.com/meshery/meshkit/models/oci"
	"github.com/meshery/meshkit/utils/walker"
)

// NormalizeLegacyImport carries the pre-v1.3.152 registrant keys of an
// imported design across before meshkit's file identification decodes it into
// the typed design, which would drop them. A plain JSON or YAML file is
// normalized in place; an OCI artifact (how Meshery exports a design) is
// unpacked, and when its design.yml holds legacy keys the design is handed on
// as a YAML file. Anything else, and anything that cannot be read here, is
// returned unchanged so meshkit reports its own error for it.
func NormalizeLegacyImport(file files.SanitizedFile) files.SanitizedFile {
	ext := strings.ToLower(file.FileExt)
	switch {
	case ext == ".yaml" || ext == ".yml" || ext == ".json":
		normalized, err := NormalizeLegacyDesignKeys(file.RawData)
		if err != nil || bytes.Equal(normalized, file.RawData) {
			return file
		}
		file.RawData = normalized
		return file
	case strings.HasPrefix(ext, ".tar") || strings.HasSuffix(ext, ".tgz") || strings.HasSuffix(ext, ".zip"):
		design, ok := legacyDesignInOCIArtifact(file.RawData)
		if !ok {
			return file
		}
		file.FileExt = ".yml"
		file.RawData = design
		return file
	}
	return file
}

// legacyDesignInOCIArtifact returns the normalized design.yml of an OCI
// artifact only when it carried legacy keys.
func legacyDesignInOCIArtifact(artifact []byte) ([]byte, bool) {
	tmpDir, err := oci.CreateTempOCIContentDir()
	if err != nil {
		return nil, false
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	in := filepath.Join(tmpDir, "design.tar")
	if err := os.WriteFile(in, artifact, 0o600); err != nil {
		return nil, false
	}
	out := filepath.Join(tmpDir, "output")
	if err := oci.UnCompressOCIArtifact(in, out); err != nil {
		return nil, false
	}
	found, err := walker.WalkLocalDirectory(out)
	if err != nil {
		return nil, false
	}
	for _, f := range found {
		if f.Name != "design.yml" {
			continue
		}
		raw := []byte(f.Content)
		normalized, err := NormalizeLegacyDesignKeys(raw)
		if err != nil || bytes.Equal(normalized, raw) {
			return nil, false
		}
		return normalized, true
	}
	return nil, false
}
