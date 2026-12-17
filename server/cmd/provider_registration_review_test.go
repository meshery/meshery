package main

import (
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
	provs := map[string]models.Provider{}
	registerRemoteProviders(provs, []string{
		"https://cloud.example.com/team-a",
		"https://cloud.example.com/team-b",
	}, nil, log, "v1.0.0", "")
	if len(provs) != 2 {
		t.Fatalf("expected 2 providers, got %d", len(provs))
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
	}
}
