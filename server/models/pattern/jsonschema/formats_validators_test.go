package jsonschema

import "testing"

func TestValidIPv4RejectsIPv6Mapped(t *testing.T) {
	if err := validIPv4("::ffff:1.2.3.4"); err == nil {
		t.Error("validIPv4 accepted IPv6-mapped address ::ffff:1.2.3.4")
	}
	if err := validIPv4("1.2.3.4"); err != nil {
		t.Errorf("validIPv4 rejected a valid dotted-quad: %v", err)
	}
}

// Relative references have no scheme, so they are not URIs (RFC 3986 section 3),
// even when they contain a colon somewhere after the first character.
func TestValidURIRejectsRelativeReferences(t *testing.T) {
	for _, uri := range []string{
		"/etc/hosts:backup",
		"/api/v1/items:batchGet",
		"//example.com:8080/x",
		"?filter=a:b",
		"#section:2",
		"./config:prod",
		"../a/b:c",
		"relative/path",
		"example.com/path",
		"",
	} {
		err := validURI(uri)
		if err == nil {
			t.Errorf("validURI accepted a relative reference with no scheme: %q", uri)
			continue
		}
		if want := "not a valid URI: missing scheme"; err.Error() != want {
			t.Errorf("validURI(%q) = %q, want %q", uri, err, want)
		}
	}
}

// A scheme can't start with a digit, "-", "+" or ":", and can't contain an
// underscore. url.Parse also refuses these, so the scheme check has to run first
// for them to be reported as "missing scheme".
func TestValidURIRejectsInvalidSchemeStart(t *testing.T) {
	for _, uri := range []string{"1http://x", "-http://x", ":foo", "my_scheme://x", "+http://x"} {
		err := validURI(uri)
		if err == nil {
			t.Errorf("validURI accepted a value with an invalid scheme: %q", uri)
			continue
		}
		if want := "not a valid URI: missing scheme"; err.Error() != want {
			t.Errorf("validURI(%q) = %q, want %q", uri, err, want)
		}
	}
}

func TestValidURIAcceptsRFC3986Schemes(t *testing.T) {
	for _, uri := range []string{
		"http://x/ok",
		"https://example.com:8080/path?q=a:b#frag",
		"mailto:user@example.com",
		"urn:isbn:0451450523",
		"a:b",
		"git+ssh://host/repo",
		"coap.tcp://host/x",
		"x-custom-1://host",
		"HTTP://EXAMPLE.COM",
	} {
		if err := validURI(uri); err != nil {
			t.Errorf("validURI rejected a valid URI %q: %v", uri, err)
		}
	}
}

func TestValidURIRejectsWhitespaceAndControls(t *testing.T) {
	for _, uri := range []string{
		"http://x/a b",
		"http://x/a\u00a0b",
		"http://x/a\u0085b",
		"http://x/a\u007fb",
	} {
		if err := validURI(uri); err == nil {
			t.Errorf("validURI accepted a URI containing whitespace or a control character: %q", uri)
		}
	}
	if err := validURI("http://x/ok"); err != nil {
		t.Errorf("validURI rejected a valid URI: %v", err)
	}
}

func TestValidURIRejectsMissingOrInvalidScheme(t *testing.T) {
	for _, invalid := range []string{
		"/etc/hosts:backup",
		"/api/v1/items:batchGet",
		"//example.com:8080/x",
		"?filter=a:b",
		"#section:2",
		"./config:prod",
		"../a/b:c",
		"1http://example.com",
		"+http://example.com",
		"relative/path",
		"",
	} {
		if err := validURI(invalid); err == nil {
			t.Errorf("validURI accepted scheme-less or invalid-scheme value %q", invalid)
		}
	}

	for _, valid := range []string{
		"http://x/ok",
		"https://example.com/path?a=1#frag",
		"git+ssh://git@github.com/meshery/meshery.git",
		"urn:isbn:0451450523",
		"custom.scheme-1+v2://host",
	} {
		if err := validURI(valid); err != nil {
			t.Errorf("validURI rejected valid URI %q: %v", valid, err)
		}
	}
}
