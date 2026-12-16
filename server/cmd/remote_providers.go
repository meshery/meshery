package main

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshkit/logger"
)

// registerRemoteProvider adds rp to provs and returns the key it is
// registered under, naming rp's ref cookie after it. That key is what the
// provider chooser sends, what the meshery-provider cookie carries and what
// /api/providers is keyed by, so it must be unique and stable across restarts
// with the same PROVIDER_BASE_URLS.
//
// A remote is keyed by its URL host in lower case, as host names ignore case,
// made cookieSafe. When a later URL shares that host, the later one takes the
// host key and the earlier one moves to its fullURLKey:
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
// never answer a request. One without a host would also be keyed by an empty
// string, which a PROVIDER naming it resolves to and then reads as unset -
// exposing the provider chooser, Local included, on a deployment meant to be
// pinned.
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

	key := cookieSafe(strings.ToLower(u.Host))
	// A provider that is not a remote, such as Local, keeps its name and its
	// aliases in every letter case, because lookups normalize and ignore case:
	// a remote keyed "none" would be read as Local and never selected.
	for name, p := range provs {
		if _, remote := p.(*models.RemoteProvider); !remote && strings.EqualFold(name, models.NormalizeProviderName(key)) {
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

// refCookieName is key + "_ref", encoded as cookieToken: http.SetCookie
// silently drops a cookie whose name holds a ':' or '/', as a key with a port
// or a full URL does.
func refCookieName(key string) string {
	return cookieToken(key) + "_ref"
}

// fullURLKey is the key of a remote that does not hold its host's key: its
// URL, made cookieSafe. A URL left as it is holds a "://", which no host key
// does.
func fullURLKey(providerURL string) string {
	return cookieSafe(providerURL)
}

// cookieSafe is s, or its cookieToken when s holds a byte http.SetCookie
// silently drops from a cookie value ('"', ';', '\' or one outside printable
// ASCII) or a '%'. Every key travels in the meshery-provider cookie, and one
// that loses bytes on the way names no provider when it comes back.
//
// A '%' is tokenized as well, because url.Parse unescapes "%25" in a host to
// '%': a host could otherwise read as another remote's token, and two remotes
// would claim one key. So a key holds a '%' exactly when it is a token, and a
// token, holding no ':', equals no listed URL: PROVIDER naming another URL
// never resolves to it.
func cookieSafe(s string) string {
	for _, b := range []byte(s) {
		if b < 0x20 || b >= 0x7f || strings.IndexByte(`";\%`, b) >= 0 {
			return cookieToken(s)
		}
	}
	return s
}

// cookieToken is s with every byte but letters, digits, '.', '-' and '_'
// percent-encoded. '%' is encoded too, so two strings cannot yield one token.
func cookieToken(s string) string {
	var token strings.Builder
	for _, b := range []byte(s) {
		switch {
		case 'a' <= b && b <= 'z', 'A' <= b && b <= 'Z', '0' <= b && b <= '9', b == '.', b == '-', b == '_':
			token.WriteByte(b)
		default:
			fmt.Fprintf(&token, "%%%02X", b)
		}
	}
	return token.String()
}

func sameRemoteProviderURL(a, b string) bool {
	return strings.EqualFold(strings.TrimRight(a, "/"), strings.TrimRight(b, "/"))
}
