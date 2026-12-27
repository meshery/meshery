package models

import (
	"sync"
	"testing"

	"github.com/meshery/meshkit/logger"
)

func TestDefaultLocalProviderPropertiesConcurrentAccess(t *testing.T) {
	log, err := logger.New("test", logger.Options{Format: logger.SyslogLogFormat})
	if err != nil {
		t.Fatal(err)
	}

	lp := &DefaultLocalProvider{Log: log}
	lp.Initialize()

	props := []ProviderProperties{
		{
			ProviderName:        "Local One",
			ProviderType:        LocalProviderType,
			PackageVersion:      "1.0.0",
			ProviderDescription: []string{"first"},
			Redirects:           map[string]string{"/a": "/b"},
		},
		{
			ProviderName:        "Local Two",
			ProviderType:        LocalProviderType,
			PackageVersion:      "2.0.0",
			ProviderDescription: []string{"second"},
			Redirects:           map[string]string{"/c": "/d"},
		},
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			lp.Initialize()
			_ = lp.InstallExtension("account", "", map[string]interface{}{"title": "Acc"})
			_ = lp.RemoveExtension("account", "Acc")
			lp.SetProviderProperties(props[i%len(props)])
		}
	}()

	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				_ = lp.Name()
				_ = lp.Description()
				_ = lp.GetProviderType()
				_ = lp.PackageLocation()
				snap := lp.GetProviderProperties()
				_ = snap.ProviderName
				_ = snap.Redirects["/a"]
			}
		}()
	}
	wg.Wait()
}

func TestDefaultLocalProviderPropertiesDefensiveCopy(t *testing.T) {
	lp := &DefaultLocalProvider{}
	link := true
	input := ProviderProperties{
		ProviderName:        "Local",
		ProviderDescription: []string{"original"},
		Capabilities:        Capabilities{{Feature: PersistMesheryPatterns, Endpoint: "/patterns"}},
		Redirects:           map[string]string{"/login": "/home"},
		Extensions: Extensions{
			Navigator: NavigatorExtensions{{Title: "Nav", Link: &link}},
			Account:   AccountExtensions{{Title: "Acc", Link: &link}},
		},
	}

	lp.SetProviderProperties(input)
	input.ProviderDescription[0] = "mutated-input"
	input.Capabilities[0].Endpoint = "/mutated"
	input.Redirects["/login"] = "/mutated"
	input.Extensions.Navigator[0].Title = "MutatedNav"
	*input.Extensions.Navigator[0].Link = false

	got := lp.GetProviderProperties()
	if got.ProviderDescription[0] != "original" || got.Capabilities[0].Endpoint != "/patterns" || got.Redirects["/login"] != "/home" {
		t.Fatalf("stored properties mutated via caller input: %+v", got)
	}
	if got.Extensions.Navigator[0].Title != "Nav" || !*got.Extensions.Navigator[0].Link {
		t.Fatalf("stored navigator extension mutated via caller input: %+v", got.Extensions.Navigator[0])
	}

	got.ProviderDescription[0] = "mutated-snapshot"
	got.Redirects["/login"] = "/mutated-snapshot"
	*got.Extensions.Account[0].Link = false

	again := lp.GetProviderProperties()
	if again.ProviderDescription[0] != "original" || again.Redirects["/login"] != "/home" || !*again.Extensions.Account[0].Link {
		t.Fatalf("stored properties mutated via returned snapshot: %+v", again)
	}
}
