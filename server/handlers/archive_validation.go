package handlers

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// archiveSniffLen is the number of leading bytes used to detect the archive
// type, matching how meshkit's extraction decides between zip and tar.gz.
const (
	archiveSniffLen        = 512
	maxArchiveNestingDepth = 5
	maxNestedArchiveBytes  = 32 << 20
)

// validateArchiveEntries inspects the archive at path before it is handed to
// registration.Dir.PkgUnit. PkgUnit extracts archive entries with
// filepath.Join without checking that the result stays inside the extraction
// directory, so an entry named "../x" can create or truncate a file outside
// it. A file that is not an archive is accepted, keeping its existing
// behavior.
//
// The formats PkgUnit can extract are supported: zip, tar and tar.gz (the
// last two also cover OCI artifacts, which are tarballs).
func validateArchiveEntries(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer func() {
		_ = file.Close()
	}()

	header := make([]byte, archiveSniffLen)
	n, err := io.ReadFull(file, header)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read archive header: %w", err)
	}
	header = header[:n]

	switch contentType := http.DetectContentType(header); {
	case contentType == "application/zip":
		return validateZipFile(path, 0)
	case contentType == "application/x-gzip":
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return fmt.Errorf("rewind archive: %w", err)
		}
		gzipReader, err := gzip.NewReader(file)
		if err != nil {
			return fmt.Errorf("read gzip archive: %w", err)
		}
		defer func() {
			_ = gzipReader.Close()
		}()
		return validateTarEntries(gzipReader, 0)
	case isTarHeader(header):
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return fmt.Errorf("rewind archive: %w", err)
		}
		return validateTarEntries(file, 0)
	default:
		return nil
	}
}

// isTarHeader reports whether header starts with a tar entry. The ustar magic
// covers the tar, pax and GNU formats written by common tools.
func isTarHeader(header []byte) bool {
	const magicOffset = 257
	if len(header) < magicOffset+len("ustar") {
		return false
	}
	return bytes.HasPrefix(header[magicOffset:], []byte("ustar"))
}

func isArchiveHeader(header []byte) bool {
	contentType := http.DetectContentType(header)
	return contentType == "application/zip" || contentType == "application/x-gzip" || isTarHeader(header)
}

func validateZipFile(path string, depth int) error {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return fmt.Errorf("read zip archive: %w", err)
	}
	defer func() {
		_ = reader.Close()
	}()

	return validateZipEntries(reader.File, depth)
}

func validateZipEntries(entries []*zip.File, depth int) error {
	for _, entry := range entries {
		isDir := entry.FileInfo().IsDir()
		if err := validateArchiveEntryPath(entry.Name); err != nil {
			if !isDir || !isArchiveRootPath(entry.Name, err) {
				return err
			}
		}
		if entry.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("archive entry %q is a symbolic link", entry.Name)
		}
		if isDir {
			continue
		}
		entryReader, err := entry.Open()
		if err != nil {
			return fmt.Errorf("read archive entry %q: %w", entry.Name, err)
		}
		err = validateNestedArchive(entryReader, depth+1, entry.Name)
		_ = entryReader.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func validateTarEntries(r io.Reader, depth int) error {
	reader := tar.NewReader(r)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read tar archive: %w", err)
		}
		if err := validateArchiveEntryPath(header.Name); err != nil {
			if header.Typeflag != tar.TypeDir || !isArchiveRootPath(header.Name, err) {
				return err
			}
		}
		switch header.Typeflag {
		case tar.TypeSymlink, tar.TypeLink:
			return fmt.Errorf("archive entry %q is a link", header.Name)
		case tar.TypeReg, tar.TypeRegA:
			if err := validateNestedArchive(reader, depth+1, header.Name); err != nil {
				return err
			}
		}
	}
}

func validateNestedArchive(r io.Reader, depth int, name string) error {
	header := make([]byte, archiveSniffLen)
	n, err := io.ReadFull(r, header)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read archive entry %q: %w", name, err)
	}
	header = header[:n]

	if !isArchiveHeader(header) {
		return nil
	}
	if depth > maxArchiveNestingDepth {
		return fmt.Errorf("archive entry %q exceeds the maximum archive nesting depth of %d", name, maxArchiveNestingDepth)
	}

	remaining := int64(maxNestedArchiveBytes) - int64(len(header))
	rest, err := io.ReadAll(io.LimitReader(r, remaining+1))
	if err != nil {
		return fmt.Errorf("read archive entry %q: %w", name, err)
	}
	if int64(len(rest)) > remaining {
		return fmt.Errorf("archive entry %q exceeds the maximum nested archive size of %d bytes", name, maxNestedArchiveBytes)
	}
	data := make([]byte, 0, len(header)+len(rest))
	data = append(data, header...)
	data = append(data, rest...)

	return validateArchiveBytes(data, depth)
}

func validateArchiveBytes(data []byte, depth int) error {
	header := data
	if len(header) > archiveSniffLen {
		header = header[:archiveSniffLen]
	}
	switch contentType := http.DetectContentType(header); {
	case contentType == "application/zip":
		reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return fmt.Errorf("read zip archive: %w", err)
		}
		return validateZipEntries(reader.File, depth)
	case contentType == "application/x-gzip":
		gzipReader, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("read gzip archive: %w", err)
		}
		defer func() {
			_ = gzipReader.Close()
		}()
		return validateTarEntries(gzipReader, depth)
	case isTarHeader(header):
		return validateTarEntries(bytes.NewReader(data), depth)
	default:
		return nil
	}
}

// validateArchiveEntryPath rejects an entry name that would be extracted
// outside the archive root. Extraction joins the name onto a directory with
// filepath.Join, which cleans it first, so an absolute name or one that climbs
// with ".." escapes even when the raw name looks relative.
func isArchiveRootPath(name string, err error) bool {
	return err != nil && filepath.Clean(name) == "."
}

func validateArchiveEntryPath(name string) error {
	if name == "" {
		return errors.New("archive contains an entry with an empty name")
	}
	if filepath.IsAbs(name) {
		return fmt.Errorf("archive entry %q has an absolute path", name)
	}
	cleaned := filepath.Clean(name)
	if cleaned == "." {
		return fmt.Errorf("archive entry %q resolves to the archive root", name)
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return fmt.Errorf("archive entry %q escapes the archive root", name)
	}
	return nil
}
