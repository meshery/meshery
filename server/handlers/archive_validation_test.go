package handlers

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

type archiveTestEntry struct {
	name     string
	body     []byte
	mode     os.FileMode // zip entry mode; a symlink when os.ModeSymlink is set
	typeflag byte        // tar entry type; a regular file when zero
	linkname string
}

// buildTestArchive serializes entries as a zip, tar or tar.gz archive.
func buildTestArchive(t *testing.T, format string, entries []archiveTestEntry) []byte {
	t.Helper()

	switch format {
	case "zip":
		var buf bytes.Buffer
		writer := zip.NewWriter(&buf)
		for _, entry := range entries {
			header := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
			mode := entry.mode
			if mode == 0 {
				mode = 0644
			}
			header.SetMode(mode)
			w, err := writer.CreateHeader(header)
			if err != nil {
				t.Fatalf("create zip entry %q: %v", entry.name, err)
			}
			if _, err := w.Write(entry.body); err != nil {
				t.Fatalf("write zip entry %q: %v", entry.name, err)
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatalf("close zip: %v", err)
		}
		return buf.Bytes()
	case "tar", "tar.gz":
		var tarBuf bytes.Buffer
		writer := tar.NewWriter(&tarBuf)
		for _, entry := range entries {
			typeflag := entry.typeflag
			if typeflag == 0 {
				typeflag = tar.TypeReg
			}
			size := int64(len(entry.body))
			if typeflag != tar.TypeReg {
				size = 0
			}
			header := &tar.Header{
				Name:     entry.name,
				Mode:     0644,
				Size:     size,
				Typeflag: typeflag,
				Linkname: entry.linkname,
			}
			if err := writer.WriteHeader(header); err != nil {
				t.Fatalf("write tar header %q: %v", entry.name, err)
			}
			if size > 0 {
				if _, err := writer.Write(entry.body); err != nil {
					t.Fatalf("write tar entry %q: %v", entry.name, err)
				}
			}
		}
		if err := writer.Close(); err != nil {
			t.Fatalf("close tar: %v", err)
		}
		if format == "tar" {
			return tarBuf.Bytes()
		}
		var gzipBuf bytes.Buffer
		gzipWriter := gzip.NewWriter(&gzipBuf)
		if _, err := gzipWriter.Write(tarBuf.Bytes()); err != nil {
			t.Fatalf("write gzip: %v", err)
		}
		if err := gzipWriter.Close(); err != nil {
			t.Fatalf("close gzip: %v", err)
		}
		return gzipBuf.Bytes()
	default:
		t.Fatalf("unknown archive format %q", format)
		return nil
	}
}

func writeTestArchiveFile(t *testing.T, format string, entries []archiveTestEntry) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "archive."+format)
	if err := os.WriteFile(path, buildTestArchive(t, format, entries), 0644); err != nil {
		t.Fatalf("write archive: %v", err)
	}
	return path
}

// An entry that climbs out of the extraction directory (or is a link) must be
// rejected in every archive format PkgUnit can extract; ordinary entries in
// the same formats must pass.
func TestValidateArchiveEntries(t *testing.T) {
	safeEntries := []archiveTestEntry{
		{name: "model.json", body: []byte(`{}`)},
		{name: "components/deployment.json", body: []byte(`{}`)},
	}
	rootDirEntries := []archiveTestEntry{{name: "./", mode: os.ModeDir | 0755, typeflag: tar.TypeDir}}
	for _, format := range []string{"zip", "tar", "tar.gz"} {
		t.Run(format+"/archive-root directory", func(t *testing.T) {
			if err := validateArchiveEntries(writeTestArchiveFile(t, format, rootDirEntries)); err != nil {
				t.Fatalf("validate archive with a root directory entry: %v", err)
			}
		})
		t.Run(format+"/safe", func(t *testing.T) {
			if err := validateArchiveEntries(writeTestArchiveFile(t, format, safeEntries)); err != nil {
				t.Fatalf("validate safe archive: %v", err)
			}
		})
	}

	tests := []struct {
		name    string
		format  string
		entries []archiveTestEntry
	}{
		{name: "parent relative", format: "zip", entries: []archiveTestEntry{{name: "../../evil.txt"}}},
		{name: "absolute", format: "zip", entries: []archiveTestEntry{{name: "/tmp/evil.txt"}}},
		{name: "nested escape", format: "zip", entries: []archiveTestEntry{{name: "a/../../evil.txt"}}},
		{name: "root file", format: "zip", entries: []archiveTestEntry{{name: "."}}},
		{name: "symlink", format: "zip", entries: []archiveTestEntry{{name: "link", mode: os.ModeSymlink | 0777}}},
		{name: "parent relative", format: "tar", entries: []archiveTestEntry{{name: "../../evil.txt"}}},
		{name: "absolute", format: "tar", entries: []archiveTestEntry{{name: "/tmp/evil.txt"}}},
		{name: "nested escape", format: "tar", entries: []archiveTestEntry{{name: "a/../../evil.txt"}}},
		{name: "root file", format: "tar", entries: []archiveTestEntry{{name: "."}}},
		{name: "symlink", format: "tar", entries: []archiveTestEntry{{name: "link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}}},
		{name: "hardlink", format: "tar", entries: []archiveTestEntry{{name: "link", typeflag: tar.TypeLink, linkname: "../../etc/passwd"}}},
		{name: "parent relative", format: "tar.gz", entries: []archiveTestEntry{{name: "../../evil.txt"}}},
		{name: "symlink", format: "tar.gz", entries: []archiveTestEntry{{name: "link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}}},
	}
	for _, tt := range tests {
		t.Run(tt.format+"/"+tt.name, func(t *testing.T) {
			if err := validateArchiveEntries(writeTestArchiveFile(t, tt.format, tt.entries)); err == nil {
				t.Fatal("expected the archive to be rejected, got no error")
			}
		})
	}
}

// A file that is not an archive must be accepted so its existing parse
// behavior is unchanged.
func writeTestFile(t *testing.T, name string, data []byte) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	return path
}

// PkgUnit recursively extracts nested archives, so a traversal entry hidden in
// a nested archive must be rejected just like one at the top level.
func TestValidateArchiveEntries_RejectsNestedUnsafeArchive(t *testing.T) {
	for _, outer := range []string{"zip", "tar", "tar.gz"} {
		for _, inner := range []string{"zip", "tar.gz"} {
			t.Run(outer+"/"+inner, func(t *testing.T) {
				innerArchive := buildTestArchive(t, inner, []archiveTestEntry{
					{name: "../../evil.txt", body: []byte("escaped")},
				})
				outerArchive := buildTestArchive(t, outer, []archiveTestEntry{
					{name: "model.json", body: []byte(`{}`)},
					{name: "inner." + inner, body: innerArchive},
				})
				if err := validateArchiveEntries(writeTestFile(t, "archive."+outer, outerArchive)); err == nil {
					t.Fatal("expected the nested traversal entry to be rejected, got no error")
				}
			})
		}
	}
}

func TestValidateArchiveEntries_AcceptsSafeNestedArchive(t *testing.T) {
	innerArchive := buildTestArchive(t, "tar.gz", []archiveTestEntry{
		{name: "model.json", body: []byte(`{}`)},
	})
	for _, outer := range []string{"zip", "tar", "tar.gz"} {
		t.Run(outer, func(t *testing.T) {
			outerArchive := buildTestArchive(t, outer, []archiveTestEntry{
				{name: "nested.tar.gz", body: innerArchive},
			})
			if err := validateArchiveEntries(writeTestFile(t, "archive."+outer, outerArchive)); err != nil {
				t.Fatalf("validate safe nested archive: %v", err)
			}
		})
	}
}

func TestValidateArchiveEntries_RejectsExcessiveNesting(t *testing.T) {
	data := buildTestArchive(t, "zip", []archiveTestEntry{
		{name: "model.json", body: []byte(`{}`)},
	})
	for range maxArchiveNestingDepth + 1 {
		data = buildTestArchive(t, "zip", []archiveTestEntry{
			{name: "nested.zip", body: data},
		})
	}
	if err := validateArchiveEntries(writeTestFile(t, "nested.zip", data)); err == nil {
		t.Fatal("expected excessive archive nesting to be rejected, got no error")
	}
}

// A file that is not an archive must be accepted so its existing parse
// behavior is unchanged.
func TestValidateArchiveEntries_AcceptsNonArchive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model.json")
	if err := os.WriteFile(path, []byte(`{"schemaVersion":"models.meshery.io/v1beta1"}`), 0644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if err := validateArchiveEntries(path); err != nil {
		t.Fatalf("validate non-archive: %v", err)
	}
}

func TestValidateArchiveEntryPath(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{name: "model.json"},
		{name: "components/deployment.json"},
		{name: "a/../b.json"},
		{name: "", wantErr: true},
		{name: ".", wantErr: true},
		{name: "./", wantErr: true},
		{name: "..", wantErr: true},
		{name: "../evil.txt", wantErr: true},
		{name: "a/../../evil.txt", wantErr: true},
		{name: "/etc/passwd", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateArchiveEntryPath(tt.name)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateArchiveEntryPath(%q) error = %v, wantErr %v", tt.name, err, tt.wantErr)
			}
		})
	}
}
