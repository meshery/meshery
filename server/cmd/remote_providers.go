package main

import (
	"net/url"
	"strings"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
)

// registerRemoteProvider adds rp to provs and returns the key it is
// registered under. That key is what the provider chooser sends, what the
// meshery-provider cookie carries and what /api/providers is keyed by, so it
// must be unique and stable across restarts with the same PROVIDER_BASE_URLS.
//
// A remote is keyed by its URL host. When a later URL shares that host, the
// later one takes the host key and the earlier one moves to its full URL:
//   - a cookie holding the host keeps routing to the provider it reached when
//     only the last URL per host was registered;
//   - every listed URL stays registered, and PROVIDER set to any listed URL
//     resolves to its own entry.
//
// A full URL always contains a "/" and a host never does, so a moved entry
// cannot take a host key; only the same URL listed twice could collide with
// another full-URL key, which is why a repeated URL is registered once. URLs
// are compared as PROVIDER is matched against them: case-insensitively and
// ignoring a trailing slash.
//
// A URL without a host is not registered: it can never answer a request, and
// it would otherwise be keyed by an empty string, which a PROVIDER naming it
// resolves to and then reads as unset - exposing the provider chooser,
// Local included, on a deployment meant to be pinned.
func registerRemoteProvider(provs map[string]models.Provider, rp *models.RemoteProvider, log logger.Handler) (string, error) {
	u, err := url.Parse(rp.RemoteProviderURL)
	if err != nil || u.Host == "" {
		return "", ErrInvalidURLSkippingProvider(rp.RemoteProviderURL)
	}

	for key, p := range provs {
		if other, ok := p.(*models.RemoteProvider); ok && sameRemoteProviderURL(other.RemoteProviderURL, rp.RemoteProviderURL) {
			log.Warnf("PROVIDER_BASE_URLS lists the remote provider %q more than once; it is registered once, under %q.", rp.RemoteProviderURL, key)
			return key, nil
		}
	}

	key := u.Host
	existing, taken := provs[key]
	if !taken {
		provs[key] = rp
		return key, nil
	}
	if earlier, ok := existing.(*models.RemoteProvider); ok {
		provs[earlier.RemoteProviderURL] = earlier
		provs[key] = rp
		log.Infof("remote providers %q and %q share the host %q: %q is registered under %q and %q under its full URL.", earlier.RemoteProviderURL, rp.RemoteProviderURL, key, rp.RemoteProviderURL, key, earlier.RemoteProviderURL)
		return key, nil
	}
	// The host equals the key of a provider that is not a remote, such as
	// Local, which keeps its key.
	provs[rp.RemoteProviderURL] = rp
	log.Infof("the host of remote provider %q is the key of the %q provider; %q is registered under its full URL.", rp.RemoteProviderURL, key, rp.RemoteProviderURL)
	return rp.RemoteProviderURL, nil
}

func sameRemoteProviderURL(a, b string) bool {
	return strings.EqualFold(strings.TrimRight(a, "/"), strings.TrimRight(b, "/"))
}
