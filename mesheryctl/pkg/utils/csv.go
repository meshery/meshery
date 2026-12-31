package utils

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"io"
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// NewCSVReader returns a CSV reader for r that skips a leading UTF-8 byte order
// mark. Spreadsheet exports often start with one, and encoding/csv would
// otherwise read it as part of the first header cell.
func NewCSVReader(r io.Reader) *csv.Reader {
	buffered := bufio.NewReader(r)
	if prefix, err := buffered.Peek(len(utf8BOM)); err == nil && bytes.Equal(prefix, utf8BOM) {
		_, _ = buffered.Discard(len(utf8BOM))
	}
	return csv.NewReader(buffered)
}
