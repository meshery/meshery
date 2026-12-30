package jsonschema

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode"
)

// FuzzValidateBytes feeds arbitrary schema and data bytes through ValidateBytes
// and pins its documented error contract: a schema that fails to load is
// reported as an error wrapping ErrSchemaCreate and never as a *ValidationError.
// Both inputs are fuzzed so the corpus varies schemas as well as data, since
// Load caches parsed schemas by the hash of the schema bytes.
func FuzzValidateBytes(f *testing.F) {
	f.Add([]byte(`{"type":"string"}`), []byte(`"hello"`))
	f.Add([]byte(`{"type":"string"}`), []byte(`42`))
	f.Add([]byte(`{"type":"object","properties":{"a":{"type":"integer"}}}`), []byte(`{"a":1}`))
	f.Add([]byte(`{"type":"object","required":["a"]}`), []byte(`{}`))
	f.Add([]byte(`not a schema`), []byte(`"hello"`))
	f.Add([]byte(`{"type":"string","format":"uri"}`), []byte(`"http://example.com"`))
	f.Add([]byte(``), []byte(``))
	f.Add([]byte(`{"$ref":"#/does-not-exist"}`), []byte(`1`))

	f.Fuzz(func(t *testing.T, schema, data []byte) {
		err := ValidateBytes(context.Background(), schema, data)

		// Decide independently of the returned error type whether the schema
		// is loadable: Load is the same step ValidateBytes runs first, so it
		// classifies the schema without trusting ValidateBytes's own error.
		if _, loadErr := Load(schema); loadErr != nil {
			// A schema that fails to load must surface as an error wrapping
			// ErrSchemaCreate, and never as a *ValidationError or nil.
			if err == nil {
				t.Fatalf("schema failed to load (%v) but ValidateBytes returned nil", loadErr)
			}
			if !errors.Is(err, ErrSchemaCreate) {
				t.Fatalf("schema-load failure not reported as ErrSchemaCreate: %v", err)
			}
			var ve *ValidationError
			if errors.As(err, &ve) {
				t.Fatalf("schema-load failure reported as a *ValidationError: %v", err)
			}
			return
		}

		// The schema loaded, so no error ValidateBytes returns may claim a
		// schema-load failure.
		if err != nil && errors.Is(err, ErrSchemaCreate) {
			t.Fatalf("schema loaded but ValidateBytes reported a schema-load failure: %v", err)
		}
	})
}

// FuzzFormatValidators runs the custom string-format validators on one input
// and, whenever a validator accepts the value, cross-checks that acceptance
// against the standard library - so a custom check can never silently drift
// looser than the behaviour it stands in for.
func FuzzFormatValidators(f *testing.F) {
	seeds := []string{
		"", "aGVsbG8=", "aGVsbG8", "a===", "aGVs\nbG8=",
		"2024-02-29", "2024-02-30", "2024-13-01",
		"2024-01-02T03:04:05Z", "2024-01-02t03:04:05z", "2024-01-02T03:04:05,5Z",
		"08:30:06Z", "08:30:06.283185+01:00", "08:30:06,5Z",
		"http://example.com", "HTTP://EXAMPLE.COM", "no scheme", "mailto:a@b.com", "foo:\u007f",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, s string) {
		// byte: accepted => no CR/LF and decodable as standard or URL base64.
		if validByte(s) == nil {
			if strings.ContainsAny(s, "\r\n") {
				t.Fatalf("validByte(%q) accepted a value containing CR/LF", s)
			}
			_, errStd := base64.StdEncoding.DecodeString(s)
			_, errURL := base64.URLEncoding.DecodeString(s)
			if errStd != nil && errURL != nil {
				t.Fatalf("validByte(%q) accepted a value no base64 alphabet decodes", s)
			}
		}

		// date: accepted => time.Parse(DateOnly) accepts it too.
		if validDate(s) == nil {
			if _, err := time.Parse(time.DateOnly, s); err != nil {
				t.Fatalf("validDate(%q) accepted a value time.Parse rejects: %v", s, err)
			}
		}

		// date-time: accepted => no comma, and RFC 3339 parses once uppercased.
		if validDateTime(s) == nil {
			if strings.Contains(s, ",") {
				t.Fatalf("validDateTime(%q) accepted a value containing a comma", s)
			}
			if _, err := time.Parse(time.RFC3339, strings.ToUpper(s)); err != nil {
				t.Fatalf("validDateTime(%q) accepted a value RFC 3339 rejects: %v", s, err)
			}
		}

		// time: accepted => no comma, and RFC 3339 parses with a dummy date.
		if validTime(s) == nil {
			if strings.Contains(s, ",") {
				t.Fatalf("validTime(%q) accepted a value containing a comma", s)
			}
			if _, err := time.Parse(time.RFC3339, "1970-01-01T"+strings.ToUpper(s)); err != nil {
				t.Fatalf("validTime(%q) accepted a value RFC 3339 rejects: %v", s, err)
			}
		}

		// uri: accepted => url.Parse succeeds, a scheme is present, and there
		// are no space or control characters.
		if validURI(s) == nil {
			u, err := url.Parse(s)
			if err != nil {
				t.Fatalf("validURI(%q) accepted a value url.Parse rejects: %v", s, err)
			}
			if u.Scheme == "" {
				t.Fatalf("validURI(%q) accepted a value with no scheme", s)
			}
			for _, r := range s {
				if unicode.IsSpace(r) || unicode.IsControl(r) {
					t.Fatalf("validURI(%q) accepted a value with a space or control character", s)
				}
			}
		}
	})
}
