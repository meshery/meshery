package handlers

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/viper"
)

type dynamicUIEndpoint struct {
	prefix  string
	mapping string
}

var dynamicUIEndpoints = []dynamicUIEndpoint{
	{prefix: "/extension", mapping: "/extension/[...component].html"},
}

// immutableAssetPrefixes are the URL prefixes (evaluated against the
// base-path-stripped request URL) whose responses Next.js fingerprints with a
// content hash. Because the hash is part of the URL, the bytes at a given URL
// never change, so they are safe to cache forever and self-bust across releases.
var immutableAssetPrefixes = []string{
	"/_next/static/chunks/",
	"/_next/static/css/",
	"/_next/static/media/",
}

// uiCacheHeaders computes the release-scoped caching headers for a UI response.
//
// It implements a two-tier scheme that lets a CDN or caching reverse proxy in
// front of Meshery cache UI content for the lifetime of a release and auto-bust
// it on the next deploy WITHOUT any CDN purge API call:
//
//   - Tier A - immutable versioned assets: requests under
//     /_next/static/{chunks,css,media}/ carry a content hash in the URL, so they
//     are returned with "public, max-age=31536000, immutable". A new release ships
//     new hashes (new URLs), so old entries simply fall out of use - no purge.
//
//   - Tier B - revalidated HTML: HTML documents live at stable URLs
//     (/ -> index.html, <route>.html, /extension/[...component].html), so they
//     must never be cached blindly. They are returned with "public, no-cache"
//     plus a strong ETag made of the build/release version and the file's
//     modification time and size. "no-cache" means the edge/browser may store the
//     response but must revalidate on every use; while the file is unchanged the
//     origin answers If-None-Match with 304, and a new build writes new files ->
//     changes the ETag -> the next revalidation returns 200 with fresh HTML.
//     Browser caches cannot be purged, so HTML is never given a positive max-age.
//
//     BUILD alone cannot carry the ETag: every edge image is built with the
//     latest stable tag as its version, and `make` builds use that tag too, so
//     BUILD stays the same while the HTML changes. Replicas of one image share
//     the files' mtime and size, so they still agree on the ETag.
//
// reqURL is the request URL AFTER reqBasePath has been stripped; filePath is the
// resolved on-disk relative path (used only to detect HTML via its suffix);
// modTime and size describe the file that will be served.
// It returns the Cache-Control value and the ETag value (already wrapped in the
// HTTP strong-validator double-quote form, or "" when no validator applies).
// No ETag is set when BUILD is empty or main's "Not Set" default (any case), as
// in a `go run` without -ldflags; http.ServeContent then validates with
// Last-Modified instead.
func uiCacheHeaders(reqURL, filePath string, modTime time.Time, size int64) (cacheControl, etag string) {
	for _, prefix := range immutableAssetPrefixes {
		if strings.HasPrefix(reqURL, prefix) {
			// Tier A.
			return "public, max-age=31536000, immutable", ""
		}
	}

	if strings.HasSuffix(filePath, ".html") {
		// Tier B.
		cacheControl = "public, no-cache"
		if v := viper.GetString("BUILD"); v != "" && !strings.EqualFold(v, "Not Set") {
			etag = fmt.Sprintf(`"%s-%x-%x"`, v, modTime.UnixNano(), size)
		}
		return cacheControl, etag
	}

	return "", ""
}

func isDynamicUIEndpoint(reqURL string) bool {
	if filepath.Ext(reqURL) != "" {
		return false
	}

	return getDynamicUIEndpoint(reqURL) != ""
}

func getDynamicUIEndpoint(reqURL string) string {
	for _, endpoint := range dynamicUIEndpoints {
		if strings.HasPrefix(reqURL, endpoint.prefix) {
			return endpoint.mapping
		}
	}

	return ""
}

// resolveUIPath joins reqPath under baseFolderPath and rejects any path
// traversal segment or resolved path that escapes baseFolderPath.
func resolveUIPath(baseFolderPath, reqPath string) (string, bool) {
	if strings.Contains(reqPath, "\x00") {
		return "", false
	}
	normalized := strings.ReplaceAll(reqPath, "\\", "/")
	for _, segment := range strings.Split(normalized, "/") {
		if segment == ".." {
			return "", false
		}
	}

	absBase, err := filepath.Abs(baseFolderPath)
	if err != nil {
		return "", false
	}
	relCandidate := filepath.FromSlash(strings.TrimLeft(normalized, "/"))
	absTarget, err := filepath.Abs(filepath.Join(absBase, relCandidate))
	if err != nil {
		return "", false
	}

	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return absTarget, true
}

// ServeUI - helps serve static files for both meshery ui and provider ui
func (h *Handler) ServeUI(w http.ResponseWriter, r *http.Request, reqBasePath, baseFolderPath string) {
	// if r.Method != http.MethodGet {
	// 	http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
	// 	return
	// }
	reqURL := strings.TrimPrefix(r.URL.Path, reqBasePath)
	var filePath strings.Builder

	provider, ok := h.config.Providers[h.Provider]
	if ok && !isNilProvider(provider) {
		redirect, hasRedirect := provider.GetProviderProperties().Redirects[reqURL]

		if hasRedirect {
			http.Redirect(w, r, redirect, http.StatusPermanentRedirect)
			return
		}
	}

	filePath.WriteString(reqURL)
	if reqURL == "/" || reqURL == "" {
		filePath.WriteString("index.html")
	} else if isDynamicUIEndpoint(reqURL) {
		fmt.Println("serving dynamic ui endpoint: ", r.URL.Path, reqURL)
		filePath.Reset()
		filePath.WriteString(getDynamicUIEndpoint(reqURL))

		fmt.Println("Generated path: ", filePath.String())
	} else if filepath.Ext(reqURL) == "" {
		filePath.WriteString(".html")
	}
	finalPath, ok := resolveUIPath(baseFolderPath, filePath.String())
	if !ok {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}

	// Apply release-scoped caching headers BEFORE http.ServeFile, but ONLY when
	// the target is an existing regular file. If it is missing, http.ServeFile
	// responds 404; setting long-lived/immutable headers first would let a CDN or
	// browser cache that 404 - e.g. a content-hashed asset requested mid-deploy
	// against a pod that doesn't have it yet would be pinned as "immutable" for a
	// year, breaking the URL until a manual purge: the exact failure this scheme
	// exists to avoid. Skipping the headers leaves the 404 uncacheable.
	//
	// Ordering is load-bearing for the success path: http.ServeFile ->
	// http.ServeContent reads the ETag header to emit conditional 304 responses
	// and then writes the body, so the headers must already be present on
	// w.Header() at call time. See uiCacheHeaders for the two-tier (immutable
	// assets vs. revalidated HTML) cache-busting scheme.
	stat, statErr := os.Stat(finalPath)
	isFile := statErr == nil && !stat.IsDir()
	if isFile {
		if cacheControl, etag := uiCacheHeaders(reqURL, filePath.String(), stat.ModTime(), stat.Size()); cacheControl != "" {
			w.Header().Set("Cache-Control", cacheControl)
			if etag != "" {
				w.Header().Set("ETag", etag)
			}
		}
	}

	// Set on every UI response (documents, the 404 page and assets) so no route
	// served from the static export goes without a policy.
	var scriptHashes []string
	if isFile {
		scriptHashes = documentScriptHashes(finalPath, stat)
	}
	if header, csp := h.contentSecurityPolicyFor(r, scriptHashes); csp != "" {
		w.Header().Set(header, csp)
	}

	http.ServeFile(w, r, finalPath)

}
