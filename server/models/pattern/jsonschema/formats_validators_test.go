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
