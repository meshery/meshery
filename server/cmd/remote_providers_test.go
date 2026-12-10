package main

import (
	"bytes"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
	"github.com/sirupsen/logrus"
)

// Intent: every URL listed in PROVIDER_BASE_URLS stays registered and
// selectable, even when two share a host. The defect these pin deleted the
// earlier of two same-host URLs when the later one was registered.

func newRegistrationTestLogger(t *testing.T) logger.Handler {
	t.Helper()
	var logs bytes.Buffer
	log, err := logger.New("test", logger.Options{
		Format:      logger.SyslogLogFormat,
		LogLevel:    int(logrus.InfoLevel),
		Output:      &logs,
		ErrorOutput: &logs,
	})
	if err != nil {
		t.Fatalf("logger.New() failed with error: %v", err)
	}
	return log
}

// newListedRemote builds a remote provider the way main does for one
// PROVIDER_BASE_URLS entry, before its capabilities are probed.
func newListedRemote(providerURL string) *models.RemoteProvider {
	rp := &models.RemoteProvider{RemoteProviderURL: providerURL}
	rp.Initialize()
	return rp
}

// registerListed registers each URL in order, as main walks
// PROVIDER_BASE_URLS, beside the Local provider main registers first.
func registerListed(t *testing.T, urls ...string) (map[string]models.Provider, map[string]*models.RemoteProvider) {
	t.Helper()
	log := newRegistrationTestLogger(t)
	provs := map[string]models.Provider{models.LocalProviderName: &models.DefaultLocalProvider{}}
	byURL := map[string]*models.RemoteProvider{}
	for _, u := range urls {
		rp := newListedRemote(u)
		byURL[u] = rp
		if _, err := registerRemoteProvider(provs, rp, log); err != nil {
			t.Fatalf("registerRemoteProvider(%q) failed with error: %v", u, err)
		}
	}
	return provs, byURL
}

func TestRegisterRemoteProviderKeepsEveryURLOnASharedHost(t *testing.T) {
	a := "https://provider.invalid/a"
	b := "https://provider.invalid/b"
	c := "http://provider.invalid"
	provs, byURL := registerListed(t, a, b, c)

	// The last URL on the host keeps the host key, which a meshery-provider
	// cookie holding the host already routes to; each earlier one is keyed by
	// its full URL.
	want := map[string]models.Provider{
		models.LocalProviderName: provs[models.LocalProviderName],
		a:                        byURL[a],
		b:                        byURL[b],
		"provider.invalid":       byURL[c],
	}
	if len(provs) != len(want) {
		t.Fatalf("registered keys = %v, want %v", keysOf(provs), keysOf(want))
	}
	for key, p := range want {
		if provs[key] != p {
			t.Errorf("provs[%q] = %v, want the provider listed for it", key, providerURLOf(provs[key]))
		}
	}
}

// TestRegisterRemoteProviderSelectsEachURLOnASharedHost resolves each
// registration the two ways a person selects a provider: the chooser sends
// its key, and PROVIDER names its listed URL, after which only that provider
// stays registered.
func TestRegisterRemoteProviderSelectsEachURLOnASharedHost(t *testing.T) {
	a := "https://provider.invalid/a"
	b := "https://provider.invalid/b"
	for _, tc := range []struct {
		listed  string
		wantKey string
	}{
		{listed: a, wantKey: a},
		{listed: b, wantKey: "provider.invalid"},
	} {
		t.Run(tc.listed, func(t *testing.T) {
			provs, byURL := registerListed(t, a, b)

			if key, ok := models.ResolveProviderKey(tc.wantKey, provs); !ok || key != tc.wantKey {
				t.Errorf("ResolveProviderKey(%q) = %q, %v; want the chooser's key to resolve to itself", tc.wantKey, key, ok)
			}

			key, ok := models.ResolveProviderKey(tc.listed, provs)
			if !ok || key != tc.wantKey {
				t.Fatalf("ResolveProviderKey(%q) = %q, %v; want %q", tc.listed, key, ok, tc.wantKey)
			}
			models.RestrictToEnforcedProvider(provs, key)
			if len(provs) != 1 || provs[tc.wantKey] != byURL[tc.listed] {
				t.Errorf("after pinning PROVIDER=%q, registered = %v; want only %q", tc.listed, keysOf(provs), tc.listed)
			}
		})
	}
}

// TestRegisterRemoteProviderRegistersARepeatedURLOnce lists one provider
// twice, the second time with a trailing slash, which PROVIDER matching
// treats as the same URL. Moving the first listing to its full URL would put
// the same provider in the chooser twice.
func TestRegisterRemoteProviderRegistersARepeatedURLOnce(t *testing.T) {
	provs, _ := registerListed(t, "https://provider.invalid/a", "https://provider.invalid/a/")

	if _, ok := provs["provider.invalid"]; len(provs) != 2 || !ok {
		t.Errorf("registered = %v; want Local and one entry under %q", keysOf(provs), "provider.invalid")
	}
}

// TestRegisterRemoteProviderRejectsAURLWithoutAHost covers an entry with no
// scheme. It was registered under an empty key; PROVIDER naming it resolved
// to that key and was then read as unset, so a deployment meant to be pinned
// served the provider chooser with Local in it.
func TestRegisterRemoteProviderRejectsAURLWithoutAHost(t *testing.T) {
	log := newRegistrationTestLogger(t)
	provs := map[string]models.Provider{models.LocalProviderName: &models.DefaultLocalProvider{}}

	if _, err := registerRemoteProvider(provs, newListedRemote("provider.invalid"), log); err == nil {
		t.Errorf("registerRemoteProvider(%q) returned no error; want the entry rejected", "provider.invalid")
	}
	if len(provs) != 1 {
		t.Errorf("registered = %v; want only Local", keysOf(provs))
	}
	if key, ok := models.ResolveProviderKey("provider.invalid", provs); ok {
		t.Errorf("ResolveProviderKey(%q) = %q, true; want no match, so the server refuses to start", "provider.invalid", key)
	}
}

func keysOf(provs map[string]models.Provider) []string {
	keys := make([]string, 0, len(provs))
	for key := range provs {
		keys = append(keys, key)
	}
	return keys
}

func providerURLOf(p models.Provider) string {
	if p == nil {
		return "<none>"
	}
	return p.GetProviderURL()
}
