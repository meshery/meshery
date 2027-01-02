package handlers

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/meshery/meshery/server/models"
)

func b64sha256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func TestInlineScriptHashes(t *testing.T) {
	html := []byte(`<html><head>
<script src="/a.js"></script>
<script id="__NEXT_DATA__" type="application/json">{"a":1}</script>
<script>boot(1)</script>
<script async>boot(2)</script>
<script></script>
</head></html>`)
	got := inlineScriptHashes(html)
	want := []string{
		"'sha256-" + b64sha256("boot(1)") + "'",
		"'sha256-" + b64sha256("boot(2)") + "'",
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("inlineScriptHashes = %v, want %v", got, want)
	}
}

func quoted(s string) string { return "'sha256-" + b64sha256(s) + "'" }

func TestInlineScriptHashes_Parsing(t *testing.T) {
	for name, tc := range map[string]struct {
		html string
		want []string
	}{
		"uppercase tag and attrs":      {`<SCRIPT TYPE="Text/JavaScript">a()</SCRIPT>`, []string{quoted("a()")}},
		"module":                       {`<script type="module">import "x"</script>`, []string{quoted(`import "x"`)}},
		"empty type":                   {`<script type="">b()</script>`, []string{quoted("b()")}},
		"mime parameters":              {`<script type="text/javascript; charset=utf-8">c()</script>`, []string{quoted("c()")}},
		"application/json skipped":     {`<script type="application/json">{"a":1}</script>`, nil},
		"ld+json skipped":              {`<script type="application/ld+json">{}</script>`, nil},
		"importmap skipped":            {`<script type="importmap">{}</script>`, nil},
		"src skipped":                  {`<script src="/a.js">ignored()</script>`, nil},
		"uppercase SRC skipped":        {`<script SRC="/a.js">ignored()</script>`, nil},
		"data-src is not src":          {`<script data-src="/a.js">d()</script>`, []string{quoted("d()")}},
		"inside template skipped":      {`<template><script>t()</script></template><script>after()</script>`, []string{quoted("after()")}},
		"nested template skipped":      {`<template><template></template><script>t()</script></template><script>x()</script>`, []string{quoted("x()")}},
		"whitespace only skipped":      {"<script>  \n </script>", nil},
		"script text keeps angle text": {`<script>if (a<b && c>d) { e("</div>") }</script>`, []string{quoted(`if (a<b && c>d) { e("</div>") }`)}},
	} {
		got := inlineScriptHashes([]byte(tc.html))
		if len(got) != len(tc.want) {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: got %v, want %v", name, got, tc.want)
			}
		}
	}
}

// Browsers normalize CRLF and lone CR to LF before hashing inline script text.
func TestInlineScriptHashes_NormalizesLineEndings(t *testing.T) {
	want := quoted("a();\nb();\nc();")
	for name, body := range map[string]string{"crlf": "a();\r\nb();\r\nc();", "cr": "a();\rb();\rc();", "lf": "a();\nb();\nc();"} {
		got := inlineScriptHashes([]byte("<script>" + body + "</script>"))
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s: got %v, want %s", name, got, want)
		}
	}
}

// The cache is keyed on size and mtime: a rewrite of the same size with a new
// mtime must be re-hashed.
func TestServeUI_ContentSecurityPolicyHashRefreshOnSameSizeNewMtime(t *testing.T) {
	setCSPEnv(t, "", "")
	h := newTestHandler(t, map[string]models.Provider{}, "")
	dir := newUITestDir(t)
	index := filepath.Join(dir, "index.html")
	write := func(body string, mtime time.Time) {
		t.Helper()
		if err := os.WriteFile(index, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(index, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	serve := func() string {
		rec := httptest.NewRecorder()
		h.ServeUI(rec, httptest.NewRequest(http.MethodGet, "/", nil), "", dir)
		script, _ := directive(rec.Header().Get("Content-Security-Policy"), "script-src")
		return script
	}

	now := time.Now().Truncate(time.Second)
	write("<script>aaaa()</script>", now)
	if s := serve(); !hasSource(s, quoted("aaaa()")) {
		t.Fatalf("first hash missing: %q", s)
	}
	write("<script>bbbb()</script>", now.Add(time.Minute)) // same size, new mtime
	if s := serve(); !hasSource(s, quoted("bbbb()")) || hasSource(s, quoted("aaaa()")) {
		t.Errorf("hash not refreshed for same-size rewrite: %q", s)
	}
}

// A document's inline bootstrap script is allowed by hash, without
// 'unsafe-inline'; rewriting the document refreshes the cached hash.
func TestServeUI_ContentSecurityPolicyHashesDocumentInlineScript(t *testing.T) {
	setCSPEnv(t, "", "")
	h := newTestHandler(t, map[string]models.Provider{}, "")
	dir := newUITestDir(t)
	index := filepath.Join(dir, "index.html")
	page := `<!doctype html><script>boot("x")</script><script id="__NEXT_DATA__" type="application/json">{}</script>`
	if err := os.WriteFile(index, []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	h.ServeUI(rec, httptest.NewRequest(http.MethodGet, "/", nil), "", dir)
	script, _ := directive(rec.Header().Get("Content-Security-Policy"), "script-src")
	if !hasSource(script, "'sha256-"+b64sha256(`boot("x")`)+"'") {
		t.Errorf("script-src missing hash of inline script: %q", script)
	}
	if hasSource(script, "'unsafe-inline'") || strings.Count(script, "sha256-") != 1 {
		t.Errorf("unexpected script-src %q", script)
	}

	if err := os.WriteFile(index, []byte(`<script>other()</script> `), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.ServeUI(rec, httptest.NewRequest(http.MethodGet, "/", nil), "", dir)
	script, _ = directive(rec.Header().Get("Content-Security-Policy"), "script-src")
	if !hasSource(script, "'sha256-"+b64sha256("other()")+"'") || strings.Count(script, "sha256-") != 1 {
		t.Errorf("hash not refreshed after rewrite: %q", script)
	}
}
