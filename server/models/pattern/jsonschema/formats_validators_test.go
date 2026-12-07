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
