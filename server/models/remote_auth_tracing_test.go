package models

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meshery/meshkit/tracing"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/oauth2"
)

func initTestTracer(t *testing.T) *sdktrace.TracerProvider {
	t.Helper()

	// InitTracer replaces the process-wide tracer provider and propagator. Restore
	// both after the test so later tests never see a shut-down provider.
	previousProvider := otel.GetTracerProvider()
	previousPropagator := otel.GetTextMapPropagator()

	// InitTracer is what the server uses at startup: it installs the global tracer
	// provider and the W3C trace context propagator. The exporter connects lazily,
	// so the collector endpoint is never contacted by this test.
	tp, err := tracing.InitTracer(context.Background(), tracing.Config{
		ServiceName: "remote-auth-test",
		Endpoint:    "127.0.0.1:1",
		Insecure:    true,
	})
	if err != nil {
		t.Fatalf("init tracer: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = tp.Shutdown(ctx)
		otel.SetTracerProvider(previousProvider)
		otel.SetTextMapPropagator(previousPropagator)
	})
	return tp
}

// Key retrieval has no request context, so it must still emit trace headers via
// remoteAuthClient's wrapped transport.
func TestUpdateJWKs_PropagatesTraceContext(t *testing.T) {
	initTestTracer(t)

	gotTraceparent := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/keys" {
			http.NotFound(w, r)
			return
		}
		gotTraceparent <- r.Header.Get("traceparent")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"keys":[]}`))
	}))
	t.Cleanup(srv.Close)

	provider := newTestRemoteProvider(t, srv.URL)
	if err := provider.UpdateJWKs(); err != nil {
		t.Fatalf("UpdateJWKs: %v", err)
	}

	got := <-gotTraceparent
	parts := strings.Split(got, "-")
	if len(parts) != 4 {
		t.Fatalf("traceparent = %q, want 4 dash-separated fields", got)
	}
	traceID, err := trace.TraceIDFromHex(parts[1])
	if err != nil || !traceID.IsValid() {
		t.Fatalf("traceparent = %q, want valid trace ID (err=%v)", got, err)
	}
}

// refreshToken carries the caller's context into a copy of remoteAuthClient, so the
// outbound /refresh request must continue the incoming trace rather than starting
// an unrelated root span.
func TestRefreshToken_PropagatesCallerTraceContext(t *testing.T) {
	tp := initTestTracer(t)

	gotTraceparent := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTraceparent <- r.Header.Get("traceparent")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"token":"fresh-token"}`))
	}))
	t.Cleanup(srv.Close)

	ctx, span := tp.Tracer("remote-auth-test").Start(context.Background(), "parent-request")
	defer span.End()
	wantTraceID := span.SpanContext().TraceID().String()

	provider := newTestRemoteProvider(t, srv.URL)
	if _, err := provider.refreshToken(ctx, "old-token"); err != nil {
		t.Fatalf("refreshToken: %v", err)
	}

	got := <-gotTraceparent
	parts := strings.Split(got, "-")
	if len(parts) != 4 || parts[1] != wantTraceID {
		t.Fatalf("traceparent = %q, want trace ID %s", got, wantTraceID)
	}
}

// revokeToken carries the caller's context into authHTTPClient().Do, so the
// outbound /revoke request must continue the incoming trace.
func TestRevokeToken_PropagatesCallerTraceContext(t *testing.T) {
	tp := initTestTracer(t)

	gotTraceparent := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTraceparent <- r.Header.Get("traceparent")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	ctx, span := tp.Tracer("remote-auth-test").Start(context.Background(), "parent-request")
	defer span.End()
	wantTraceID := span.SpanContext().TraceID().String()

	provider := newTestRemoteProvider(t, srv.URL)
	token := encodeTestToken(t, oauth2.Token{RefreshToken: "refresh-token"})
	if err := provider.revokeToken(ctx, token); err != nil {
		t.Fatalf("revokeToken: %v", err)
	}

	got := <-gotTraceparent
	parts := strings.Split(got, "-")
	if len(parts) != 4 || parts[1] != wantTraceID {
		t.Fatalf("traceparent = %q, want trace ID %s", got, wantTraceID)
	}
}

// introspectToken carries the caller's context into authHTTPClient().Do, so the
// outbound /introspect request must continue the incoming trace.
func TestIntrospectToken_PropagatesCallerTraceContext(t *testing.T) {
	tp := initTestTracer(t)

	gotTraceparent := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTraceparent <- r.Header.Get("traceparent")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	ctx, span := tp.Tracer("remote-auth-test").Start(context.Background(), "parent-request")
	defer span.End()
	wantTraceID := span.SpanContext().TraceID().String()

	provider := newTestRemoteProvider(t, srv.URL)
	token := encodeTestToken(t, oauth2.Token{AccessToken: "access-token"})
	if err := provider.introspectToken(ctx, token); err != nil {
		t.Fatalf("introspectToken: %v", err)
	}

	got := <-gotTraceparent
	parts := strings.Split(got, "-")
	if len(parts) != 4 || parts[1] != wantTraceID {
		t.Fatalf("traceparent = %q, want trace ID %s", got, wantTraceID)
	}
}
