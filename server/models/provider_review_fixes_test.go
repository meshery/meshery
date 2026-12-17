package models

import (
	"testing"
)

func TestEncodeDecodeProviderCookieValue(t *testing.T) {
	semicolonURL := "https://cloud.example.com/team;a"
	encoded := EncodeProviderCookieValue(semicolonURL)
	if encoded == semicolonURL {
		t.Fatalf("expected URL with semicolon to be encoded, got %q", encoded)
	}
	if got := DecodeProviderCookieValue(encoded); got != semicolonURL {
		t.Fatalf("DecodeProviderCookieValue(%q) = %q, want %q", encoded, got, semicolonURL)
	}

	hostOnly := "cloud.example.com"
	if got := EncodeProviderCookieValue(hostOnly); got != hostOnly {
		t.Fatalf("expected host-only key to remain unencoded, got %q", got)
	}
	if got := DecodeProviderCookieValue(hostOnly); got != hostOnly {
		t.Fatalf("expected host-only key to decode unchanged, got %q", got)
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
}
