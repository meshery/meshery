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
