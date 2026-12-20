package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
)

func TestNormalizeRemoteProviderURL_DefaultsAndStripping(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "https default port", in: "https://Cloud.Example.COM:443/team-a/", want: "https://cloud.example.com/team-a"},
		{name: "http default port", in: "http://Cloud.Example.COM:80/team-a/", want: "http://cloud.example.com/team-a"},
		{name: "query stripped", in: "https://cloud.example.com/team-a?foo=bar", want: "https://cloud.example.com/team-a"},
		{name: "bare trailing query", in: "https://cloud.example.com/team-a?", want: "https://cloud.example.com/team-a"},
		{name: "escaped trailing slash preserved", in: "https://cloud.example.com/team%2Fa%2F", want: "https://cloud.example.com/team%2Fa%2F"},
		{name: "literal trailing slash trimmed with escaped slash", in: "https://cloud.example.com/team%2Fa/", want: "https://cloud.example.com/team%2Fa"},
		{name: "fragment stripped", in: "https://cloud.example.com/team-a#section", want: "https://cloud.example.com/team-a"},
		{name: "non-default port kept", in: "https://cloud.example.com:8443/team-a/", want: "https://cloud.example.com:8443/team-a"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeRemoteProviderURL(tc.in); got != tc.want {
				t.Fatalf("normalizeRemoteProviderURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestRegisterRemoteProviders_SkipsRelativeURLs(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("logger.New: %v", err)
	}
	provs := map[string]models.Provider{}
	registerRemoteProviders(provs, []string{"cloud.example.com/team-a", "/relative/only"}, nil, log, "v1.0.0", "")
	if len(provs) != 0 {
		t.Fatalf("expected 0 providers registered for relative URLs, got %d: %v", len(provs), provs)
	}
}

func TestRegisterRemoteProviders_SameHostSessionIsolation(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("logger.New: %v", err)
	}
	cases := []struct {
		name string
		urls []string
	}{
		{
			name: "same host different paths",
			urls: []string{
				"https://cloud.example.com/team-a",
				"https://cloud.example.com/team-b",
			},
		},
		{
			name: "explicit default https port and implicit port",
			urls: []string{
				"https://cloud.example.com:443/team-a",
				"https://cloud.example.com/team-b",
			},
		},
		{
			name: "non-default port and default port on same hostname",
			urls: []string{
				"https://cloud.example.com:8443/team-a",
				"https://cloud.example.com/team-b",
			},
		},
		{
			name: "explicit default http port and case-differing host",
			urls: []string{
				"http://Cloud.Example.COM:80/team-a",
				"http://cloud.example.com/team-b",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provs := map[string]models.Provider{}
			registerRemoteProviders(provs, tc.urls, nil, log, "v1.0.0", "")
			if len(provs) != len(tc.urls) {
				t.Fatalf("expected %d providers, got %d", len(tc.urls), len(provs))
			}
			sessions := map[string]bool{}
			refs := map[string]bool{}
			for _, p := range provs {
				rp := p.(*models.RemoteProvider)
				if sessions[rp.SessionName] {
					t.Fatalf("duplicate SessionName %q", rp.SessionName)
				}
				if refs[rp.RefCookieName] {
					t.Fatalf("duplicate RefCookieName %q", rp.RefCookieName)
				}
				sessions[rp.SessionName] = true
				refs[rp.RefCookieName] = true

				rec := httptest.NewRecorder()
				http.SetCookie(rec, &http.Cookie{
					Name:  rp.RefCookieName,
					Value: "refval",
					Path:  "/",
				})
				resp := rec.Result()
				_ = resp.Body.Close()
				if len(resp.Cookies()) != 1 || resp.Cookies()[0].Name != rp.RefCookieName {
					t.Fatalf("net/http.SetCookie rejected RefCookieName %q: got cookies %v", rp.RefCookieName, resp.Cookies())
				}
			}
		})
	}
}

func TestRegisterRemoteProviders_NormalizesStoredURLAndEnforcedResolution(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatalf("logger.New: %v", err)
	}
	provs := map[string]models.Provider{}
	registerRemoteProviders(provs, []string{
		"https://Cloud.Example.COM:443/team-a?foo=bar#frag",
		"https://cloud.example.com/team-b",
		"https://cloud.example.com/team-a/",
	}, nil, log, "v1.0.0", "")

	if len(provs) != 2 {
		t.Fatalf("expected 2 deduplicated providers, got %d: %v", len(provs), provs)
	}
	rekeyed, ok := provs["https://cloud.example.com/team-a"].(*models.RemoteProvider)
	if !ok {
		t.Fatalf("expected normalized re-keyed provider at https://cloud.example.com/team-a, got %v", provs)
	}
	if rekeyed.RemoteProviderURL != "https://cloud.example.com/team-a" {
		t.Fatalf("RemoteProviderURL = %q, want %q", rekeyed.RemoteProviderURL, "https://cloud.example.com/team-a")
	}

	resolvedKey, err := models.ResolveProviderKeyWithProbe(context.Background(), "https://cloud.example.com:443/team-a/", provs)
	if err != nil {
		t.Fatalf("ResolveProviderKeyWithProbe failed: %v", err)
	}
	if resolvedKey != "https://cloud.example.com/team-a" {
		t.Fatalf("resolvedKey = %q, want %q", resolvedKey, "https://cloud.example.com/team-a")
	}
}
