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

func TestValidURIRejectsWhitespace(t *testing.T) {
	if err := validURI("http://x/a b"); err == nil {
		t.Error("validURI accepted a URI containing a space")
	}
	if err := validURI("http://x/ok"); err != nil {
		t.Errorf("validURI rejected a valid URI: %v", err)
	}
}
