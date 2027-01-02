package proxy

import (
	"net/url"
	"strings"
	"testing"
)

func TestRedactURL(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"/api/system/version", "/api/system/version"},
		{"/api/x?page=2", "/api/x?page=2"},
		{"/token/store?token=secret", "/token/store?token=REDACTED"},
		{"/api/x?page=2&token=secret", "/api/x?page=2&token=REDACTED"},
		// url.Query drops these malformed pairs, which would hide the token
		// from a check on the parsed values.
		{"/token/store?token=secret;extra=1", "/token/store?REDACTED"},
		{"/token/store?token=secret%", "/token/store?REDACTED"},
	}
	for _, c := range cases {
		u, err := url.Parse(c.raw)
		if err != nil {
			t.Fatalf("parse %q: %v", c.raw, err)
		}
		got := redactURL(u)
		if got != c.want {
			t.Errorf("redactURL(%q) = %q, want %q", c.raw, got, c.want)
		}
		if strings.Contains(got, "secret") {
			t.Errorf("redactURL(%q) leaked the token: %q", c.raw, got)
		}
	}
}

// TestRedactURL_RawFragment covers request targets the way the server sees
// them: ParseRequestURI keeps a raw '#' and what follows in the path or query.
func TestRedactURL_RawFragment(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"/api/x?page=2#token=secret", "/api/x?page=2#REDACTED"},
		{"/api/x#token=secret", "/api/x#REDACTED"},
		{"/token/store?token=secret#x", "/token/store?token=REDACTED#REDACTED"},
		{"/api/x#a?token=secret", "/api/x?token=REDACTED#REDACTED"},
	}
	for _, c := range cases {
		u, err := url.ParseRequestURI(c.raw)
		if err != nil {
			t.Fatalf("parse %q: %v", c.raw, err)
		}
		got := redactURL(u)
		if got != c.want {
			t.Errorf("redactURL(%q) = %q, want %q", c.raw, got, c.want)
		}
		if strings.Contains(got, "secret") {
			t.Errorf("redactURL(%q) leaked the token: %q", c.raw, got)
		}
	}
}

func TestRedactTokens(t *testing.T) {
	cases := []struct{ in, want string }{
		{`failed to parse Location header "/next%zz?token=secret": invalid URL escape "%zz"`,
			`failed to parse Location header "/next%zz?REDACTED": invalid URL escape "%zz"`},
		// A percent-encoded parameter name is still masked.
		{`failed to parse Location header "/next%zz?%74oken=secret": invalid URL escape "%zz"`,
			`failed to parse Location header "/next%zz?REDACTED": invalid URL escape "%zz"`},
		// Apostrophes, escaped quotes and spaces inside the quoted query do
		// not end it early.
		{`failed to parse Location header "/next%zz?x='&token=secret": invalid URL escape "%zz"`,
			`failed to parse Location header "/next%zz?REDACTED": invalid URL escape "%zz"`},
		{`failed to parse Location header "/next%zz?x=\"&token=secret": invalid URL escape "%zz"`,
			`failed to parse Location header "/next%zz?REDACTED": invalid URL escape "%zz"`},
		{`failed to parse Location header "/next%zz?x= &token=secret": invalid URL escape "%zz"`,
			`failed to parse Location header "/next%zz?REDACTED": invalid URL escape "%zz"`},
		// A token in the fragment, with or without a query before it.
		{`failed to parse Location header "/next%zz#token=secret": invalid URL escape "%zz"`,
			`failed to parse Location header "/next%zz#REDACTED": invalid URL escape "%zz"`},
		{`failed to parse Location header "/next%zz?x=1#token=secret": invalid URL escape "%zz"`,
			`failed to parse Location header "/next%zz?REDACTED": invalid URL escape "%zz"`},
		{"dial tcp 127.0.0.1:1: connect: connection refused", "dial tcp 127.0.0.1:1: connect: connection refused"},
		{"/a?page=1&TOKEN=secret&x=1", "/a?REDACTED"},
	}
	for _, c := range cases {
		if got := redactTokens(c.in); got != c.want {
			t.Errorf("redactTokens(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
