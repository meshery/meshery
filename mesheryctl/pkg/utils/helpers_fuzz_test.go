package utils

import (
	"net/url"
	"testing"
)

// FuzzValidateURL checks that whenever ValidateURL accepts a string, it is in
// fact an absolute http/https URL with a host - the properties the function
// promises its callers.
func FuzzValidateURL(f *testing.F) {
	seeds := []string{
		"",
		"http://localhost:9081",
		"https://meshery.io",
		"https://meshery.io/api/system/version",
		"localhost:9081",
		"ftp://example.com",
		"http://",
		"://noscheme",
		"http://\u4f8b\u3048.\u30c6\u30b9\u30c8",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, rawURL string) {
		if err := ValidateURL(rawURL); err != nil {
			return
		}
		parsed, err := url.ParseRequestURI(rawURL)
		if err != nil {
			t.Fatalf("ValidateURL(%q) accepted a URL that url.ParseRequestURI rejects: %v", rawURL, err)
		}
		if parsed.Hostname() == "" {
			t.Fatalf("ValidateURL(%q) accepted a URL with no host", rawURL)
		}
		if parsed.Scheme != "http" && parsed.Scheme != "https" {
			t.Fatalf("ValidateURL(%q) accepted unsupported scheme %q", rawURL, parsed.Scheme)
		}
	})
}
