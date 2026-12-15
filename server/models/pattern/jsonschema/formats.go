package jsonschema

import (
	"encoding/base64"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/getkin/kin-openapi/openapi3"
)

// formatValidators are the string formats checked on top of kin-openapi's
// defaults.
//
// kin-openapi checks byte, date and date-time with regular expressions only,
// which accept impossible dates such as 2024-02-30 and malformed base64 such
// as "a===". Those three are replaced here with parsing checks: dates go
// through time.Parse (as qri-io/jsonschema did) and byte through a base64
// decoder.
//
// They cover every format that qri-io/jsonschema checked and that component
// schemas in models/ use, so moving to kin-openapi doesn't silently drop a
// check: ipv4, ipv6, hostname, time and uri. They are set per call through
// VisitJSON options rather than through kin-openapi's global Define*Format
// helpers, so they don't affect other users of kin-openapi in the process.
//
// idn-hostname is deliberately not checked. Kubernetes doesn't validate it
// either, Cilium uses it on a field that holds a POSIX regex, and
// qri-io/jsonschema's check rejected any value containing a hyphen.
var formatValidators = map[string]openapi3.StringFormatValidator{
	"byte":      openapi3.NewCallbackValidator(validByte),
	"date":      openapi3.NewCallbackValidator(validDate),
	"date-time": openapi3.NewCallbackValidator(validDateTime),
	"ipv4":      openapi3.NewCallbackValidator(validIPv4),
	"ipv6":      openapi3.NewCallbackValidator(validIPv6),
	"hostname":  openapi3.NewCallbackValidator(validHostname),
	"time":      openapi3.NewCallbackValidator(validTime),
	"uri":       openapi3.NewCallbackValidator(validURI),
}

func validIPv4(s string) error {
	if strings.Contains(s, ":") || !strings.Contains(s, ".") || net.ParseIP(s) == nil {
		return errors.New("not a valid IPv4 address")
	}
	return nil
}

func validIPv6(s string) error {
	if !strings.Contains(s, ":") || net.ParseIP(s) == nil {
		return errors.New("not a valid IPv6 address")
	}
	return nil
}

// hostnamePattern is an RFC 1123 host name: dot-separated labels of letters,
// digits and hyphens, each 1-63 characters, not starting or ending with a
// hyphen.
var hostnamePattern = regexp.MustCompile(`^([a-zA-Z0-9]|[a-zA-Z0-9][a-zA-Z0-9-]{0,61}[a-zA-Z0-9])(\.([a-zA-Z0-9]|[a-zA-Z0-9][a-zA-Z0-9-]{0,61}[a-zA-Z0-9]))*$`)

func validHostname(s string) error {
	if len(s) > 255 || !hostnamePattern.MatchString(s) {
		return errors.New("not a valid hostname")
	}
	return nil
}

// validTime accepts an RFC 3339 full-time, such as 08:30:06Z or
// 08:30:06.283185+01:00.
func validTime(s string) error {
	if !rfc3339Separators(s) {
		return errors.New("not a valid RFC 3339 time")
	}
	if _, err := time.Parse(time.RFC3339, "1970-01-01T"+strings.ToUpper(s)); err != nil {
		return errors.New("not a valid RFC 3339 time")
	}
	return nil
}

// schemePrefix matches the scheme that an absolute URI starts with, as RFC 3986
// section 3.1 defines it: a letter, then letters, digits, "+", "-" or ".",
// followed by a colon. Anchoring on that grammar (rather than "any run of
// non-colon characters") keeps relative references that merely contain a colon,
// such as /api/v1/items:batchGet, //host:8080 or ?q=a:b, from passing as URIs.
var schemePrefix = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

func validURI(s string) error {
	if _, err := url.Parse(s); err != nil {
		return errors.New("not a valid URI")
	}
	if !schemePrefix.MatchString(s) {
		return errors.New("not a valid URI: missing scheme")
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return errors.New("not a valid URI: contains a space or control character")
		}
	}
	return nil
}

// validByte accepts standard or URL-safe base64, padded as RFC 4648 requires
// (the two alphabets kin-openapi's pattern allows), and rejects malformed
// padding or length. Go's decoder skips CR and LF, so a value with a line
// break inside would otherwise pass; kin-openapi's pattern rejects those, so
// they are rejected here before decoding.
func validByte(s string) error {
	if strings.ContainsAny(s, "\r\n") {
		return errors.New("not valid base64")
	}
	if _, err := base64.StdEncoding.DecodeString(s); err == nil {
		return nil
	}
	if _, err := base64.URLEncoding.DecodeString(s); err == nil {
		return nil
	}
	return errors.New("not valid base64")
}

// validDate accepts an RFC 3339 full-date such as 2024-02-29 and rejects
// dates that don't exist, such as 2024-02-30.
func validDate(s string) error {
	if _, err := time.Parse(time.DateOnly, s); err != nil {
		return errors.New("not a valid RFC 3339 date")
	}
	return nil
}

// validDateTime accepts an RFC 3339 date-time, such as
// 2024-01-02T03:04:05Z or 2024-01-02T03:04:05.5+05:30, and rejects
// impossible dates and times. RFC 3339 allows a lowercase "t" and "z", which
// Go's parser doesn't, so the value is uppercased first, as validTime does and
// as qri-io/jsonschema did.
func validDateTime(s string) error {
	if !rfc3339Separators(s) {
		return errors.New("not a valid RFC 3339 date-time")
	}
	if _, err := time.Parse(time.RFC3339, strings.ToUpper(s)); err != nil {
		return errors.New("not a valid RFC 3339 date-time")
	}
	return nil
}

// rfc3339Separators reports whether s is free of the comma that Go's time.Parse
// accepts before fractional seconds. RFC 3339 only allows a period there (and
// has no comma anywhere in its grammar), so 03:04:05,5 is rejected even though
// it parses.
func rfc3339Separators(s string) bool {
	return !strings.Contains(s, ",")
}
