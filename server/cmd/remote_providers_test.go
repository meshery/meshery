package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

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
	// Host names ignore letter case, so these three share one host.
	a := "https://Provider.invalid/a"
	b := "https://provider.invalid/b"
	c := "http://PROVIDER.INVALID"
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

// TestRegisterRemoteProviderGivesTheHostToTheLastListing lists a URL again
// after another on its host. The last entry of PROVIDER_BASE_URLS has always
// held the host key, so a meshery-provider cookie holding the host must keep
// reaching it.
func TestRegisterRemoteProviderGivesTheHostToTheLastListing(t *testing.T) {
	a := "https://provider.invalid/a"
	b := "https://provider.invalid/b"
	provs, _ := registerListed(t, a, b, a)

	want := map[string]string{"provider.invalid": a, b: b}
	if len(provs) != len(want)+1 {
		t.Fatalf("registered keys = %v; want Local and %v", keysOf(provs), want)
	}
	for key, url := range want {
		if got := providerURLOf(provs[key]); got != url {
			t.Errorf("provs[%q] = %q, want %q", key, got, url)
		}
	}
}

// TestRegisterRemoteProviderKeySurvivesTheCookie covers keys holding bytes
// http.SetCookie drops from a value: an earlier URL on a shared host, keyed by
// its URL, whose path holds them, and a host outside ASCII, which keys both
// URLs on it. The provider chosen is the one the meshery-provider cookie
// carries back on the next request.
func TestRegisterRemoteProviderKeySurvivesTheCookie(t *testing.T) {
	for _, listed := range [][]string{
		{"https://provider.invalid/a;b", "https://provider.invalid/later"},
		{`https://provider.invalid/a"b`, "https://provider.invalid/later"},
		{`https://provider.invalid/a\b`, "https://provider.invalid/later"},
		{"https://provider.invalid/équipe", "https://provider.invalid/later"},
		{"https://éxample.invalid/a", "https://éxample.invalid/b"},
	} {
		t.Run(listed[0], func(t *testing.T) {
			provs, byURL := registerListed(t, listed...)

			for _, providerURL := range listed {
				chosen, ok := models.ResolveProviderKey(providerURL, provs)
				if !ok || provs[chosen] != byURL[providerURL] {
					t.Fatalf("ResolveProviderKey(%q) = %q, %v; want the key of that URL", providerURL, chosen, ok)
				}
				response := httptest.NewRecorder()
				http.SetCookie(response, &http.Cookie{Name: "meshery-provider", Value: chosen})
				request := httptest.NewRequest(http.MethodGet, "/", nil)
				for _, cookie := range response.Result().Cookies() {
					request.AddCookie(cookie)
				}
				sent, err := request.Cookie("meshery-provider")
				if err != nil {
					t.Fatalf("request.Cookie() failed with error: %v", err)
				}

				if key, ok := models.ResolveProviderKey(sent.Value, provs); !ok || provs[key] != byURL[providerURL] {
					t.Errorf("cookie %q resolved to %q, %v; want the provider at %q", sent.Value, key, ok, providerURL)
				}
			}
		})
	}
}

// TestRegisterRemoteProviderPinsTheHostHolderInAnyLetterCase names the shared
// host as PROVIDER may, in capitals. Every remote on a host also carries that
// host as its name until probed, so the choice must not follow map order,
// which Go varies between lookups.
func TestRegisterRemoteProviderPinsTheHostHolderInAnyLetterCase(t *testing.T) {
	provs, _ := registerListed(t, "https://provider.invalid/a", "https://provider.invalid/b")

	for range 100 {
		if key, ok := models.ResolveProviderKey("PROVIDER.INVALID", provs); !ok || key != "provider.invalid" {
			t.Fatalf("ResolveProviderKey(%q) = %q, %v; want %q", "PROVIDER.INVALID", key, ok, "provider.invalid")
		}
	}
}

// TestRegisterRemoteProviderKeepsKeysDistinctInAnyLetterCase lists, after an
// earlier URL on a shared host keyed by its cookieToken, a host url.Parse
// unescapes to that token in lower case. PROVIDER may name a key in any letter
// case, and matchProviderKeys relies on registration keeping keys distinct
// that way, so each key in either case must pin the remote registered under it.
func TestRegisterRemoteProviderKeepsKeysDistinctInAnyLetterCase(t *testing.T) {
	provs, _ := registerListed(t, "https://provider.invalid/é", "https://provider.invalid/later", "https://https%253A%252F%252Fprovider.invalid%252F%25C3%25A9/")

	for key, p := range provs {
		if _, remote := p.(*models.RemoteProvider); !remote {
			continue
		}
		for _, named := range []string{strings.ToLower(key), strings.ToUpper(key)} {
			if got, ok := models.ResolveProviderKey(named, provs); !ok || provs[got] != p {
				t.Errorf("ResolveProviderKey(%q) = %q, %v; want the remote registered under %q", named, got, ok, key)
			}
		}
	}
}

// TestRegisterRemoteProviderTokenNamesItsOwnEntry downloads a token from each
// of two providers on a shared host that publish one name. mesheryctl sends
// the downloaded meshery-provider back as a cookie, which must reach the
// provider that issued the token.
func TestRegisterRemoteProviderTokenNamesItsOwnEntry(t *testing.T) {
	a := "https://provider.invalid/a"
	b := "https://provider.invalid/b"
	for _, listed := range [][]string{{a, b}, {a, b, b}} {
		provs, byURL := registerListed(t, listed...)
		for _, rp := range byURL {
			rp.SetProviderProperties(models.ProviderProperties{ProviderName: "Meshery", ProviderURL: rp.RemoteProviderURL})
			rp.Log = newRegistrationTestLogger(t)
		}

		for url, rp := range byURL {
			request := httptest.NewRequest(http.MethodGet, "/api/token", nil)
			request.AddCookie(&http.Cookie{Name: models.TokenCookieName, Value: "token"})
			response := httptest.NewRecorder()
			rp.ExtractToken(response, request)

			var downloaded map[string]string
			if err := json.Unmarshal(response.Body.Bytes(), &downloaded); err != nil {
				t.Fatalf("json.Unmarshal(%q) failed with error: %v", response.Body.String(), err)
			}
			sent := downloaded["meshery-provider"]
			// Repeated because a name two entries share resolves by map
			// order, which can pick the right one by chance.
			for range 100 {
				if key, ok := models.ResolveProviderKey(sent, provs); !ok || provs[key] != rp {
					t.Errorf("listing %v: token from %q names %q, which resolved to %q, %v", listed, url, sent, key, ok)
					break
				}
			}
		}
	}
}

// TestRegisterRemoteProviderTokenKeepsThePublishedName covers a provider that
// is alone on its host: its downloaded token carries the name it publishes,
// which still resolves after its URL changes.
func TestRegisterRemoteProviderTokenKeepsThePublishedName(t *testing.T) {
	only := "https://provider.invalid"
	_, byURL := registerListed(t, only)
	rp := byURL[only]
	rp.SetProviderProperties(models.ProviderProperties{ProviderName: "Meshery", ProviderURL: only})
	rp.Log = newRegistrationTestLogger(t)

	request := httptest.NewRequest(http.MethodGet, "/api/token", nil)
	request.AddCookie(&http.Cookie{Name: models.TokenCookieName, Value: "token"})
	response := httptest.NewRecorder()
	rp.ExtractToken(response, request)

	var downloaded map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &downloaded); err != nil {
		t.Fatalf("json.Unmarshal(%q) failed with error: %v", response.Body.String(), err)
	}
	if downloaded["meshery-provider"] != "Meshery" {
		t.Errorf("meshery-provider = %q, want %q", downloaded["meshery-provider"], "Meshery")
	}
}

// TestRegisterRemoteProviderLeavesLocalItsName lists a remote whose host reads
// as "Local" or its legacy alias "None" in some letter case. Lookups normalize
// both to Local and ignore case, so keying such a remote by host would let it
// answer for the Local provider, and the chooser could never select it.
func TestRegisterRemoteProviderLeavesLocalItsName(t *testing.T) {
	for _, listed := range []string{"http://LOCAL", "http://none"} {
		t.Run(listed, func(t *testing.T) {
			provs, byURL := registerListed(t, listed)

			if provs[listed] != byURL[listed] || len(provs) != 2 {
				t.Errorf("registered = %v; want Local and %q", keysOf(provs), listed)
			}
			if key, ok := models.ResolveProviderKey(listed, provs); !ok || provs[key] != byURL[listed] {
				t.Errorf("ResolveProviderKey(%q) = %q, %v; want the remote's own key", listed, key, ok)
			}
			for _, alias := range []string{"local", "none"} {
				if key, ok := models.ResolveProviderKey(alias, provs); !ok || key != models.LocalProviderName {
					t.Errorf("ResolveProviderKey(%q) = %q, %v; want %q", alias, key, ok, models.LocalProviderName)
				}
			}
		})
	}
}

// TestRegisterRemoteProviderKeyNeverNamesAnotherListedURL lists two URLs on
// one host whose paths differ only in how they are escaped. The earlier one
// moves to a key derived from its URL; PROVIDER naming the later URL must
// still pin the later provider, not the one whose key reads the same.
func TestRegisterRemoteProviderKeyNeverNamesAnotherListedURL(t *testing.T) {
	for _, listed := range [][]string{
		{"https://provider.invalid/a%2Fb", "https://provider.invalid/a%252Fb"},
		{"https://provider.invalid/a;b", "https://provider.invalid/a%3Bb"},
	} {
		t.Run(listed[0]+" then "+listed[1], func(t *testing.T) {
			provs, byURL := registerListed(t, listed...)

			for _, u := range listed {
				if key, ok := models.ResolveProviderKey(u, provs); !ok || provs[key] != byURL[u] {
					t.Errorf("ResolveProviderKey(%q) = %q, %v; want the provider listed at %q", u, key, ok, u)
				}
			}
		})
	}
}

// TestRegisterRemoteProviderRejectsAURLItCannotRequest covers entries
// that can never answer a request. A bare name was registered under an empty
// key; PROVIDER naming it resolved to that key and was then read as unset, so
// a deployment meant to be pinned served the provider chooser with Local in
// it. A "//host" entry has a host but no scheme to send a request with, and
// requests to a remote are only ever sent over HTTP.
func TestRegisterRemoteProviderRejectsAURLItCannotRequest(t *testing.T) {
	for _, listed := range []string{"provider.invalid", "//provider.invalid/a", "ftp://provider.invalid"} {
		t.Run(listed, func(t *testing.T) {
			log := newRegistrationTestLogger(t)
			provs := map[string]models.Provider{models.LocalProviderName: &models.DefaultLocalProvider{}}

			if _, err := registerRemoteProvider(provs, newListedRemote(listed), log); err == nil {
				t.Errorf("registerRemoteProvider(%q) returned no error; want the entry rejected", listed)
			}
			if len(provs) != 1 {
				t.Errorf("registered = %v; want only Local", keysOf(provs))
			}
			if key, ok := models.ResolveProviderKey(listed, provs); ok {
				t.Errorf("ResolveProviderKey(%q) = %q, true; want no match, so the server refuses to start", listed, key)
			}
		})
	}
}

// TestRegisterRemoteProviderKeepsEachLoginDestination starts a login at each
// registered provider in one browser. Each must still hold the page its own
// login asked for: providers on one host used to share one cookie, and a URL
// with a port named a cookie that was never set.
func TestRegisterRemoteProviderKeepsEachLoginDestination(t *testing.T) {
	listed := []string{
		"http://localhost:9876/a",
		"http://localhost:9876/b",
		"https://provider.invalid/a",
		"https://provider.invalid/b",
	}
	_, byURL := registerListed(t, listed...)

	browser := map[string]string{}
	for _, u := range listed {
		rp := byURL[u]
		rp.Log = newRegistrationTestLogger(t)
		rp.LoginCookieDuration = time.Hour
		request := httptest.NewRequest(http.MethodGet, "/user/login?ref="+url.QueryEscape("/from/"+u), nil)
		request = request.WithContext(context.WithValue(request.Context(), models.MesheryServerCallbackURL, "http://meshery.invalid/api/user/token"))
		response := httptest.NewRecorder()
		rp.InitiateLogin(response, request, false)
		for _, cookie := range response.Result().Cookies() {
			browser[cookie.Name] = cookie.Value
		}
	}

	for _, u := range listed {
		if got, want := browser[byURL[u].RefCookieName], "/from/"+u; got != want {
			t.Errorf("destination saved for %q = %q, want %q; cookies: %v", u, got, want, browser)
		}
	}
	// A login already under way when the server is upgraded saved its page
	// under the host's name, which the provider holding that host still reads.
	if got := byURL["https://provider.invalid/b"].RefCookieName; got != "provider.invalid_ref" {
		t.Errorf("RefCookieName = %q, want %q", got, "provider.invalid_ref")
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
