package main

import (
	"testing"

	"github.com/meshery/meshery/server/models"
)

func TestCheckGuestModeProviders(t *testing.T) {
	remote := &models.RemoteProvider{}
	local := &models.DefaultLocalProvider{}

	tests := []struct {
		name    string
		provs   map[string]models.Provider
		wantErr bool
	}{
		{"remote only", map[string]models.Provider{"cloud": remote}, false},
		{"no providers", map[string]models.Provider{}, false},
		{"local only", map[string]models.Provider{"Local": local}, true},
		{"chooser with local and remote", map[string]models.Provider{"Local": local, "cloud": remote}, true},
		{"local under another key", map[string]models.Provider{"other": local}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkGuestModeProviders(tt.provs)
			if (err != nil) != tt.wantErr {
				t.Fatalf("checkGuestModeProviders() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// Pinning PROVIDER drops Local from the map, which is what lets guest mode start.
func TestPinnedProviderPassesGuestModeCheck(t *testing.T) {
	provs := map[string]models.Provider{
		"Local": &models.DefaultLocalProvider{},
		"cloud": &models.RemoteProvider{},
	}
	if checkGuestModeProviders(provs) == nil {
		t.Fatal("a chooser with Local must be refused")
	}
	models.RestrictToEnforcedProvider(provs, "cloud")
	if err := checkGuestModeProviders(provs); err != nil {
		t.Fatalf("after pinning to a remote provider: %v", err)
	}
}
