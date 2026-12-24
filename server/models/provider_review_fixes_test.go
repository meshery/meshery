package models

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestEncodeDecodeProviderCookieValue(t *testing.T) {
	cases := []struct {
		name        string
		in          string
		wantEncoded string
	}{
		{
			name:        "url with semicolon",
			in:          "https://cloud.example.com/team;a",
			wantEncoded: "https%3A%2F%2Fcloud.example.com%2Fteam%3Ba",
		},
		{
			name:        "url with semicolon quote and backslash",
			in:          `https://cloud.example.com/team;a"b\c`,
			wantEncoded: "https%3A%2F%2Fcloud.example.com%2Fteam%3Ba%22b%5Cc",
		},
		{
			name:        "host-only key unchanged",
			in:          "cloud.example.com",
			wantEncoded: "cloud.example.com",
		},
		{
			name:        "plain key with percent escape",
			in:          "Foo%20Bar",
			wantEncoded: "Foo%2520Bar",
		},
		{
			name:        "ipv6 zone host-only key unchanged",
			in:          "[fe80::1%eth0]",
			wantEncoded: "[fe80::1%eth0]",
		},
		{
			name:        "ipv6 zone host and port key unchanged",
			in:          "[fe80::1%eth0]:8443",
			wantEncoded: "[fe80::1%eth0]:8443",
		},
		{
			name:        "ipv6 hex-prefixed zone key unchanged",
			in:          "[fe80::1%ab0]",
			wantEncoded: "[fe80::1%ab0]",
		},
		{
			name:        "ipv6 rfc6874 percent-25 zone key unchanged",
			in:          "[fe80::1%25eth0]",
			wantEncoded: "[fe80::1%25eth0]",
		},
		{
			name:        "ipv6 zone url still percent-encoded",
			in:          "https://[fe80::1%25eth0]/team-a",
			wantEncoded: "https%3A%2F%2F%5Bfe80%3A%3A1%2525eth0%5D%2Fteam-a",
		},
		{
			name:        "bracketed non-ipv6 key with percent still encoded",
			in:          "[not-ipv6%20host]",
			wantEncoded: "%5Bnot-ipv6%2520host%5D",
		},
		{
			name:        "ipv6 zone key with semicolon still encoded",
			in:          "[fe80::1%eth0];bad",
			wantEncoded: "%5Bfe80%3A%3A1%25eth0%5D%3Bbad",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			encoded := EncodeProviderCookieValue(tc.in)
			if encoded != tc.wantEncoded {
				t.Fatalf("EncodeProviderCookieValue(%q) = %q, want %q", tc.in, encoded, tc.wantEncoded)
			}

			rec := httptest.NewRecorder()
			http.SetCookie(rec, &http.Cookie{
				Name:     ProviderCookieName,
				Value:    encoded,
				Path:     "/",
				HttpOnly: true,
			})
			resp := rec.Result()
			t.Cleanup(func() { _ = resp.Body.Close() })

			cookies := resp.Cookies()
			if len(cookies) != 1 || cookies[0].Name != ProviderCookieName {
				t.Fatalf("expected single %s cookie from http.SetCookie, got %v", ProviderCookieName, cookies)
			}
			if cookies[0].Value != tc.wantEncoded {
				t.Fatalf("Set-Cookie value = %q, want %q", cookies[0].Value, tc.wantEncoded)
			}

			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.AddCookie(cookies[0])
			roundTripped, err := req.Cookie(ProviderCookieName)
			if err != nil {
				t.Fatalf("req.Cookie(%q): %v", ProviderCookieName, err)
			}
			if got := DecodeProviderCookieValue(roundTripped.Value); got != tc.in {
				t.Fatalf("DecodeProviderCookieValue(%q) = %q, want %q", roundTripped.Value, got, tc.in)
			}

			rp := &RemoteProvider{CookieDuration: time.Hour}
			rpRec := httptest.NewRecorder()
			rp.SetProviderCookie(rpRec, tc.in)
			rpResp := rpRec.Result()
			t.Cleanup(func() { _ = rpResp.Body.Close() })
			rpCookies := rpResp.Cookies()
			if len(rpCookies) != 1 || rpCookies[0].Value != tc.wantEncoded {
				t.Fatalf("RemoteProvider.SetProviderCookie emitted %v, want value %q", rpCookies, tc.wantEncoded)
			}
			if got := DecodeProviderCookieValue(rpCookies[0].Value); got != tc.in {
				t.Fatalf("DecodeProviderCookieValue(%q) = %q, want %q", rpCookies[0].Value, got, tc.in)
			}
		})
	}
}

func TestDecodeProviderCookieValue_IPv6ZoneAndLegacy(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "unencoded ipv6 zone", raw: "[fe80::1%eth0]", want: "[fe80::1%eth0]"},
		{name: "unencoded ipv6 hex zone", raw: "[fe80::1%ab0]", want: "[fe80::1%ab0]"},
		{name: "unencoded ipv6 rfc6874 zone", raw: "[fe80::1%25eth0]", want: "[fe80::1%25eth0]"},
		{name: "unencoded ipv6 zone with port", raw: "[fe80::1%ab0]:8443", want: "[fe80::1%ab0]:8443"},
		{name: "legacy percent-encoded ipv6 zone", raw: "%5Bfe80%3A%3A1%25eth0%5D", want: "[fe80::1%eth0]"},
		{name: "percent-encoded plain key", raw: "Foo%2520Bar", want: "Foo%20Bar"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DecodeProviderCookieValue(tc.raw); got != tc.want {
				t.Fatalf("DecodeProviderCookieValue(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestMatchProviderKeys_ExactConfiguredURLPrecedence(t *testing.T) {
	provs := map[string]Provider{
		"https://cloud.example.com/Team-A": &RemoteProvider{RemoteProviderURL: "https://cloud.example.com/Team-A"},
		"cloud.example.com":                &RemoteProvider{RemoteProviderURL: "https://cloud.example.com/team-a"},
	}
	keys := matchProviderKeys("https://cloud.example.com/team-a", provs)
	if len(keys) != 1 || keys[0] != "cloud.example.com" {
		t.Fatalf("matchProviderKeys returned %v, want [cloud.example.com]", keys)
	}
	keys = matchProviderKeys("https://cloud.example.com:443/team-a", provs)
	if len(keys) != 1 || keys[0] != "cloud.example.com" {
		t.Fatalf("matchProviderKeys with default port returned %v, want [cloud.example.com]", keys)
	}
}

func TestMatchProviderKeys_DefaultPortAndQueryNormalization(t *testing.T) {
	provs := map[string]Provider{
		"cloud.example.com": &RemoteProvider{RemoteProviderURL: "https://cloud.example.com/team-a"},
	}
	keys := matchProviderKeys("https://cloud.example.com:443/team-a?foo=bar#frag", provs)
	if len(keys) != 1 || keys[0] != "cloud.example.com" {
		t.Fatalf("matchProviderKeys returned %v, want [cloud.example.com]", keys)
	}
}

func TestMatchProviderKeys_NormalizesConfiguredAndCandidateURLs(t *testing.T) {
	provs := map[string]Provider{
		"upper": &RemoteProvider{RemoteProviderURL: "https://Cloud.Example.COM:443/Team-A/"},
		"lower": &RemoteProvider{RemoteProviderURL: "https://cloud.example.com:443/team-a?"},
		"http":  &RemoteProvider{RemoteProviderURL: "http://legacy.example.com:80/Team-B/"},
	}
	cases := []struct {
		candidate string
		wantKey   string
	}{
		{candidate: "https://cloud.example.com/team-a", wantKey: "lower"},
		{candidate: "https://cloud.example.com:443/Team-A?", wantKey: "upper"},
		{candidate: "http://legacy.example.com/Team-B", wantKey: "http"},
	}
	for _, tc := range cases {
		keys := matchProviderKeys(tc.candidate, provs)
		if len(keys) != 1 || keys[0] != tc.wantKey {
			t.Fatalf("matchProviderKeys(%q) returned %v, want [%s]", tc.candidate, keys, tc.wantKey)
		}
	}
}
