package models

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/meshery/meshery/mesheryctl/pkg/constants"
	meshkiterrors "github.com/meshery/meshkit/errors"
	"github.com/spf13/viper"
)

// TestRestrictedAccessJSONTagCanonicalSpelling pins the wire-side spelling
// of RestrictedAccess.IsMesheryUIRestricted to the canonical post-flip
// `isMesheryUIRestricted` (uppercase UI). Meshery Cloud emits this exact
// key on the /{version}/capabilities response; the legacy lowercase-Ui tag
// silently dropped that value and left the playground/restricted-UI gate
// stuck at false, which presented as a cloud.meshery.io ⇄ localhost:9081
// redirect loop on enforced-provider hosts. Guarding the tag here means a
// future tag refactor can't reintroduce that class of bug without flipping
// this assertion as well.
func TestRestrictedAccessJSONTagCanonicalSpelling(t *testing.T) {
	const payload = `{"isMesheryUIRestricted": true, "allowedComponents": {}}`

	var ra RestrictedAccess
	if err := json.Unmarshal([]byte(payload), &ra); err != nil {
		t.Fatalf("unmarshal canonical payload: %v", err)
	}
	if !ra.IsMesheryUIRestricted {
		t.Fatalf("IsMesheryUIRestricted = false; want true — JSON tag must be `isMesheryUIRestricted` (uppercase UI) to match the cloud emitter")
	}

	out, err := json.Marshal(ra)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(out, &raw); err != nil {
		t.Fatalf("re-unmarshal: %v", err)
	}
	if _, ok := raw["isMesheryUIRestricted"]; !ok {
		t.Fatalf("server output missing canonical key `isMesheryUIRestricted`; got keys: %v", keys(raw))
	}
	if _, ok := raw["isMesheryUiRestricted"]; ok {
		t.Fatalf("server output emitted legacy key `isMesheryUiRestricted`; tag must be canonical only")
	}
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestResolveProviderKey_IgnoresTypedNilProviders(t *testing.T) {
	var typedNil *RemoteProvider
	providers := map[string]Provider{"Meshery": typedNil}

	if key, ok := ResolveProviderKey("Meshery", providers); ok {
		t.Errorf("ResolveProviderKey with typed-nil exact match = (%q, true), want no match", key)
	}

	if key, ok := ResolveProviderKey("https://provider.invalid", providers); ok {
		t.Errorf("ResolveProviderKey with typed-nil fallback candidate = (%q, true), want no match", key)
	}
}

// TestResolveProviderKeyWithProbe_ResolvesCanonicalRemoteName protects the
// enforced-provider boot path: remotes register under their URL host first,
// then publish their canonical providerName from /capabilities. A configured
// PROVIDER=Meshery must still resolve to that remote before the chooser can
// render.
func TestResolveProviderKeyWithProbe_ResolvesCanonicalRemoteName(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"providerName":"Meshery","providerType":"remote","capabilities":[]}`))
	}))
	defer server.Close()

	remote := newTestRemoteProvider(t, server.URL)
	remote.Initialize()

	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}

	providers := map[string]Provider{parsed.Host: remote}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	key, err := ResolveProviderKeyWithProbe(ctx, "Meshery", providers)
	if err != nil {
		t.Fatalf("ResolveProviderKeyWithProbe did not resolve canonical remote provider name: %v", err)
	}
	if key != parsed.Host {
		t.Fatalf("resolved key = %q, want %q", key, parsed.Host)
	}
	// Succeeds because VerifyAvailability updated the provider's stored
	// ProviderProperties as a side effect of the probe above, so the plain
	// (probe-less) resolver can now map "Meshery" to the remote's host key.
	if resolvedKey, ok := ResolveProviderKey("Meshery", providers); !ok || resolvedKey != parsed.Host {
		t.Fatalf("ResolveProviderKey after probe = (%q, %v), want (%q, true)", resolvedKey, ok, parsed.Host)
	}
}

// UnregisteredEnforcedProviderRemedy tells operators to set PROVIDER to a URL
// listed in PROVIDER_BASE_URLS because that form resolves without contacting the
// provider. Nothing answers for these remotes, and ResolveProviderKey never
// probes, so only the address match can resolve them.
func TestResolveProviderKey_ResolvesUnprobedRemoteByURL(t *testing.T) {
	first := newTestRemoteProvider(t, "https://provider-a.invalid")
	first.Initialize()
	second := newTestRemoteProvider(t, "https://provider-b.invalid")
	second.Initialize()
	providers := map[string]Provider{"provider-a.invalid": first, "provider-b.invalid": second}

	for _, pinned := range []string{"https://provider-b.invalid", "https://provider-b.invalid/"} {
		if key, ok := ResolveProviderKey(pinned, providers); !ok || key != "provider-b.invalid" {
			t.Errorf("ResolveProviderKey(%q) = (%q, %v), want (%q, true)", pinned, key, ok, "provider-b.invalid")
		}
	}
}

// UnregisteredEnforcedProviderRemedy tells operators that a published name also
// resolves from PROVIDER_CAPABILITIES_FILEPATH. Nothing answers for this remote,
// so only the file can supply the name.
func TestResolveProviderKeyWithProbe_ResolvesNameFromCapabilitiesFile(t *testing.T) {
	capabilities := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(capabilities, []byte(`{"providerName":"Meshery","providerType":"remote","capabilities":[]}`), 0o600); err != nil {
		t.Fatalf("write capabilities file: %v", err)
	}
	viper.Set(PROVIDER_CAPABILITIES_FILEPATH_ENV, capabilities)
	t.Cleanup(func() { viper.Set(PROVIDER_CAPABILITIES_FILEPATH_ENV, "") })

	remote := newTestRemoteProvider(t, "https://provider-a.invalid")
	remote.Initialize()
	providers := map[string]Provider{"provider-a.invalid": remote}

	if key, err := ResolveProviderKeyWithProbe(context.Background(), "Meshery", providers); err != nil || key != "provider-a.invalid" {
		t.Fatalf("ResolveProviderKeyWithProbe = (%q, %v), want (%q, nil)", key, err, "provider-a.invalid")
	}
}

// Every remote listed in PROVIDER_BASE_URLS loads the one capabilities file, so
// they all publish its providerName and the name identifies none of them.
// Pinning whichever probe answered first sent logins to a host the operator
// never chose, so the boot refuses and names every remote that shares the name.
func TestResolveProviderKeyWithProbe_RefusesNameEveryListedRemoteLoadsFromCapabilitiesFile(t *testing.T) {
	capabilities := filepath.Join(t.TempDir(), "capabilities.json")
	if err := os.WriteFile(capabilities, []byte(`{"providerName":"Meshery","providerType":"remote","capabilities":[]}`), 0o600); err != nil {
		t.Fatalf("write capabilities file: %v", err)
	}
	viper.Set(PROVIDER_CAPABILITIES_FILEPATH_ENV, capabilities)
	t.Cleanup(func() { viper.Set(PROVIDER_CAPABILITIES_FILEPATH_ENV, "") })

	listed := []string{"https://provider-a.invalid", "https://provider-b.invalid", "https://provider-c.invalid"}
	providers := map[string]Provider{}
	for _, baseURL := range listed {
		remote := newTestRemoteProvider(t, baseURL)
		remote.Initialize()
		providers[strings.TrimPrefix(baseURL, "https://")] = remote
	}

	key, err := ResolveProviderKeyWithProbe(context.Background(), "Meshery", providers)
	if err == nil {
		t.Fatalf("ResolveProviderKeyWithProbe pinned %q; want a refusal naming every listed remote", key)
	}
	if code := meshkiterrors.GetCode(err); code != ErrAmbiguousEnforcedProviderCode {
		t.Fatalf("error code = %q, want %q (%v)", code, ErrAmbiguousEnforcedProviderCode, err)
	}
	for _, baseURL := range listed {
		if !strings.Contains(err.Error(), baseURL) {
			t.Errorf("refusal does not name %s: %v", baseURL, err)
		}
	}
}

// Request-path form of the same rule: a provider chooser link carrying
// ?provider=Meshery must not route to whichever same-named remote map iteration
// reaches first. Each remote stays reachable by its base URL.
func TestResolveProviderKey_RefusesNameTwoRemotesPublish(t *testing.T) {
	providers := map[string]Provider{}
	for _, baseURL := range []string{"https://provider-a.invalid", "https://provider-b.invalid"} {
		remote := newTestRemoteProvider(t, baseURL)
		remote.SetProviderProperties(ProviderProperties{
			ProviderName: "Meshery",
			ProviderType: RemoteProviderType,
			ProviderURL:  baseURL,
		})
		providers[strings.TrimPrefix(baseURL, "https://")] = remote
	}

	if key, ok := ResolveProviderKey("Meshery", providers); ok {
		t.Fatalf("ResolveProviderKey(%q) = (%q, true), want no match", "Meshery", key)
	}
	if key, ok := ResolveProviderKey("https://provider-b.invalid", providers); !ok || key != "provider-b.invalid" {
		t.Fatalf("ResolveProviderKey(%q) = (%q, %v), want (%q, true)", "https://provider-b.invalid", key, ok, "provider-b.invalid")
	}
}

// The server registers Local with the primary remote's URL as its base URL, and
// the docs tell operators that setting PROVIDER to a listed URL or its host pins
// that remote. Local must not answer to that address, or
// PROVIDER=https://cloud.meshery.io names two registrations and the boot refuses
// to start. The map is keyed the way the server keys it before any capabilities
// load, and both resolvers must agree.
func TestResolveProviderKey_PrimaryURLPinsTheRemoteNotLocal(t *testing.T) {
	local := &DefaultLocalProvider{ProviderBaseURL: PrimaryProviderURL}
	local.Initialize()
	remote := newTestRemoteProvider(t, PrimaryProviderURL)
	remote.Initialize()
	providers := map[string]Provider{local.Name(): local, remote.Name(): remote}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, tc := range []struct{ provider, want string }{
		{PrimaryProviderURL, "cloud.meshery.io"},
		{PrimaryProviderURL + "/", "cloud.meshery.io"},
		{"cloud.meshery.io", "cloud.meshery.io"},
		// Not a map key, so it reaches the address comparison Local used to
		// answer to instead of the exact-key lookup.
		{"Cloud.Meshery.IO", "cloud.meshery.io"},
		{LocalProviderName, LocalProviderName},
		{LocalProviderLegacyAlias, LocalProviderName},
	} {
		if key, err := ResolveProviderKeyWithProbe(ctx, tc.provider, providers); err != nil || key != tc.want {
			t.Errorf("ResolveProviderKeyWithProbe(%q) = (%q, %v), want %q", tc.provider, key, err, tc.want)
		}
		if key, ok := ResolveProviderKey(tc.provider, providers); !ok || key != tc.want {
			t.Errorf("ResolveProviderKey(%q) = (%q, %v), want (%q, true)", tc.provider, key, ok, tc.want)
		}
	}

	// With no remote listed at that address, pinning Local instead would give
	// the operator the opposite of the remote they asked for.
	localOnly := map[string]Provider{local.Name(): local}
	for _, pinned := range []string{PrimaryProviderURL, "cloud.meshery.io"} {
		if key, err := ResolveProviderKeyWithProbe(ctx, pinned, localOnly); meshkiterrors.GetCode(err) != ErrUnregisteredEnforcedProviderCode {
			t.Errorf("ResolveProviderKeyWithProbe(%q) with only Local = (%q, %v), want error %s", pinned, key, err, ErrUnregisteredEnforcedProviderCode)
		}
		if key, ok := ResolveProviderKey(pinned, localOnly); ok {
			t.Errorf("ResolveProviderKey(%q) with only Local = (%q, true), want no match", pinned, key)
		}
	}
}

// A listed remote that is down at startup must not stop a name-valued PROVIDER
// from pinning the remote that answers and publishes the name, the behavior
// chosen in review over refusing whenever any listed remote is unreachable. A
// pinned provider is the deployment's only identity system, so a name that no
// remote answering at startup publishes, whether misspelled or published only
// by the remote that is down, must refuse the boot rather than pin Local or
// any other provider.
func TestResolveProviderKeyWithProbe_NameIsMatchedAmongRemotesThatAnswer(t *testing.T) {
	reachable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"providerName":"Meshery","providerType":"remote","capabilities":[]}`))
	}))
	t.Cleanup(reachable.Close)
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	reachableKey := strings.TrimPrefix(reachable.URL, "http://")
	downKey := strings.TrimPrefix(down.URL, "http://")

	local := &DefaultLocalProvider{ProviderBaseURL: PrimaryProviderURL}
	local.Initialize()
	remotes := map[string]Provider{}
	for key, url := range map[string]string{reachableKey: reachable.URL, downKey: down.URL} {
		remote := newTestRemoteProvider(t, url)
		remote.Initialize()
		remotes[key] = remote
	}
	registered := func(keys ...string) map[string]Provider {
		providers := map[string]Provider{local.Name(): local}
		for _, key := range keys {
			providers[key] = remotes[key]
		}
		return providers
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if key, err := ResolveProviderKeyWithProbe(ctx, "Meshery", registered(reachableKey, downKey)); err != nil || key != reachableKey {
		t.Errorf("ResolveProviderKeyWithProbe(%q) with one remote down = (%q, %v), want (%q, nil)", "Meshery", key, err, reachableKey)
	}
	for _, tc := range []struct {
		name, provider string
		providers      map[string]Provider
	}{
		{"name published only by the remote that is down", "Meshery", registered(downKey)},
		{"misspelled name", "Mesehry", registered(reachableKey)},
	} {
		if key, err := ResolveProviderKeyWithProbe(ctx, tc.provider, tc.providers); meshkiterrors.GetCode(err) != ErrUnregisteredEnforcedProviderCode {
			t.Errorf("%s: ResolveProviderKeyWithProbe(%q) = (%q, %v), want error %s", tc.name, tc.provider, key, err, ErrUnregisteredEnforcedProviderCode)
		}
	}
}

func TestRestrictToEnforcedProvider(t *testing.T) {
	local := &DefaultLocalProvider{}
	local.Initialize()
	remote := &RemoteProvider{RemoteProviderURL: "https://cloud.meshery.io"}
	remote.Initialize()
	remote.SetProviderProperties(ProviderProperties{
		ProviderName: "Meshery",
		ProviderType: RemoteProviderType,
		ProviderURL:  remote.RemoteProviderURL,
	})

	t.Run("empty key is a no-op", func(t *testing.T) {
		provs := map[string]Provider{LocalProviderName: local, "Meshery": remote}
		RestrictToEnforcedProvider(provs, "")
		if len(provs) != 2 {
			t.Fatalf("len = %d, want 2", len(provs))
		}
	})

	t.Run("unknown key is a no-op", func(t *testing.T) {
		provs := map[string]Provider{LocalProviderName: local, "Meshery": remote}
		RestrictToEnforcedProvider(provs, "DoesNotExist")
		if len(provs) != 2 {
			t.Fatalf("len = %d, want 2", len(provs))
		}
	})

	t.Run("remote pin drops Local and other remotes", func(t *testing.T) {
		other := &RemoteProvider{RemoteProviderURL: "https://cloud.layer5.io"}
		other.Initialize()
		provs := map[string]Provider{
			LocalProviderName: local,
			"Meshery":         remote,
			"Layer5":          other,
		}
		RestrictToEnforcedProvider(provs, "Meshery")
		if len(provs) != 1 {
			t.Fatalf("len = %d, want 1; keys %v", len(provs), providerMapKeys(provs))
		}
		if _, ok := provs["Meshery"]; !ok {
			t.Fatal("expected Meshery to remain")
		}
		if _, ok := provs[LocalProviderName]; ok {
			t.Fatal("Local must not remain when a remote is pinned")
		}
	})
}

func providerMapKeys(m map[string]Provider) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// A remote's capabilities can advertise a providerUrl other than the base URL
// it was registered from, and two listed hosts fronting one provider advertise
// the same one. The refusal must name the base URLs the operator listed, since
// those are what PROVIDER or PROVIDER_BASE_URLS can be set to.
func TestResolveProviderKeyWithProbe_RefusalNamesListedBaseURLs(t *testing.T) {
	listed := []string{"https://provider-a.invalid", "https://provider-b.invalid"}
	providers := map[string]Provider{}
	for _, baseURL := range listed {
		remote := newTestRemoteProvider(t, baseURL)
		remote.SetProviderProperties(ProviderProperties{
			ProviderName: "Meshery",
			ProviderType: RemoteProviderType,
			ProviderURL:  "https://cloud.layer5.io",
		})
		providers[strings.TrimPrefix(baseURL, "https://")] = remote
	}

	key, err := ResolveProviderKeyWithProbe(context.Background(), "Meshery", providers)
	if err == nil {
		t.Fatalf("ResolveProviderKeyWithProbe pinned %q; want a refusal naming every listed remote", key)
	}
	for _, baseURL := range listed {
		if !strings.Contains(err.Error(), baseURL) {
			t.Errorf("refusal does not name listed base URL %s: %v", baseURL, err)
		}
	}
}

// The remedy is a string literal so the error reference can export it, which
// means the compiler no longer ties the variable names in it to the ones the
// server reads. It once named PROVIDERS, a variable the server never read.
func TestUnregisteredEnforcedProviderRemedy_NamesTheVariablesTheServerReads(t *testing.T) {
	remedy := meshkiterrors.GetRemedy(ErrUnregisteredEnforcedProvider("acme-cloud"))
	for _, name := range []string{constants.ProviderURLsENV, constants.ProviderENV, PROVIDER_CAPABILITIES_FILEPATH_ENV} {
		if !regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(remedy) {
			t.Errorf("remedy does not name %s: %q", name, remedy)
		}
	}
	if UnregisteredEnforcedProviderRemedy != remedy {
		t.Errorf("UnregisteredEnforcedProviderRemedy = %q, want the boot refusal's remedy %q", UnregisteredEnforcedProviderRemedy, remedy)
	}
}

// Two remotes that advertise the same providerUrl are not told apart by that
// URL or its host, so addressing them by it must not pin whichever one map
// iteration reaches first. Their configured base URLs still name one each.
func TestResolveProviderKey_SharedAdvertisedURLIsAmbiguous(t *testing.T) {
	listed := []string{"https://provider-a.invalid", "https://provider-b.invalid"}
	providers := map[string]Provider{}
	for _, baseURL := range listed {
		remote := newTestRemoteProvider(t, baseURL)
		remote.SetProviderProperties(ProviderProperties{
			ProviderName: "Meshery",
			ProviderType: RemoteProviderType,
			ProviderURL:  "https://cloud.layer5.io",
		})
		providers[strings.TrimPrefix(baseURL, "https://")] = remote
	}

	for _, shared := range []string{"https://cloud.layer5.io", "cloud.layer5.io"} {
		if key, ok := ResolveProviderKey(shared, providers); ok {
			t.Errorf("ResolveProviderKey(%q) pinned %q; want no match for a URL two remotes advertise", shared, key)
		}
	}
	for _, baseURL := range listed {
		want := strings.TrimPrefix(baseURL, "https://")
		if key, ok := ResolveProviderKey(baseURL, providers); !ok || key != want {
			t.Errorf("ResolveProviderKey(%q) = %q, %v; want %q", baseURL, key, ok, want)
		}
	}
}

// A remote can advertise a providerUrl that is another remote's configured
// base URL. The configured base URL is what the operator listed and wrote in
// PROVIDER or a chooser link, so it selects that remote rather than making the
// two ambiguous.
func TestResolveProviderKey_ConfiguredURLWinsOverAdvertisedURL(t *testing.T) {
	providers := map[string]Provider{}
	for _, baseURL := range []string{"https://provider-a.invalid", "https://provider-b.invalid"} {
		remote := newTestRemoteProvider(t, baseURL)
		remote.SetProviderProperties(ProviderProperties{
			ProviderName: "Meshery",
			ProviderType: RemoteProviderType,
			ProviderURL:  "https://provider-b.invalid",
		})
		providers[strings.TrimPrefix(baseURL, "https://")] = remote
	}

	if key, ok := ResolveProviderKey("https://provider-b.invalid", providers); !ok || key != "provider-b.invalid" {
		t.Fatalf("ResolveProviderKey(%q) = (%q, %v), want (%q, true)", "https://provider-b.invalid", key, ok, "provider-b.invalid")
	}
}

// The boot probe must rank what it learns the way the cached match does, or a
// PROVIDER that resolves to one remote at request time stops the boot as
// ambiguous. Here one remote advertises the URL https://cloud.layer5.io and
// another, self-hosted, publishes that host as its providerName; an address
// outranks a name in both paths.
func TestResolveProviderKeyWithProbe_AdvertisedURLOutranksNameAsCachedMatchDoes(t *testing.T) {
	serve := func(capabilities string) *httptest.Server {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(capabilities))
		}))
		t.Cleanup(server.Close)
		return server
	}
	advertising := serve(`{"providerName":"Meshery","providerType":"remote","providerUrl":"https://cloud.layer5.io","capabilities":[]}`)
	naming := serve(`{"providerName":"cloud.layer5.io","providerType":"remote","capabilities":[]}`)

	providers := map[string]Provider{}
	for _, server := range []*httptest.Server{advertising, naming} {
		remote := newTestRemoteProvider(t, server.URL)
		remote.Initialize()
		providers[strings.TrimPrefix(server.URL, "http://")] = remote
	}
	want := strings.TrimPrefix(advertising.URL, "http://")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	key, err := ResolveProviderKeyWithProbe(ctx, "cloud.layer5.io", providers)
	if err != nil || key != want {
		t.Fatalf("ResolveProviderKeyWithProbe = (%q, %v), want (%q, nil)", key, err, want)
	}
	if cached, ok := ResolveProviderKey("cloud.layer5.io", providers); !ok || cached != want {
		t.Fatalf("ResolveProviderKey after the probe = (%q, %v), want (%q, true)", cached, ok, want)
	}
}
