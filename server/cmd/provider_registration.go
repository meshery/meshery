package main

import (
	"net/url"
	"strings"
	"time"

	"github.com/meshery/meshery/server/models"
	"github.com/meshery/meshery/server/models/connections"
	"github.com/meshery/meshkit/database"
	"github.com/meshery/meshkit/logger"
)

func normalizeRemoteProviderURL(raw string) string {
	return models.NormalizeRemoteProviderURL(raw)
}

func isolatedCookieBase(normalizedURL string) string {
	return url.QueryEscape(normalizedURL)
}

func findRegisteredRemoteByURL(provs map[string]models.Provider, targetURL string) (string, bool) {
	normalizedTarget := normalizeRemoteProviderURL(targetURL)
	for key, p := range provs {
		rp, ok := p.(*models.RemoteProvider)
		if !ok || rp == nil {
			continue
		}
		configuredURL := rp.RemoteProviderURL
		if configuredURL == "" {
			configuredURL = rp.GetProviderURL()
		}
		if normalizeRemoteProviderURL(configuredURL) == normalizedTarget {
			return key, true
		}
	}
	return "", false
}

// registerRemoteProviders initializes and registers every valid remote
// provider URL in remoteProviderURLs into provs. Entries without a scheme and
// host (such as relative URLs) are logged and skipped; valid URLs are
// normalized via normalizeRemoteProviderURL, and duplicate normalized URLs are
// skipped.
//
// When two distinct configured URLs produce the same registration key (either
// because both share the same host fallback from Initialize, or because both
// advertise the same canonical providerName), the earlier entry is re-keyed to
// an unused fallback key (its URL host when distinct and untaken, otherwise
// its normalized URL) before the new entry claims key. That preserves "last URL
// wins the canonical key" routing without deleting or overwriting earlier
// entries when the host key is already taken. Registered remotes that share a
// normalized hostname also receive isolated SessionName and RefCookieName
// values derived from their normalized URLs.
func registerRemoteProviders(
	provs map[string]models.Provider,
	remoteProviderURLs []string,
	dbHandler *database.Handler,
	log logger.Handler,
	providerVersion string,
	meshsyncDefaultDeploymentMode connections.MeshsyncDeploymentMode,
) {
	for _, providerurl := range remoteProviderURLs {
		parsedURL, err := url.Parse(providerurl)
		if err != nil || parsedURL.Scheme == "" || parsedURL.Host == "" {
			log.Error(ErrInvalidURLSkippingProvider(providerurl))
			continue
		}
		normalizedURL := normalizeRemoteProviderURL(parsedURL.String())
		if normParsed, normErr := url.Parse(normalizedURL); normErr == nil && normParsed.Scheme != "" && normParsed.Host != "" {
			parsedURL = normParsed
		}
		if _, exists := findRegisteredRemoteByURL(provs, parsedURL.String()); exists {
			continue
		}
		cp := &models.RemoteProvider{
			RemoteProviderURL:             parsedURL.String(),
			RefCookieName:                 parsedURL.Host + "_ref",
			SessionName:                   parsedURL.Host,
			TokenStore:                    make(map[string]string),
			LoginCookieDuration:           1 * time.Hour,
			SessionPreferencePersister:    &models.SessionPreferencePersister{DB: dbHandler},
			UserCapabilitiesPersister:     &models.UserCapabilitiesPersister{DB: dbHandler},
			ProviderVersion:               providerVersion,
			SmiResultPersister:            &models.SMIResultsPersister{DB: dbHandler},
			GenericPersister:              dbHandler,
			EventsPersister:               &models.EventsPersister{DB: dbHandler, Log: log},
			Log:                           log,
			CookieDuration:                24 * time.Hour,
			MeshsyncDefaultDeploymentMode: meshsyncDefaultDeploymentMode,
		}

		// Initialize stamps the minimum addressable metadata
		// (ProviderType, ProviderURL, fallback ProviderName=host) so the
		// provider is renderable in /api/providers immediately. The
		// capabilities HTTP probe runs later, concurrently, via
		// ProviderTracker.VerifyAll - a single unreachable remote can no
		// longer block server startup or the provider chooser.
		cp.Initialize()

		key := cp.Name()
		if key == "" {
			key = parsedURL.Host
			log.Warnf("remote provider at %q produced an empty Name() after Initialize; registering it under host %q so it remains addressable.", providerurl, key)
		}
		if existing, ok := provs[key]; ok && existing.GetProviderURL() != parsedURL.String() {
			rekey := existing.GetProviderURL()
			if u, err := url.Parse(rekey); err == nil && u.Host != "" && u.Host != key {
				if _, taken := provs[u.Host]; !taken {
					rekey = u.Host
				}
			}
			log.Warnf("provider name collision: %q is already registered for %q; re-keying the earlier entry as %q so both remain addressable, and giving the canonical name %q to %q. Ensure each remote provider's /capabilities returns a unique providerName.", key, existing.GetProviderURL(), rekey, key, providerurl)
			delete(provs, key)
			if rekey != key {
				provs[rekey] = existing
			}
		}
		// If another registered remote shares this host, give both distinct
		// SessionName and RefCookieName derived from their normalized URL so
		// same-host logins do not overwrite each other's session/ref cookies.
		newNorm := normalizeRemoteProviderURL(parsedURL.String())
		newURL, newErr := url.Parse(newNorm)
		hostCollides := false
		for _, p := range provs {
			rp, ok := p.(*models.RemoteProvider)
			if !ok || rp == nil {
				continue
			}
			otherRaw := rp.RemoteProviderURL
			if otherRaw == "" {
				otherRaw = rp.GetProviderURL()
			}
			otherNorm := normalizeRemoteProviderURL(otherRaw)
			if otherURL, err := url.Parse(otherNorm); err == nil && newErr == nil &&
				otherURL.Hostname() != "" && strings.EqualFold(otherURL.Hostname(), newURL.Hostname()) {
				hostCollides = true
				otherBase := isolatedCookieBase(otherNorm)
				rp.SessionName = otherBase
				rp.RefCookieName = otherBase + "_ref"
			}
		}
		if hostCollides {
			base := isolatedCookieBase(newNorm)
			cp.SessionName = base
			cp.RefCookieName = base + "_ref"
		}
		provs[key] = cp
	}
}
