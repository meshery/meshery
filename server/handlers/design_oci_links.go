package handlers

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/meshery/meshkit/utils"
)

// regularOCIArchive projects a linked, single-image tar onto just its manifest,
// config and layers. Resolve aliases inside the archive only. Never create links
// or unpack the layers here. A nil result preserves the original rejection.
func regularOCIArchive(data []byte) []byte {
	limits := utils.DefaultExtractLimits()
	members := make(map[string]*tar.Header)
	contents := make(map[string][]byte)
	source := bytes.NewReader(data)
	tr := tar.NewReader(source)
	var links []string
	remaining := limits.MaxTotalSize
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil || len(members) >= limits.MaxEntries {
			return nil
		}
		if h.Typeflag == tar.TypeDir {
			h.Name = strings.TrimSuffix(h.Name, "/")
		}
		if !fs.ValidPath(h.Name) || h.Name == "." || strings.Contains(h.Name, `\`) || members[h.Name] != nil {
			return nil
		}
		if _, err := utils.SafeJoin(".", h.Name); err != nil {
			return nil
		}
		members[h.Name] = h
		switch h.Typeflag {
		case tar.TypeReg:
			// Only contiguous payloads can be referenced directly in the input.
			for key := range h.PAXRecords {
				if strings.HasPrefix(key, "GNU.sparse.") {
					return nil
				}
			}
			if h.Size < 0 || h.Size > min(limits.MaxFileSize, remaining, int64(source.Len())) {
				return nil
			}
			remaining -= h.Size
			start := len(data) - source.Len()
			contents[h.Name] = data[start : start+int(h.Size)]
		case tar.TypeDir:
		case tar.TypeLink, tar.TypeSymlink:
			if h.Linkname == "" || path.IsAbs(h.Linkname) || strings.Contains(h.Linkname, `\`) {
				return nil
			}
			links = append(links, h.Name)
		default:
			return nil
		}
	}
	if len(links) == 0 {
		return nil
	}
	for _, name := range links {
		if target := resolveImageArchiveMember(members, name); contents[target] == nil {
			return nil
		}
	}

	if members["manifest.json"] == nil {
		return nil
	}
	manifest := contents[members["manifest.json"].Name]
	var images []struct {
		Config string
		Layers []string
	}
	// Bound metadata decoding separately from the size of the layer payloads.
	if len(manifest) > 1<<20 || json.Unmarshal(manifest, &images) != nil {
		return nil
	}
	if len(images) != 1 || len(images[0].Layers) == 0 || len(images[0].Layers) > limits.MaxEntries-2 {
		return nil
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	written := make(map[string]bool)
	usedLink := false
	for _, name := range append([]string{"manifest.json", images[0].Config}, images[0].Layers...) {
		if written[name] {
			continue
		}
		h := members[name]
		if h == nil {
			return nil
		}
		usedLink = usedLink || h.Name != name
		payload := contents[h.Name]
		// Bound aliases to the original upload size, including tar overhead.
		if len(payload) == 0 || len(payload) > len(data)-buf.Len() {
			return nil
		}
		written[name] = true
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(payload)), Typeflag: tar.TypeReg}); err != nil {
			return nil
		}
		if _, err := tw.Write(payload); err != nil {
			return nil
		}
	}
	if !usedLink || tw.Close() != nil || buf.Len() > len(data) {
		return nil
	}
	return buf.Bytes()
}
