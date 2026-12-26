package handlers

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/meshery/meshery/server/models"
	"github.com/spf13/viper"
	"golang.org/x/net/html"
)

const (
	// contentSecurityPolicyHeader is the response header carrying the policy.
	contentSecurityPolicyHeader = "Content-Security-Policy"

	// contentSecurityPolicyReportOnlyHeader carries the same policy without
	// enforcing it (MESHERY_CSP=report-only).
	contentSecurityPolicyReportOnlyHeader = "Content-Security-Policy-Report-Only"

	// cspModeENV selects how the policy is sent: "off" ("false", "0",
	// "disabled") sends no header, "report-only" sends
	// Content-Security-Policy-Report-Only, and unset or "on" enforces. An
	// unrecognized value is logged once and the policy stays enforced.
	cspModeENV = "MESHERY_CSP"

	// cspPolicyENV replaces the built-in policy verbatim with the given
	// string, which must be a single line. It is ignored when MESHERY_CSP
	// disables the header.
	cspPolicyENV = "MESHERY_CSP_POLICY"
)

type cspMode int

const (
	cspEnforce cspMode = iota
	cspReportOnly
	cspOff
)

var cspUnknownModeWarnOnce sync.Once

// cspAnalyticsScriptHosts serve Google Tag Manager and Google Analytics, which
// the UI bootstraps from /static/js/gtm-init.js.
//
// Known limitation: a host source in script-src admits every script that host
// serves, so allowing googletagmanager.com lets any Tag Manager container load
// and run here, not only the one the UI configures. The hosts are kept for the
// existing analytics; operators who do not want that can drop them with
// MESHERY_CSP_POLICY.
var cspAnalyticsScriptHosts = []string{
	"https://www.googletagmanager.com",
	"https://*.googletagmanager.com",
	"https://www.google-analytics.com",
	"https://*.google-analytics.com",
}

// cspEmbedScriptSources are path-scoped jsDelivr sources for the Getting Started
// design embed (/static/img/getting-started/embedded-design-edge-stack.js),
// whose module script imports cytoscape@3.27.0 from jsDelivr. That bundle in
// turn imports heap@0.2.7 and lodash@4.17.21 modules (and nothing further), so
// each package version is allowed by path rather than the whole host.
var cspEmbedScriptSources = []string{
	"https://cdn.jsdelivr.net/npm/cytoscape@3.27.0/",
	"https://cdn.jsdelivr.net/npm/heap@0.2.7/",
	"https://cdn.jsdelivr.net/npm/lodash@4.17.21/",
}

// cspFrameHosts are embedded by the UI: the Tag Manager noscript frame and the
// YouTube player in the Sistent Getting Started modal.
var cspFrameHosts = []string{
	"https://www.googletagmanager.com",
	"https://www.youtube.com",
	"https://www.youtube-nocookie.com",
}

var (
	hostnameRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)
	portRe     = regexp.MustCompile(`^[0-9]{1,5}$`)
)

// providerOrigin reduces a provider URL to its scheme://host[:port] origin, the
// only form a CSP source expression accepts. The origin is rebuilt from a
// validated hostname, IPv4 or IPv6 literal and a numeric port, so characters
// that are meaningful in a policy (';', quotes, whitespace, ',') can never pass
// through. It returns "" for anything that is not an absolute http(s) URL.
func providerOrigin(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	host := u.Hostname()
	switch {
	case host == "":
		return ""
	case strings.Contains(host, ":"):
		// IPv6 literal; ParseIP also rejects zones and stray characters.
		if net.ParseIP(host) == nil {
			return ""
		}
		host = "[" + host + "]"
	case !hostnameRe.MatchString(host):
		return ""
	}
	origin := u.Scheme + "://" + host
	if port := u.Port(); port != "" {
		if n, convErr := strconv.Atoi(port); !portRe.MatchString(port) || convErr != nil || n > 65535 {
			return ""
		}
		origin += ":" + port
	}
	return origin
}

// buildContentSecurityPolicy builds the Content-Security-Policy served with the
// Meshery UI and the provider UI. providerOrigins are the origins of remote
// providers (and of a local-development provider) whose extension bundles the UI
// loads and whose APIs extensions may call straight from the browser.
//
// Notes on the choices:
//   - script-src has no 'unsafe-inline': every page script is an external,
//     same-origin file. 'unsafe-eval' is required because remote-component
//     evaluates provider extension bundles with new Function, and
//     'wasm-unsafe-eval' lets extensions instantiate WebAssembly.
//   - scriptHashes are 'sha256-...' sources for the inline bootstrap script the
//     Turbopack static export writes into every page (it lists that page's
//     chunks, so it differs per document). They come from the document being
//     served (see inlineScriptHashes), so they can never allow a script that is
//     not part of the shipped file. The application's own inline scripts have
//     been moved to external files.
//   - style-src keeps 'unsafe-inline' because MUI/emotion insert <style> tags and
//     style attributes at runtime.
//   - connect-src allows ws:/wss: for the same-host websocket and SSE channels,
//     and https: because the UI reads public feeds (for example the meshery.io
//     news feed) and extensions talk to hosts that are not known up front.
//     Provider origins are still listed so http://localhost providers work.
//   - form-action is deliberately absent: provider selection and login redirect
//     through cross-origin forms and 3xx chains, and a form-action allow-list
//     would also gate those redirects.
func buildContentSecurityPolicy(providerOrigins, scriptHashes []string) string {
	origins := uniqueSorted(providerOrigins)
	hashes := uniqueSorted(scriptHashes)

	join := func(groups ...[]string) string {
		var all []string
		for _, g := range groups {
			all = append(all, g...)
		}
		return strings.Join(all, " ")
	}
	self := []string{"'self'"}

	directives := []string{
		"default-src 'self'",
		"script-src " + join(self, []string{"'unsafe-eval'", "'wasm-unsafe-eval'"}, cspAnalyticsScriptHosts, cspEmbedScriptSources, origins, hashes),
		"style-src 'self' 'unsafe-inline'",
		"img-src " + join(self, []string{"data:", "blob:", "https:"}, origins),
		"font-src 'self' data:",
		"connect-src " + join(self, []string{"ws:", "wss:", "https:"}, origins),
		"worker-src 'self' blob:",
		"frame-src " + join(self, cspFrameHosts, origins),
		"media-src 'self' data: blob:",
		"manifest-src 'self'",
		"object-src 'none'",
		"base-uri 'self'",
		"frame-ancestors 'self'",
	}
	return strings.Join(directives, "; ")
}

func uniqueSorted(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// cspProviderOrigins returns the provider origins to allow for this request. When
// the request resolves to a registered provider (the PROVIDER pin, else the
// provider cookie/header/query), only that provider's origin is allowed. With no
// selection yet, or a selection that matches no registered provider - the
// provider chooser - every registered provider is allowed.
func (h *Handler) cspProviderOrigins(r *http.Request) []string {
	if h.config == nil {
		return nil
	}
	if name, _ := resolveProviderName(r, h.config.ProviderCookieName, h.Provider); name != "" {
		if key, ok := models.ResolveProviderKey(name, h.config.Providers); ok {
			if p := h.config.Providers[key]; !isNilProvider(p) {
				return []string{providerOrigin(p.GetProviderURL())}
			}
		}
	}
	origins := make([]string, 0, len(h.config.Providers))
	for _, p := range h.config.Providers {
		if !isNilProvider(p) {
			origins = append(origins, providerOrigin(p.GetProviderURL()))
		}
	}
	return origins
}

// executableScriptTypes are the script type values (lower-cased, parameters
// removed) browsers run; "module" is a module script, the rest are classic.
var executableScriptTypes = map[string]struct{}{
	"": {}, "module": {},
	"text/javascript": {}, "application/javascript": {}, "application/x-javascript": {},
	"text/ecmascript": {}, "application/ecmascript": {}, "text/x-ecmascript": {}, "text/x-javascript": {},
	"text/jscript": {}, "text/livescript": {},
	"text/javascript1.0": {}, "text/javascript1.1": {}, "text/javascript1.2": {},
	"text/javascript1.3": {}, "text/javascript1.4": {}, "text/javascript1.5": {},
	"text/jscript1.0": {},
}

// scriptHashSource formats the CSP hash source for inline script text. Browsers
// hash the text after normalizing CRLF and lone CR to LF.
func scriptHashSource(text []byte) string {
	text = bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n"))
	text = bytes.ReplaceAll(text, []byte("\r"), []byte("\n"))
	sum := sha256.Sum256(text)
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// isExecutableScriptStart inspects a <script> start tag's attributes and reports
// whether the element would execute inline text: it has no src attribute and its
// type is empty, "module" or a JavaScript MIME type. Attribute names are compared
// case-insensitively; data-src and similar are different attributes.
func isExecutableScriptStart(z *html.Tokenizer, hasAttr bool) bool {
	executable := true
	for hasAttr {
		var key, val []byte
		key, val, hasAttr = z.TagAttr()
		switch {
		case strings.EqualFold(string(key), "src"):
			executable = false
		case strings.EqualFold(string(key), "type"):
			t := strings.ToLower(strings.TrimSpace(string(val)))
			if i := strings.IndexByte(t, ';'); i >= 0 {
				t = strings.TrimSpace(t[:i])
			}
			if _, ok := executableScriptTypes[t]; !ok {
				executable = false
			}
		}
	}
	return executable
}

// inlineScriptHashes returns the CSP hash sources ('sha256-...') for every
// executable inline <script> in an HTML document, found by tokenizing it as a
// browser does. Scripts with a src attribute, scripts inside <template>, and
// data blocks (any type other than empty, "module" or a JavaScript MIME type,
// such as the Next.js __NEXT_DATA__ JSON) are not executed and are skipped.
func inlineScriptHashes(doc []byte) []string {
	var hashes []string
	z := html.NewTokenizer(bytes.NewReader(doc))
	templateDepth := 0
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return hashes
		}
		switch tt {
		case html.StartTagToken:
			name, hasAttr := z.TagName()
			switch string(name) {
			case "template":
				templateDepth++
			case "script":
				executable := isExecutableScriptStart(z, hasAttr) && templateDepth == 0
				// The tokenizer reads a script body as raw text up to
				// </script>, so collect text tokens until the end tag.
				var body []byte
				for {
					tt = z.Next()
					if tt == html.ErrorToken {
						return hashes
					}
					if tt == html.EndTagToken {
						break
					}
					body = append(body, z.Raw()...)
				}
				if executable && len(bytes.TrimSpace(body)) > 0 {
					hashes = append(hashes, scriptHashSource(body))
				}
			}
		case html.EndTagToken:
			if name, _ := z.TagName(); string(name) == "template" && templateDepth > 0 {
				templateDepth--
			}
		}
	}
}

type cachedScriptHashes struct {
	modTime time.Time
	size    int64
	hashes  []string
}

// scriptHashCache memoizes inlineScriptHashes per file, invalidated by the
// file's modification time and size, so a document is parsed once per build.
var scriptHashCache sync.Map // map[string]cachedScriptHashes

// documentScriptHashes returns the inline-script hashes of the HTML file at
// path, or nil when the file is not an HTML document or cannot be read (the
// policy then simply allows no inline script, which fails closed).
func documentScriptHashes(path string, info os.FileInfo) []string {
	if !strings.HasSuffix(path, ".html") {
		return nil
	}
	if v, ok := scriptHashCache.Load(path); ok {
		c := v.(cachedScriptHashes)
		if c.size == info.Size() && c.modTime.Equal(info.ModTime()) {
			return c.hashes
		}
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	hashes := inlineScriptHashes(body)
	scriptHashCache.Store(path, cachedScriptHashes{modTime: info.ModTime(), size: info.Size(), hashes: hashes})
	return hashes
}

// cspModeFromEnv parses MESHERY_CSP. recognized is false for a non-empty value
// that is not a documented spelling; the mode is then cspEnforce.
func cspModeFromEnv(raw string) (mode cspMode, recognized bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "on", "true", "1", "enforce":
		return cspEnforce, true
	case "off", "false", "0", "disabled":
		return cspOff, true
	case "report-only":
		return cspReportOnly, true
	}
	return cspEnforce, false
}

// contentSecurityPolicyFor returns the header name and policy for the request,
// or an empty policy when the operator disabled the header with MESHERY_CSP.
// scriptHashes are the inline script hashes of the document being served.
func (h *Handler) contentSecurityPolicyFor(r *http.Request, scriptHashes []string) (header, policy string) {
	raw := viper.GetString(cspModeENV)
	mode, recognized := cspModeFromEnv(raw)
	if !recognized {
		cspUnknownModeWarnOnce.Do(func() {
			h.log.Warnf("%s=%q is not recognized (use off or report-only); keeping the Content-Security-Policy enforced. This warning is logged once per server process.", cspModeENV, raw)
		})
	}
	if mode == cspOff {
		return "", ""
	}
	header = contentSecurityPolicyHeader
	if mode == cspReportOnly {
		header = contentSecurityPolicyReportOnlyHeader
	}
	if custom := strings.TrimSpace(viper.GetString(cspPolicyENV)); custom != "" {
		return header, custom
	}
	return header, buildContentSecurityPolicy(h.cspProviderOrigins(r), scriptHashes)
}
