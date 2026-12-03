package jsonschema

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
)

// formatValidators are the string formats checked in addition to the ones
// kin-openapi checks by default (byte, date and date-time).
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
	"ipv4":     openapi3.NewCallbackValidator(validIPv4),
	"ipv6":     openapi3.NewCallbackValidator(validIPv6),
	"hostname": openapi3.NewCallbackValidator(validHostname),
	"time":     openapi3.NewCallbackValidator(validTime),
	"uri":      openapi3.NewCallbackValidator(validURI),
}

func validIPv4(s string) error {
	if !strings.Contains(s, ".") || net.ParseIP(s) == nil {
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
	if _, err := time.Parse(time.RFC3339, "1970-01-01T"+strings.ToUpper(s)); err != nil {
		return errors.New("not a valid RFC 3339 time")
	}
	return nil
}

// schemePrefix matches the scheme that an absolute URI starts with.
var schemePrefix = regexp.MustCompile(`^[^:]+:`)

func validURI(s string) error {
	if _, err := url.Parse(s); err != nil {
		return errors.New("not a valid URI")
	}
	if !schemePrefix.MatchString(s) {
		return errors.New("not a valid URI: missing scheme")
	}
	return nil
}
