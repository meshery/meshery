package telemetry

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// MaxResponseSize bounds the upstream data accepted for one telemetry result.
const MaxResponseSize = 16 << 20 // 16 MiB

// ErrResponseTooLarge identifies an upstream response that cannot be returned intact.
var ErrResponseTooLarge = errors.New("response exceeds 16 MiB limit")

// ReadBody reads one extra byte so an oversized response cannot look successful.
func ReadBody(body io.Reader) ([]byte, error) {
	return ReadBodyLimit(body, MaxResponseSize)
}

// ReadBodyLimit returns the complete body, or ErrResponseTooLarge if it exceeds
// limit bytes. A negative limit is treated as zero.
func ReadBodyLimit(body io.Reader, limit int) ([]byte, error) {
	limit = max(0, limit)
	data, err := io.ReadAll(io.LimitReader(body, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, ErrResponseTooLarge
	}
	return data, nil
}

// IsJSONObject reports whether body is a valid JSON object (after trimming
// leading/trailing whitespace). It rejects empty bodies, non-JSON payloads,
// and non-object JSON values such as null, scalars, or arrays.
func IsJSONObject(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	return len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(body)
}
