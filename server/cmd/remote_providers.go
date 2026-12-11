package main

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
)

// registerRemoteProvider adds rp to provs and returns the key it is
// registered under, naming rp's ref cookie after it. That key is what the provider chooser sends, what the
// meshery-provider cookie carries and what /api/providers is keyed by, so it
// must be unique and stable across restarts with the same PROVIDER_BASE_URLS.
//
// A remote is keyed by its URL host in lower case, as host names ignore it. When a later URL shares that host, the
// later one takes the host key and the earlier one moves to its full URL:
//   - a cookie holding the host keeps routing to the last listed URL on that
//     host, as it did when only one URL per host was registered;
//   - every listed URL stays registered, and PROVIDER set to any listed URL
//     resolves to its own entry.
//
// A URL listed again is registered once, as its last listing. URLs are
// compared as PROVIDER is matched against them: case-insensitively and
// ignoring a trailing slash.
//
// A URL without an http or https scheme and a host is not registered: it can
// never answer a request. One without a host would also be keyed by an empty string, which a
// PROVIDER naming it resolves to and then reads as unset - exposing the
// provider chooser, Local included, on a deployment meant to be pinned.
func registerRemoteProvider(provs map[string]models.Provider, rp *models.RemoteProvider, log logger.Handler) (string, error) {
	u, err := url.Parse(rp.RemoteProviderURL)
	// url.Parse lower-cases the scheme.
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", ErrInvalidURLSkippingProvider(rp.RemoteProviderURL)
	}

	sharedHost := false
	for key, p := range provs {
		if other, ok := p.(*models.RemoteProvider); ok && sameRemoteProviderURL(other.RemoteProviderURL, rp.RemoteProviderURL) {
			sharedHost = other.SharedHostKey != ""
			log.Warnf("PROVIDER_BASE_URLS lists the remote provider %q more than once; it is registered once.", rp.RemoteProviderURL)
			delete(provs, key)
			break
		}
	}

	key := strings.ToLower(u.Host)
	// A provider that is not a remote, such as Local, keeps its name in every
	// letter case, because lookups ignore case.
	for name, p := range provs {
		if _, remote := p.(*models.RemoteProvider); !remote && strings.EqualFold(name, key) {
			urlKey := fullURLKey(rp.RemoteProviderURL)
			setKey(provs, urlKey, rp)
			rp.SharedHostKey = urlKey
			log.Infof("the host of remote provider %q is the name of the %q provider; %q is registered under %q.", rp.RemoteProviderURL, name, rp.RemoteProviderURL, urlKey)
			return urlKey, nil
		}
	}

	if earlier, ok := provs[key].(*models.RemoteProvider); ok {
		earlierKey := fullURLKey(earlier.RemoteProviderURL)
		setKey(provs, earlierKey, earlier)
		earlier.SharedHostKey, rp.SharedHostKey = earlierKey, key
		log.Infof("remote providers %q and %q share the host %q: %q is registered under %q and %q under %q.", earlier.RemoteProviderURL, rp.RemoteProviderURL, key, rp.RemoteProviderURL, key, earlier.RemoteProviderURL, earlierKey)
	} else if sharedHost {
		rp.SharedHostKey = key
	}
	setKey(provs, key, rp)
	return key, nil
}

// setKey registers rp under key. The ref cookie follows the key, so that a
// login at one provider cannot overwrite the destination another one saved.
func setKey(provs map[string]models.Provider, key string, rp *models.RemoteProvider) {
	provs[key] = rp
	rp.RefCookieName = refCookieName(key)
}

// refCookieName is key + "_ref", with every byte but letters, digits, '.',
// '-' and '_' percent-encoded: http.SetCookie silently drops a cookie whose
// name holds a ':' or '/', as a key with a port or a full URL does. '%' is
// encoded too, so two keys cannot yield one name.
func refCookieName(key string) string {
	var name strings.Builder
	for _, b := range []byte(key) {
		switch {
		case 'a' <= b && b <= 'z', 'A' <= b && b <= 'Z', '0' <= b && b <= '9', b == '.', b == '-', b == '_':
			name.WriteByte(b)
		default:
			fmt.Fprintf(&name, "%%%02X", b)
		}
	}
	return name.String() + "_ref"
}

// fullURLKey is the key of a remote that does not hold its host's key: its
// URL, which always contains a "/" and so never takes a host key.
//
// The key travels in a cookie, and http.SetCookie silently drops '"', ';',
// '\' and every byte outside printable ASCII from a value, so those are
// percent-encoded. '%' is encoded with them so two URLs cannot yield one key.
func fullURLKey(providerURL string) string {
	var key strings.Builder
	for _, b := range []byte(providerURL) {
		if b < 0x20 || b >= 0x7f || strings.IndexByte(`";\%`, b) >= 0 {
			fmt.Fprintf(&key, "%%%02X", b)
			continue
		}
		key.WriteByte(b)
	}
	return key.String()
}

func sameRemoteProviderURL(a, b string) bool {
	return strings.EqualFold(strings.TrimRight(a, "/"), strings.TrimRight(b, "/"))
}
