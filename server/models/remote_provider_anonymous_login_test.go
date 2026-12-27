package models

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	mkerrors "github.com/meshery/meshkit/errors"
	"github.com/meshery/meshkit/logger"
)

// resolveProviderURL is the configuration boundary for the anonymous login
// flow: values that url.Parse accepts but that cannot address a remote
// endpoint must still be rejected here as URL errors, not surfaced later as
// connectivity failures.
func TestResolveProviderURL(t *testing.T) {
	valid := []struct {
		name       string
		url        string
		wantScheme string
		wantString string
	}{
		{name: "https", url: "https://cloud.meshery.io", wantScheme: "https", wantString: "https://cloud.meshery.io"},
		{name: "with path", url: "http://localhost:9081/provider", wantScheme: "http", wantString: "http://localhost:9081/provider"},
		{name: "mixed case http", url: "HTTP://cloud.meshery.io", wantScheme: "http", wantString: "http://cloud.meshery.io"},
		{name: "mixed case https", url: "HtTpS://cloud.meshery.io", wantScheme: "https", wantString: "https://cloud.meshery.io"},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			parsed, err := resolveProviderURL(tc.url)
			if err != nil {
				t.Fatalf("expected %q to resolve, got %v", tc.url, err)
			}
			if parsed.Scheme != tc.wantScheme {
				t.Fatalf("expected scheme %q, got %q", tc.wantScheme, parsed.Scheme)
			}
			if parsed.String() != tc.wantString {
				t.Fatalf("expected %q to resolve as %q, got %q", tc.url, tc.wantString, parsed.String())
			}
		})
	}

	invalid := []struct {
		name string
		url  string
	}{
		{name: "control character", url: "http://\x7f"},
		{name: "empty", url: ""},
		{name: "relative path", url: "/meshery"},
		{name: "hostless scheme", url: "https:"},
		{name: "missing scheme", url: "cloud.meshery.io"},
		{name: "unsupported scheme", url: "ftp://cloud.meshery.io"},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			parsed, err := resolveProviderURL(tc.url)
			if err == nil {
				t.Fatalf("expected %q to be rejected, got %v", tc.url, parsed)
			}
			if code := mkerrors.GetCode(err); code != ErrUrlParseCode {
				t.Fatalf("expected error code %q, got %q (%v)", ErrUrlParseCode, code, err)
			}
		})
	}
}

func TestResolveProviderURLRedactsUserinfoFromErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		url     string
		secrets []string
	}{
		{name: "unsupported scheme", url: "ftp://alice:s3cret@cloud.meshery.io"},
		{name: "missing host", url: "https://alice:s3cret@"},
		{name: "unparseable", url: "https://alice:s3cret@cloud.meshery.io/\x7f"},
		{name: "unparseable username with at", url: "https://alice@corp.com:s3cret@cloud.meshery.io/\x7f", secrets: []string{"alice", "corp.com", "s3cret"}},
		{name: "unparseable password with at", url: "https://alice:p@ssword@cloud.meshery.io/\x7f", secrets: []string{"alice", "p@ssword", "ssword"}},
		{name: "opaque http", url: "http:alice:s3cret@cloud.meshery.io"},
		{name: "opaque ftp", url: "ftp:alice:s3cret@cloud.meshery.io"},
		{name: "unparseable opaque", url: "http:alice:s3cret@cloud.meshery.io/\x7f"},
		{name: "unparseable protocol relative", url: "//alice:s3cret@cloud.meshery.io/\x7f"},
		{name: "schemeless user and pass", url: "alice:s3cret@cloud.meshery.io"},
		{name: "unparseable schemeless user and pass", url: "alice:s3cret@cloud.meshery.io/\x7f"},
		{name: "schemeless user only", url: "alice@cloud.meshery.io"},
		{name: "unparseable schemeless user only", url: "alice@cloud.meshery.io/\x7f"},
		{name: "schemeless user with at", url: "alice@corp.com:s3cret@cloud.meshery.io", secrets: []string{"alice", "corp.com", "s3cret"}},
		{name: "schemeless with scheme in query", url: "alice:s3cret@cloud.meshery.io?next=http://example.com"},
		{name: "schemeless before scheme delimiter", url: "alice:s3cret@http://example.com"},
		{name: "double scheme http https", url: "http:https://alice:s3cret@cloud.meshery.io"},
		{name: "double scheme unknown", url: "foo:bar://alice:s3cret@cloud.meshery.io", secrets: []string{"foo", "bar", "alice", "s3cret"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resolveProviderURL(tc.url)
			if err == nil {
				t.Fatalf("expected %q to be rejected", tc.url)
			}
			if code := mkerrors.GetCode(err); code != ErrUrlParseCode {
				t.Fatalf("expected error code %q, got %q (%v)", ErrUrlParseCode, code, err)
			}
			secrets := tc.secrets
			if len(secrets) == 0 {
				secrets = []string{"alice", "s3cret"}
			}
			message := err.Error()
			for _, secret := range secrets {
				if strings.Contains(message, secret) {
					t.Fatalf("error message %q leaked userinfo %q", message, secret)
				}
			}
		})
	}
}

func TestRedactURLErrors(t *testing.T) {
	t.Run("http.NewRequest error wrapped in ErrDoRequest", func(t *testing.T) {
		rawURL := "https://alice@corp.com:s3cret@cloud.meshery.io/\x7f"
		_, err := http.NewRequest(http.MethodPost, rawURL, nil)
		if err == nil {
			t.Fatal("expected http.NewRequest to reject control character URL")
		}
		err = redactURLErrors(err)
		wrapped := ErrDoRequest(err, http.MethodPost, redactedProviderOrigin(rawURL))
		message := wrapped.Error()
		for _, secret := range []string{"alice", "corp.com", "s3cret", "cloud.meshery.io"} {
			if strings.Contains(message, secret) {
				t.Fatalf("error message %q leaked %q", message, secret)
			}
		}
		if !strings.Contains(message, redactedProviderURLPlaceholder) {
			t.Fatalf("error message %q should use placeholder %q", message, redactedProviderURLPlaceholder)
		}
	})

	t.Run("nested url.Error chain wrapped in ErrUnreachableRemoteProvider", func(t *testing.T) {
		inner := &url.Error{
			Op:  http.MethodGet,
			URL: "https://bob:p@ssword@inner.meshery.io/callback",
			Err: errors.New("connection reset"),
		}
		outer := &url.Error{
			Op:  http.MethodPost,
			URL: "https://alice:s3cret@outer.meshery.io/api/user",
			Err: fmt.Errorf("redirect failed: %w", inner),
		}
		wrapped := ErrUnreachableRemoteProvider(redactURLErrors(outer))
		message := wrapped.Error()
		for _, secret := range []string{"alice", "s3cret", "bob", "p@ssword", "ssword", "/api/user", "/callback"} {
			if strings.Contains(message, secret) {
				t.Fatalf("error message %q leaked %q", message, secret)
			}
		}
		for _, origin := range []string{"https://outer.meshery.io", "https://inner.meshery.io"} {
			if !strings.Contains(message, origin) {
				t.Fatalf("error message %q should retain origin %q", message, origin)
			}
		}
	})

	t.Run("double scheme url drops path and userinfo", func(t *testing.T) {
		err := &url.Error{
			Op:  http.MethodPost,
			URL: "https://https://alice:s3cret@cloud.meshery.io/api/user",
			Err: errors.New("no such host"),
		}
		wrapped := ErrUnreachableRemoteProvider(redactURLErrors(err))
		message := wrapped.Error()
		for _, secret := range []string{"alice", "s3cret", "cloud.meshery.io", "/api/user"} {
			if strings.Contains(message, secret) {
				t.Fatalf("error message %q leaked %q", message, secret)
			}
		}
		if !strings.Contains(message, "https://https") {
			t.Fatalf("error message %q should retain parsed origin", message)
		}
	})

	t.Run("empty url uses placeholder safely", func(t *testing.T) {
		err := &url.Error{
			Op:  http.MethodGet,
			URL: "",
			Err: errors.New(`missing header ""`),
		}
		got := redactURLErrors(err).Error()
		want := `GET "<redacted-url>": missing header ""`
		if got != want {
			t.Fatalf("expected %q, got %q", want, got)
		}
	})

	t.Run("longer nested url is replaced before shorter prefix", func(t *testing.T) {
		longURL := "https://alice:s3cret@cloud.meshery.io/api/user?token=xyz"
		shortURL := "https://alice:s3cret@cloud.meshery.io/api"
		inner := &url.Error{
			Op:  http.MethodGet,
			URL: longURL,
			Err: errors.New("failed request to " + longURL),
		}
		outer := &url.Error{
			Op:  http.MethodPost,
			URL: shortURL,
			Err: fmt.Errorf("redirect failed: %w", inner),
		}
		message := ErrUnreachableRemoteProvider(redactURLErrors(outer)).Error()
		for _, leaked := range []string{"alice", "s3cret", "/api", "/user", "token=xyz"} {
			if strings.Contains(message, leaked) {
				t.Fatalf("error message %q leaked %q", message, leaked)
			}
		}
		if !strings.Contains(message, "https://cloud.meshery.io") {
			t.Fatalf("error message %q should retain safe origin", message)
		}
	})

	t.Run("port-only authority uses placeholder", func(t *testing.T) {
		rawURL := "https://alice:s3cret@:8080/secret"
		err := &url.Error{
			Op:  http.MethodPost,
			URL: rawURL,
			Err: errors.New("dial failed for " + rawURL),
		}
		message := ErrUnreachableRemoteProvider(redactURLErrors(err)).Error()
		for _, leaked := range []string{"alice", "s3cret", ":8080", "/secret", "https://:8080"} {
			if strings.Contains(message, leaked) {
				t.Fatalf("error message %q leaked %q", message, leaked)
			}
		}
		if !strings.Contains(message, redactedProviderURLPlaceholder) {
			t.Fatalf("error message %q should use placeholder %q", message, redactedProviderURLPlaceholder)
		}
	})
}

// The rejected provider URL must fail closed with the error redirect and, for
// values url.Parse rejects outright, must not panic the handler.
func TestInterceptLoginAndInitiateAnonymousUserSessionUnusableProviderURL(t *testing.T) {
	for _, providerURL := range []string{"http://\x7f", "", "/meshery"} {
		t.Run(providerURL, func(t *testing.T) {
			provider := newTestRemoteProvider(t, providerURL)
			provider.ProviderProperties = ProviderProperties{
				ProviderURL: providerURL,
				Capabilities: Capabilities{
					{Feature: PersistAnonymousUser, Endpoint: "/api/user"},
				},
			}

			req := httptest.NewRequest(http.MethodGet, "/login", nil)
			req = req.WithContext(context.WithValue(context.Background(), MesheryServerURL, "http://meshery.test"))
			res := httptest.NewRecorder()

			defer func() {
				if recovered := recover(); recovered != nil {
					t.Fatalf("handler panicked on provider URL %q: %v", providerURL, recovered)
				}
			}()

			provider.InterceptLoginAndInitiateAnonymousUserSession(req, res)

			if res.Code != http.StatusFound {
				t.Fatalf("expected redirect status %d, got %d", http.StatusFound, res.Code)
			}
			if location := res.Header().Get("Location"); location != "/error" {
				t.Fatalf("expected redirect to /error, got %q", location)
			}
		})
	}
}

type anonymousLoginCaptureLogger struct {
	logger.Handler
	warnings []string
	errors   []error
}

func (l *anonymousLoginCaptureLogger) Warnf(format string, args ...interface{}) {
	l.warnings = append(l.warnings, fmt.Sprintf(format, args...))
}

func (l *anonymousLoginCaptureLogger) Error(err error) {
	l.errors = append(l.errors, err)
}

func TestInterceptLoginWarnsForPlaintextNonLoopbackProvider(t *testing.T) {
	for _, tc := range []struct {
		name        string
		providerURL string
		wantWarning bool
	}{
		{name: "remote http", providerURL: "http://provider.example.com", wantWarning: true},
		{name: "remote http with userinfo", providerURL: "http://alice:s3cret@provider.example.com/secret/path?token=xyz", wantWarning: true},
		{name: "https remote", providerURL: "https://provider.example.com"},
		{name: "localhost", providerURL: "http://localhost:9081"},
		{name: "ipv4 loopback", providerURL: "http://127.0.0.1:9081"},
		{name: "ipv6 loopback", providerURL: "http://[::1]:9081"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := &anonymousLoginCaptureLogger{}
			provider := newTestRemoteProvider(t, tc.providerURL)
			provider.Log = log
			provider.ProviderProperties = ProviderProperties{ProviderURL: tc.providerURL}

			req := httptest.NewRequest(http.MethodGet, "/login", nil)
			req = req.WithContext(context.WithValue(context.Background(), MesheryServerURL, "http://meshery.test"))
			res := httptest.NewRecorder()

			provider.InterceptLoginAndInitiateAnonymousUserSession(req, res)

			if got := len(log.warnings) > 0; got != tc.wantWarning {
				t.Fatalf("expected warning=%v, got warnings %v", tc.wantWarning, log.warnings)
			}
			for _, warning := range log.warnings {
				if !strings.Contains(warning, "HTTPS") {
					t.Fatalf("warning %q should recommend HTTPS", warning)
				}
				for _, secret := range []string{"alice", "s3cret", "/secret/path", "token=xyz"} {
					if strings.Contains(warning, secret) {
						t.Fatalf("warning %q leaked %q", warning, secret)
					}
				}
				if !strings.Contains(warning, "http://provider.example.com") {
					t.Fatalf("warning %q should retain safe origin", warning)
				}
			}
		})
	}
}

func TestInterceptLoginRedactsUserinfoFromConnectionErrors(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to allocate a port: %v", err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("failed to close listener: %v", err)
	}

	log := &anonymousLoginCaptureLogger{}
	provider := newTestRemoteProvider(t, "http://alice:s3cret@"+addr)
	provider.Log = log
	provider.ProviderProperties = ProviderProperties{
		ProviderURL: provider.RemoteProviderURL,
		Capabilities: Capabilities{
			{Feature: PersistAnonymousUser, Endpoint: "/api/user"},
		},
	}

	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	req = req.WithContext(context.WithValue(context.Background(), MesheryServerURL, "http://meshery.test"))
	res := httptest.NewRecorder()

	provider.InterceptLoginAndInitiateAnonymousUserSession(req, res)

	if res.Code != http.StatusFound {
		t.Fatalf("expected redirect status %d, got %d", http.StatusFound, res.Code)
	}
	if len(log.errors) == 0 {
		t.Fatal("expected the connection failure to be logged")
	}
	for _, loggedErr := range log.errors {
		message := loggedErr.Error()
		for _, secret := range []string{"alice", "s3cret", "/api/user"} {
			if strings.Contains(message, secret) {
				t.Fatalf("logged error %q leaked %q", message, secret)
			}
		}
		if !strings.Contains(message, "http://"+addr) {
			t.Fatalf("logged error %q should retain safe origin %q", message, "http://"+addr)
		}
	}
}
