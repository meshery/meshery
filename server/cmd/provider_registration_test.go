package main

import (
	"context"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/logger"
)

func TestRegisterRemoteProviders(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	tests := []struct {
		name         string
		urls         []string
		wantKeysURLs map[string]string
	}{
		{
			name: "distinct hosts register under their respective host keys",
			urls: []string{
				"https://cloud.meshery.io",
				"https://cloud.layer5.io",
			},
			wantKeysURLs: map[string]string{
				"cloud.meshery.io": "https://cloud.meshery.io",
				"cloud.layer5.io":  "https://cloud.layer5.io",
			},
		},
		{
			name: "same host with distinct paths preserves both providers without deleting earlier entry",
			urls: []string{
				"https://cloud.example.com/team-a",
				"https://cloud.example.com/team-b",
			},
			wantKeysURLs: map[string]string{
				"https://cloud.example.com/team-a": "https://cloud.example.com/team-a",
				"cloud.example.com":                "https://cloud.example.com/team-b",
			},
		},
		{
			name: "three URLs on same host preserve all three entries",
			urls: []string{
				"https://cloud.example.com/team-a",
				"https://cloud.example.com/team-b",
				"https://cloud.example.com/team-c",
			},
			wantKeysURLs: map[string]string{
				"https://cloud.example.com/team-a": "https://cloud.example.com/team-a",
				"https://cloud.example.com/team-b": "https://cloud.example.com/team-b",
				"cloud.example.com":                "https://cloud.example.com/team-c",
			},
		},
		{
			name: "duplicate identical URL deduplicates cleanly without self-deletion",
			urls: []string{
				"https://cloud.example.com/team-a",
				"https://cloud.example.com/team-a",
			},
			wantKeysURLs: map[string]string{
				"cloud.example.com": "https://cloud.example.com/team-a",
			},
		},
		{
			name: "non-consecutive duplicate URL after same-host collision is deduplicated",
			urls: []string{
				"https://cloud.example.com/team-a",
				"https://cloud.example.com/team-b",
				"https://cloud.example.com/team-a",
			},
			wantKeysURLs: map[string]string{
				"https://cloud.example.com/team-a": "https://cloud.example.com/team-a",
				"cloud.example.com":                "https://cloud.example.com/team-b",
			},
		},
		{
			name: "non-consecutive duplicate URL with trailing slash is deduplicated",
			urls: []string{
				"https://cloud.example.com/team-a",
				"https://cloud.example.com/team-b",
				"https://cloud.example.com/team-a/",
			},
			wantKeysURLs: map[string]string{
				"https://cloud.example.com/team-a": "https://cloud.example.com/team-a",
				"cloud.example.com":                "https://cloud.example.com/team-b",
			},
		},
		{
			name: "invalid URL is skipped while valid neighbors still register",
			urls: []string{
				"http://[::1]:namedport",
				"https://cloud.example.com/valid",
			},
			wantKeysURLs: map[string]string{
				"cloud.example.com": "https://cloud.example.com/valid",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provs := map[string]models.Provider{}
			registerRemoteProviders(
				provs,
				tc.urls,
				nil,
				log,
				"test-version",
				connections.MeshsyncDeploymentModeDefault,
			)

			if len(provs) != len(tc.wantKeysURLs) {
				t.Fatalf("registered provider count = %d, want %d (provs=%v)", len(provs), len(tc.wantKeysURLs), provs)
			}

			for wantKey, wantURL := range tc.wantKeysURLs {
				got, ok := provs[wantKey]
				if !ok {
					t.Errorf("missing expected provider key %q in provs=%v", wantKey, provs)
					continue
				}
				if got.GetProviderURL() != wantURL {
					t.Errorf("provs[%q].GetProviderURL() = %q, want %q", wantKey, got.GetProviderURL(), wantURL)
				}
			}

			tracker := models.NewProviderTracker(provs, log)
			snap := tracker.Snapshot()
			if len(snap) != len(tc.wantKeysURLs) {
				t.Fatalf("ProviderTracker snapshot size = %d, want %d", len(snap), len(tc.wantKeysURLs))
			}
		})
	}
}

func TestRegisterRemoteProviders_EnforcedProviderResolution(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	provs := map[string]models.Provider{}
	registerRemoteProviders(
		provs,
		[]string{
			"https://cloud.example.com/team-a",
			"https://cloud.example.com/team-b",
		},
		nil,
		log,
		"test-version",
		connections.MeshsyncDeploymentModeDefault,
	)

	resolvedKey, err := models.ResolveProviderKeyWithProbe(context.Background(), "https://cloud.example.com/team-a", provs)
	if err != nil {
		t.Fatalf("ResolveProviderKeyWithProbe failed for re-keyed provider URL: %v", err)
	}
	if resolvedKey != "https://cloud.example.com/team-a" {
		t.Fatalf("resolvedKey = %q, want %q", resolvedKey, "https://cloud.example.com/team-a")
	}

	models.RestrictToEnforcedProvider(provs, resolvedKey)
	if len(provs) != 1 || provs["https://cloud.example.com/team-a"] == nil {
		t.Fatalf("RestrictToEnforcedProvider left unexpected map: %v", provs)
	}
}

func TestRegisterRemoteProviders_NonConsecutiveDuplicateEnforcedResolution(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	provs := map[string]models.Provider{}
	registerRemoteProviders(
		provs,
		[]string{
			"https://cloud.example.com/team-a",
			"https://cloud.example.com/team-b",
			"https://cloud.example.com/team-a",
		},
		nil,
		log,
		"test-version",
		connections.MeshsyncDeploymentModeDefault,
	)

	for _, tc := range []struct {
		enforced string
		wantKey  string
	}{
		{enforced: "https://cloud.example.com/team-a", wantKey: "https://cloud.example.com/team-a"},
		{enforced: "https://cloud.example.com/team-a/", wantKey: "https://cloud.example.com/team-a"},
		{enforced: "https://cloud.example.com/team-b", wantKey: "cloud.example.com"},
	} {
		resolvedKey, err := models.ResolveProviderKeyWithProbe(context.Background(), tc.enforced, provs)
		if err != nil {
			t.Fatalf("ResolveProviderKeyWithProbe(%q) failed: %v", tc.enforced, err)
		}
		if resolvedKey != tc.wantKey {
			t.Fatalf("ResolveProviderKeyWithProbe(%q) = %q, want %q", tc.enforced, resolvedKey, tc.wantKey)
		}
	}
}

func TestRegisterRemoteProviders_DoesNotDeduplicateAgainstLocalProviderURL(t *testing.T) {
	log, err := logger.New("test", logger.Options{})
	if err != nil {
		t.Fatalf("failed to create test logger: %v", err)
	}

	local := &models.DefaultLocalProvider{ProviderBaseURL: "https://cloud.meshery.io"}
	local.Initialize()
	provs := map[string]models.Provider{
		local.Name(): local,
	}

	registerRemoteProviders(
		provs,
		[]string{"https://cloud.meshery.io"},
		nil,
		log,
		"test-version",
		connections.MeshsyncDeploymentModeDefault,
	)

	if len(provs) != 2 {
		t.Fatalf("registered provider count = %d, want 2 (provs=%v)", len(provs), provs)
	}
	if provs[local.Name()] != local {
		t.Fatalf("Local provider was overwritten or removed: %v", provs)
	}
	if got := provs["cloud.meshery.io"]; got == nil || got.GetProviderURL() != "https://cloud.meshery.io" {
		t.Fatalf("remote provider for cloud.meshery.io missing or unexpected: %v", got)
	}
}
