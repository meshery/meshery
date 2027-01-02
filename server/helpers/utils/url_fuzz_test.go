package utils

import (
	"net"
	"strings"
	"testing"
)

// FuzzValidateSafeURL checks the SSRF guard's core promise: whenever it accepts
// a URL, that URL really is safe to fetch - an http/https scheme, a non-empty
// host, and neither a restricted hostname nor a restricted IP literal. A nil
// error paired with a restricted target would be an SSRF bypass.
func FuzzValidateSafeURL(f *testing.F) {
	seeds := []string{
		"",
		"http://example.com",
		"https://example.com:8443/path?q=1",
		"http://127.0.0.1",
		"http://localhost",
		"http://169.254.169.254/latest/meta-data/",
		"http://metadata.google.internal",
		"http://[::1]",
		"http://[fe80::1%25eth0]",
		"https://100.64.0.1",
		"ftp://example.com",
		"http://",
		"http:// example.com",
		"HTTP://EXAMPLE.COM",
		"http://0177.0.0.1",
		"http://2130706433",
		"javascript:alert(1)",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, rawURL string) {
		parsed, err := ValidateSafeURL(rawURL)
		if err != nil {
			if parsed != nil {
				t.Fatalf("ValidateSafeURL(%q) returned a non-nil URL alongside error %v", rawURL, err)
			}
			return
		}
		if parsed == nil {
			t.Fatalf("ValidateSafeURL(%q) returned nil URL and nil error", rawURL)
		}

		scheme := strings.ToLower(parsed.Scheme)
		if scheme != "http" && scheme != "https" {
			t.Fatalf("ValidateSafeURL(%q) accepted unsupported scheme %q", rawURL, parsed.Scheme)
		}

		host := parsed.Hostname()
		if host == "" {
			t.Fatalf("ValidateSafeURL(%q) accepted an empty host", rawURL)
		}
		if IsRestrictedHost(host) {
			t.Fatalf("ValidateSafeURL(%q) accepted restricted host %q", rawURL, host)
		}

		// Mirror ValidateSafeURL's own zone-stripping before the IP check, so a
		// scoped literal such as fe80::1%eth0 cannot slip past it.
		ipHost := host
		if zone := strings.IndexByte(ipHost, '%'); zone >= 0 {
			ipHost = ipHost[:zone]
		}
		if ip := net.ParseIP(ipHost); ip != nil && IsRestrictedIP(ip) {
			t.Fatalf("ValidateSafeURL(%q) accepted restricted IP literal %q", rawURL, host)
		}
	})
}

// FuzzIsRestrictedHost exercises the hostname classifier on arbitrary input -
// malformed host:port pairs, IPv6 literals, trailing dots and unicode - to
// ensure it never panics.
func FuzzIsRestrictedHost(f *testing.F) {
	seeds := []string{
		"",
		" ",
		"localhost",
		"LocalHost",
		"localhost:9081",
		"foo.localhost",
		"metadata.google.internal",
		"metadata",
		"instance-data",
		"example.com.",
		"[::1]:80",
		"host:port:extra",
		"\u4f8b\u3048.\u30c6\u30b9\u30c8",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, host string) {
		_ = IsRestrictedHost(host)
	})
}

// FuzzSplitAndTrim checks that every field returned is non-empty, fully
// trimmed, and free of any delimiter rune.
func FuzzSplitAndTrim(f *testing.F) {
	f.Add("a,b,c", ",")
	f.Add("  a , b ,, c ", ",")
	f.Add("a;b,c", ",;")
	f.Add("", ",")
	f.Add("no-delims-here", "")
	f.Add("\t\n a \t", " \t\n")
	f.Add("a\u00a0b", " ")

	f.Fuzz(func(t *testing.T, s, delims string) {
		for _, field := range SplitAndTrim(s, delims) {
			if field == "" {
				t.Fatalf("SplitAndTrim(%q, %q) returned an empty field", s, delims)
			}
			if field != strings.TrimSpace(field) {
				t.Fatalf("SplitAndTrim(%q, %q) returned an untrimmed field %q", s, delims, field)
			}
			if delims != "" && strings.ContainsAny(field, delims) {
				t.Fatalf("SplitAndTrim(%q, %q) returned field %q containing a delimiter", s, delims, field)
			}
		}
	})
}
