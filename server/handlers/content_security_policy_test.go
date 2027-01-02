package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meshery/meshery/server/models"
	"github.com/spf13/viper"
)

// directive returns the value of the named directive in policy, and whether it
// is present.
func directive(policy, name string) (string, bool) {
	for _, d := range strings.Split(policy, ";") {
		d = strings.TrimSpace(d)
		if d == name {
			return "", true
		}
		if strings.HasPrefix(d, name+" ") {
			return strings.TrimPrefix(d, name+" "), true
		}
	}
	return "", false
}

func hasSource(value, source string) bool {
	for _, f := range strings.Fields(value) {
		if f == source {
			return true
		}
	}
	return false
}

func setCSPEnv(t *testing.T, mode, policy string) {
	t.Helper()
	prevMode, prevPolicy := viper.Get(cspModeENV), viper.Get(cspPolicyENV)
	viper.Set(cspModeENV, mode)
	viper.Set(cspPolicyENV, policy)
	t.Cleanup(func() {
		viper.Set(cspModeENV, prevMode)
		viper.Set(cspPolicyENV, prevPolicy)
	})
}

func remoteProvider(name, url string) *models.RemoteProvider {
	p := &models.RemoteProvider{}
	p.ProviderName = name
	p.ProviderURL = url
	return p
}

func TestBuildContentSecurityPolicy_Defaults(t *testing.T) {
	policy := buildContentSecurityPolicy(nil, nil)

	for name, want := range map[string]string{
		"object-src":      "'none'",
		"base-uri":        "'self'",
		"frame-ancestors": "'self'",
		"default-src":     "'self'",
		"style-src":       "'self' 'unsafe-inline'",
	} {
		if got, ok := directive(policy, name); !ok || got != want {
			t.Errorf("%s: expected %q, got %q (present=%v) in %q", name, want, got, ok, policy)
		}
	}

	script, _ := directive(policy, "script-src")
	if hasSource(script, "'unsafe-inline'") {
		t.Errorf("script-src must not allow 'unsafe-inline': %q", script)
	}
	for _, s := range []string{"'self'", "'unsafe-eval'", "'wasm-unsafe-eval'", "https://www.googletagmanager.com", "https://*.google-analytics.com"} {
		if !hasSource(script, s) {
			t.Errorf("script-src missing %s: %q", s, script)
		}
	}
	connect, _ := directive(policy, "connect-src")
	for _, s := range []string{"'self'", "ws:", "wss:", "https:"} {
		if !hasSource(connect, s) {
			t.Errorf("connect-src missing %s: %q", s, connect)
		}
	}
	if _, ok := directive(policy, "form-action"); ok {
		t.Errorf("form-action must be omitted: %q", policy)
	}
	if worker, _ := directive(policy, "worker-src"); !hasSource(worker, "blob:") {
		t.Errorf("worker-src must allow blob: %q", worker)
	}
}

func TestBuildContentSecurityPolicy_ProviderOrigins(t *testing.T) {
	policy := buildContentSecurityPolicy([]string{"https://cloud.layer5.io", "http://localhost:9876", "https://cloud.layer5.io", ""}, nil)
	for _, name := range []string{"script-src", "connect-src", "img-src", "frame-src"} {
		v, _ := directive(policy, name)
		for _, o := range []string{"https://cloud.layer5.io", "http://localhost:9876"} {
			if !hasSource(v, o) {
				t.Errorf("%s missing %s: %q", name, o, v)
			}
		}
		if strings.Count(v, "https://cloud.layer5.io") != 1 {
			t.Errorf("%s lists a duplicate origin: %q", name, v)
		}
	}
}

func TestProviderOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://cloud.layer5.io":           "https://cloud.layer5.io",
		"https://cloud.layer5.io/api/x?y=1": "https://cloud.layer5.io",
		" http://localhost:9876/ ":          "http://localhost:9876",
		"":                                  "",
		"javascript:alert(1)":               "",
		"cloud.layer5.io":                   "",
		"ftp://host":                        "",
		"http://[::1]:9876/x":               "http://[::1]:9876",
		"https://[2001:db8::1]":             "https://[2001:db8::1]",
		"http://127.0.0.1:8080":             "http://127.0.0.1:8080",
		"https://user:pw@cloud.layer5.io/":  "https://cloud.layer5.io",
		"https://evil.com;script-src":       "",
		"https://evil.com';x":               "",
		"https://evil\".com":                "",
		"https://a.com,b.com":               "",
		"https://a b.com":                   "",
		"https://exa_mple.com":              "",
		"https://[::1%25eth0]":              "",
		"https://host:99999":                "",
		"https://host:abc":                  "",
		"https://":                          "",
	} {
		if got := providerOrigin(in); got != want {
			t.Errorf("providerOrigin(%q) = %q, want %q", in, got, want)
		}
	}
}

func serveUIWithProviders(t *testing.T, h *Handler, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeUI(rec, req, "", newUITestDir(t))
	return rec
}

func TestServeUI_SetsContentSecurityPolicy(t *testing.T) {
	setCSPEnv(t, "", "")
	h := newTestHandler(t, map[string]models.Provider{"Remote": remoteProvider("Remote", "https://cloud.layer5.io/")}, "")

	for _, path := range []string{"/", "/_next/static/chunks/x.js", "/missing"} {
		rec := serveUIWithProviders(t, h, httptest.NewRequest(http.MethodGet, path, nil))
		csp := rec.Header().Get("Content-Security-Policy")
		if csp == "" {
			t.Fatalf("%s: Content-Security-Policy header missing (status %d)", path, rec.Code)
		}
		for _, want := range []string{"object-src 'none'", "base-uri 'self'", "frame-ancestors 'self'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: policy missing %q: %s", path, want, csp)
			}
		}
		if script, _ := directive(csp, "script-src"); hasSource(script, "'unsafe-inline'") || !hasSource(script, "https://cloud.layer5.io") {
			t.Errorf("%s: unexpected script-src %q", path, script)
		}
	}
}

func TestServeUI_ContentSecurityPolicyScopedToSelectedProvider(t *testing.T) {
	setCSPEnv(t, "", "")
	h := newTestHandler(t, map[string]models.Provider{
		"Alpha": remoteProvider("Alpha", "https://alpha.example"),
		"Beta":  remoteProvider("Beta", "https://beta.example"),
	}, "")

	// No selection (provider chooser): every registered provider is allowed.
	rec := serveUIWithProviders(t, h, httptest.NewRequest(http.MethodGet, "/", nil))
	script, _ := directive(rec.Header().Get("Content-Security-Policy"), "script-src")
	if !hasSource(script, "https://alpha.example") || !hasSource(script, "https://beta.example") {
		t.Errorf("chooser should allow all providers: %q", script)
	}

	// Selected via cookie: only that provider.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: h.config.ProviderCookieName, Value: "Alpha"})
	rec = serveUIWithProviders(t, h, req)
	script, _ = directive(rec.Header().Get("Content-Security-Policy"), "script-src")
	if !hasSource(script, "https://alpha.example") || hasSource(script, "https://beta.example") {
		t.Errorf("selected provider should be the only origin: %q", script)
	}
}

func TestServeUI_ContentSecurityPolicyDisabledByEnv(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	for _, mode := range []string{"off", "OFF", "false", "0", "disabled"} {
		setCSPEnv(t, mode, "")
		rec := serveUIWithProviders(t, h, httptest.NewRequest(http.MethodGet, "/", nil))
		if got := rec.Header().Get("Content-Security-Policy"); got != "" {
			t.Errorf("%s=%s: expected no header, got %q", cspModeENV, mode, got)
		}
	}
	// Disabling wins over a custom policy.
	setCSPEnv(t, "off", "default-src 'none'")
	rec := serveUIWithProviders(t, h, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Content-Security-Policy"); got != "" {
		t.Errorf("expected disable to win over custom policy, got %q", got)
	}
}

func TestBuildContentSecurityPolicy_EmbedSources(t *testing.T) {
	policy := buildContentSecurityPolicy(nil, nil)
	script, _ := directive(policy, "script-src")
	for _, s := range []string{
		"https://cdn.jsdelivr.net/npm/cytoscape@3.27.0/",
		"https://cdn.jsdelivr.net/npm/heap@0.2.7/",
		"https://cdn.jsdelivr.net/npm/lodash@4.17.21/",
	} {
		if !hasSource(script, s) {
			t.Errorf("script-src missing %s: %q", s, script)
		}
	}
	for _, f := range strings.Fields(script) {
		if strings.HasPrefix(f, "https://cdn.jsdelivr.net") && !strings.HasSuffix(f, "/") {
			t.Errorf("jsdelivr source must be path-scoped, got %q", f)
		}
	}
	frame, _ := directive(policy, "frame-src")
	for _, s := range []string{"https://www.youtube.com", "https://www.youtube-nocookie.com", "https://www.googletagmanager.com"} {
		if !hasSource(frame, s) {
			t.Errorf("frame-src missing %s: %q", s, frame)
		}
	}
}

func TestServeUI_ContentSecurityPolicyUnknownProviderFallsBackToAll(t *testing.T) {
	setCSPEnv(t, "", "")
	h := newTestHandler(t, map[string]models.Provider{
		"Alpha": remoteProvider("Alpha", "https://alpha.example"),
		"Beta":  remoteProvider("Beta", "https://beta.example"),
	}, "")
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: h.config.ProviderCookieName, Value: "NoSuchProvider"})
	rec := serveUIWithProviders(t, h, req)
	script, _ := directive(rec.Header().Get("Content-Security-Policy"), "script-src")
	if !hasSource(script, "https://alpha.example") || !hasSource(script, "https://beta.example") {
		t.Errorf("unknown provider cookie should allow every provider: %q", script)
	}
}

// A typed-nil registry entry must not panic the chooser's policy build, and it
// contributes no origin.
func TestServeUI_ContentSecurityPolicySkipsTypedNilProvider(t *testing.T) {
	setCSPEnv(t, "", "")
	var typedNil *models.RemoteProvider
	h := newTestHandler(t, map[string]models.Provider{
		"Alpha":  remoteProvider("Alpha", "https://alpha.example"),
		"Broken": typedNil,
	}, "")
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := serveUIWithProviders(t, h, req)
	script, _ := directive(rec.Header().Get("Content-Security-Policy"), "script-src")
	if !hasSource(script, "https://alpha.example") {
		t.Errorf("healthy provider origin missing from the policy: %q", script)
	}
}

func TestServeUI_ContentSecurityPolicyReportOnly(t *testing.T) {
	setCSPEnv(t, "report-only", "")
	h := newTestHandler(t, map[string]models.Provider{}, "")
	rec := serveUIWithProviders(t, h, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Content-Security-Policy"); got != "" {
		t.Errorf("report-only must not send the enforcing header, got %q", got)
	}
	if got := rec.Header().Get("Content-Security-Policy-Report-Only"); !strings.Contains(got, "object-src 'none'") {
		t.Errorf("report-only header missing or wrong: %q", got)
	}
}

func TestServeUI_ContentSecurityPolicyUnrecognizedModeKeepsEnforcing(t *testing.T) {
	h := newTestHandler(t, map[string]models.Provider{}, "")
	// "none" is no longer an off switch; a typo must not silently drop the policy.
	for _, mode := range []string{"none", "reportonly", "of"} {
		setCSPEnv(t, mode, "")
		rec := serveUIWithProviders(t, h, httptest.NewRequest(http.MethodGet, "/", nil))
		if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "object-src 'none'") {
			t.Errorf("%s=%s: expected enforced policy, got %q", cspModeENV, mode, got)
		}
		if got := rec.Header().Get("Content-Security-Policy-Report-Only"); got != "" {
			t.Errorf("%s=%s: unexpected report-only header %q", cspModeENV, mode, got)
		}
	}
}

func TestServeUI_ContentSecurityPolicyRejectsUnsafeProviderURL(t *testing.T) {
	setCSPEnv(t, "", "")
	h := newTestHandler(t, map[string]models.Provider{
		"Bad":  remoteProvider("Bad", "https://evil.example;script-src *"),
		"Bad2": remoteProvider("Bad2", "https://evil.example' 'unsafe-inline"),
		"Good": remoteProvider("Good", "https://good.example/path"),
	}, "")
	rec := serveUIWithProviders(t, h, httptest.NewRequest(http.MethodGet, "/", nil))
	csp := rec.Header().Get("Content-Security-Policy")
	if strings.Contains(csp, "evil") || strings.Contains(csp, "*;") || strings.Count(csp, "'unsafe-inline'") != 1 {
		t.Errorf("unsafe provider URL leaked into policy: %s", csp)
	}
	if script, _ := directive(csp, "script-src"); !hasSource(script, "https://good.example") {
		t.Errorf("valid provider origin missing: %q", script)
	}
}

func TestServeUI_ContentSecurityPolicyOverriddenByEnv(t *testing.T) {
	setCSPEnv(t, "", "  default-src 'none'  ")
	h := newTestHandler(t, map[string]models.Provider{}, "")
	rec := serveUIWithProviders(t, h, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Content-Security-Policy"); got != "default-src 'none'" {
		t.Errorf("expected custom policy, got %q", got)
	}
}
