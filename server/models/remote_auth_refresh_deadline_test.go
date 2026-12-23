package models

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/meshery/meshery/server/models/httputil"
	"golang.org/x/oauth2"
)

// pendingBody is a response body that does not arrive: Read blocks until the
// request's context ends or the test releases it. reading is closed when the
// first Read starts.
type pendingBody struct {
	ctx     context.Context
	reading chan struct{}
	once    *sync.Once
	release <-chan struct{}
}

func (b pendingBody) Read([]byte) (int, error) {
	b.once.Do(func() { close(b.reading) })
	select {
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	case <-b.release:
		return 0, io.EOF
	}
}

func (pendingBody) Close() error { return nil }

type doRequestResult struct {
	resp *http.Response
	err  error
}

const refreshDeadlineTestWait = 3 * time.Second

func refreshableTestToken(t *testing.T) string {
	t.Helper()
	return encodeTestToken(t, oauth2.Token{
		AccessToken:  "expired-access-token",
		RefreshToken: "refresh-token",
		TokenType:    "Bearer",
	})
}

// unauthorizedTestClient answers every request with a complete 401.
func unauthorizedTestClient() *http.Client {
	return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusUnauthorized,
			Header:     http.Header{},
			Body:       io.NopCloser(strings.NewReader("unauthorized")),
			Request:    req,
		}, nil
	})}
}

// secondBodyPendingTestClient answers every request with a 401. The body of
// the second answer does not arrive before that request's context ends; the
// other answers are complete. reading is closed when the second body is first
// read.
func secondBodyPendingTestClient(reading chan struct{}) *http.Client {
	var requests atomic.Int32
	readingOnce := &sync.Once{}
	never := make(chan struct{})
	return &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		var body io.ReadCloser = io.NopCloser(strings.NewReader("unauthorized"))
		if requests.Add(1) == 2 {
			body = pendingBody{ctx: req.Context(), reading: reading, once: readingOnce, release: never}
		}
		return &http.Response{
			StatusCode: http.StatusUnauthorized,
			Header:     http.Header{},
			Body:       body,
			Request:    req,
		}, nil
	})}
}

func startDoRequest(t *testing.T, provider *RemoteProvider, ctx context.Context, token string) <-chan doRequestResult {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://provider.invalid/resource", nil)
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	results := make(chan doRequestResult, 1)
	go func() {
		resp, err := provider.DoRequest(req, token)
		results <- doRequestResult{resp: resp, err: err}
	}()
	return results
}

func awaitRefreshDeadlineSignal(t *testing.T, signal <-chan struct{}, failure string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(refreshDeadlineTestWait):
		t.Fatal(failure)
	}
}

func awaitDoRequestFailure(t *testing.T, results <-chan doRequestResult) error {
	t.Helper()
	select {
	case got := <-results:
		if got.resp != nil {
			t.Fatalf("DoRequest returned a response with status %d, want none", got.resp.StatusCode)
		}
		if got.err == nil {
			t.Fatal("DoRequest returned no error")
		}
		return got.err
	case <-time.After(refreshDeadlineTestWait):
		t.Fatal("DoRequest did not return")
		return nil
	}
}

// awaitRefreshFinished waits until no refresh for token is in flight, so that
// a test leaves no refresh running behind it.
func awaitRefreshFinished(t *testing.T, provider *RemoteProvider, token string) {
	t.Helper()
	provider.TokenStoreMut.Lock()
	call := provider.refreshCalls[tokenRefreshKey(token)]
	provider.TokenStoreMut.Unlock()
	if call == nil || call.done == nil {
		return
	}
	awaitRefreshDeadlineSignal(t, call.done, "the refresh did not finish")
}

func requireRefreshPathStatus(t *testing.T, err error, wantStatus int, wantRetryAfter string) {
	t.Helper()
	if status, ok := httputil.ProviderStatusCode(err); !ok || status != wantStatus {
		t.Fatalf("provider status = (%d, %t), want (%d, true): %v", status, ok, wantStatus, err)
	}
	retryAfter, ok := httputil.ProviderRetryAfterSeconds(err)
	if retryAfter != wantRetryAfter || ok != (wantRetryAfter != "") {
		t.Fatalf("Retry-After = (%q, %t), want %q: %v", retryAfter, ok, wantRetryAfter, err)
	}
}

// When the caller's context ends before a refresh is sent for it, the 401 is
// the only answer the provider has given, and DoRequest must keep it.
func TestRemoteProviderDoRequestKeepsUnauthorizedWhenContextEndsBeforeRefresh(t *testing.T) {
	newProvider := func(t *testing.T, requestClient *http.Client) (*RemoteProvider, *atomic.Int32) {
		t.Helper()
		refreshCalls := &atomic.Int32{}
		provider := newTestRemoteProvider(t, "http://provider.invalid")
		provider.requestHTTPClient = requestClient
		provider.refreshHTTPClient = &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			refreshCalls.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader(`{"token":"refreshed-token"}`)),
				Request:    req,
			}, nil
		})}
		return provider, refreshCalls
	}

	t.Run("while the 401 body is read", func(t *testing.T) {
		release := make(chan struct{})
		t.Cleanup(func() { close(release) })
		reading := make(chan struct{})
		var readingOnce sync.Once

		provider, refreshCalls := newProvider(t, &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusUnauthorized,
				Header:     http.Header{},
				Body:       pendingBody{ctx: req.Context(), reading: reading, once: &readingOnce, release: release},
				Request:    req,
			}, nil
		})})

		ctx := newControlledDeadlineContext()
		results := startDoRequest(t, provider, ctx, refreshableTestToken(t))

		awaitRefreshDeadlineSignal(t, reading, "DoRequest did not start reading the 401 body")
		ctx.expire()

		requireRefreshPathStatus(t, awaitDoRequestFailure(t, results), http.StatusUnauthorized, "")
		if got := refreshCalls.Load(); got != 0 {
			t.Fatalf("refresh requests = %d, want 0", got)
		}
	})

	t.Run("while waiting for the token store", func(t *testing.T) {
		provider, refreshCalls := newProvider(t, unauthorizedTestClient())

		// Hold the token store, so that the refresh passes its first context
		// check and is canceled before its second one.
		provider.TokenStoreMut.Lock()
		var unlockOnce sync.Once
		unlock := func() { unlockOnce.Do(provider.TokenStoreMut.Unlock) }
		t.Cleanup(unlock)

		baseCtx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ctx := &initialErrObservedContext{Context: baseCtx, checked: make(chan struct{})}
		results := startDoRequest(t, provider, ctx, refreshableTestToken(t))

		awaitRefreshDeadlineSignal(t, ctx.checked, "the refresh did not check the caller's context")
		cancel()
		unlock()

		requireRefreshPathStatus(t, awaitDoRequestFailure(t, results), http.StatusUnauthorized, "")
		if got := refreshCalls.Load(); got != 0 {
			t.Fatalf("refresh requests = %d, want 0", got)
		}
	})

	// A refresh that another caller started and that the provider has not
	// answered is no answer for a caller that never joined it: the 401 stays
	// the only answer that caller has.
	t.Run("while another caller's refresh is unanswered", func(t *testing.T) {
		released := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(released) }) }
		t.Cleanup(release)
		sent := make(chan struct{})
		var sentOnce sync.Once
		refreshCalls := &atomic.Int32{}
		lateBodyReading := make(chan struct{})

		provider := newTestRemoteProvider(t, "http://provider.invalid")
		provider.requestHTTPClient = secondBodyPendingTestClient(lateBodyReading)
		provider.refreshHTTPClient = &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			refreshCalls.Add(1)
			sentOnce.Do(func() { close(sent) })
			<-released
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{},
				Body:       io.NopCloser(strings.NewReader(`{"token":"refreshed-token"}`)),
				Request:    req,
			}, nil
		})}
		token := refreshableTestToken(t)

		// The first caller has no deadline and starts the refresh.
		first := startDoRequest(t, provider, context.Background(), token)
		awaitRefreshDeadlineSignal(t, sent, "the refresh was not sent")

		ctx := newControlledDeadlineContext()
		late := startDoRequest(t, provider, ctx, token)
		awaitRefreshDeadlineSignal(t, lateBodyReading, "the second caller did not start reading its 401 body")
		ctx.expire()

		requireRefreshPathStatus(t, awaitDoRequestFailure(t, late), http.StatusUnauthorized, "")
		if got := refreshCalls.Load(); got != 1 {
			t.Fatalf("refresh requests = %d, want 1", got)
		}

		// Let the refresh finish, so that the first caller is not left running.
		release()
		select {
		case got := <-first:
			if got.err != nil {
				t.Fatalf("the first caller failed: %v", got.err)
			}
			if got.resp != nil {
				_ = got.resp.Body.Close()
			}
		case <-time.After(refreshDeadlineTestWait):
			t.Fatal("the first caller did not return")
		}
	})

	// A refresh that was answered with a redirect has no status to report, so
	// it is no answer for a caller that never joined it either.
	t.Run("while another caller's refresh is answered with a redirect", func(t *testing.T) {
		released := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(released) }) }
		t.Cleanup(release)
		reading := make(chan struct{})
		readingOnce := &sync.Once{}
		refreshCalls := &atomic.Int32{}
		lateBodyReading := make(chan struct{})

		provider := newTestRemoteProvider(t, "http://provider.invalid")
		provider.requestHTTPClient = secondBodyPendingTestClient(lateBodyReading)
		provider.refreshHTTPClient = &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			refreshCalls.Add(1)
			header := http.Header{}
			header.Set("Location", "http://provider.invalid/login")
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     header,
				Body:       pendingBody{ctx: req.Context(), reading: reading, once: readingOnce, release: released},
				Request:    req,
			}, nil
		})}
		token := refreshableTestToken(t)

		// The first caller has no deadline and starts the refresh.
		first := startDoRequest(t, provider, context.Background(), token)
		awaitRefreshDeadlineSignal(t, reading, "the refresh did not start reading its answer")

		ctx := newControlledDeadlineContext()
		late := startDoRequest(t, provider, ctx, token)
		awaitRefreshDeadlineSignal(t, lateBodyReading, "the second caller did not start reading its 401 body")
		ctx.expire()

		requireRefreshPathStatus(t, awaitDoRequestFailure(t, late), http.StatusUnauthorized, "")
		if got := refreshCalls.Load(); got != 1 {
			t.Fatalf("refresh requests = %d, want 1", got)
		}

		// Let the refresh finish, so that the first caller is not left running.
		release()
		awaitDoRequestFailure(t, first)
	})
}

// A refresh that the provider refuses carries its status, and the Retry-After
// of a 429, in its headers. A caller whose context ends while the body of that
// answer is still being read must report them.
func TestRemoteProviderDoRequestKeepsRefreshRefusalWhenContextEndsDuringItsBody(t *testing.T) {
	type refusal struct {
		statusCode int
		retryAfter string
	}

	// newProvider returns a provider whose refresh is answered with the refusal
	// and a body that does not arrive until release is called.
	newProvider := func(t *testing.T, answer refusal) (provider *RemoteProvider, reading chan struct{}, release func(), refreshCalls *atomic.Int32) {
		t.Helper()
		released := make(chan struct{})
		var releaseOnce sync.Once
		release = func() { releaseOnce.Do(func() { close(released) }) }
		t.Cleanup(release)
		reading = make(chan struct{})
		readingOnce := &sync.Once{}
		refreshCalls = &atomic.Int32{}

		provider = newTestRemoteProvider(t, "http://provider.invalid")
		provider.requestHTTPClient = unauthorizedTestClient()
		provider.refreshHTTPClient = &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			refreshCalls.Add(1)
			header := http.Header{}
			if answer.retryAfter != "" {
				header.Set("Retry-After", answer.retryAfter)
			}
			return &http.Response{
				StatusCode: answer.statusCode,
				Header:     header,
				Body:       pendingBody{ctx: req.Context(), reading: reading, once: readingOnce, release: released},
				Request:    req,
			}, nil
		})}
		return provider, reading, release, refreshCalls
	}

	tests := []struct {
		name   string
		answer refusal
	}{
		{name: "429 with Retry-After", answer: refusal{statusCode: http.StatusTooManyRequests, retryAfter: "17"}},
		{name: "429 without Retry-After", answer: refusal{statusCode: http.StatusTooManyRequests}},
		{name: "403", answer: refusal{statusCode: http.StatusForbidden}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			provider, reading, release, refreshCalls := newProvider(t, tt.answer)
			token := refreshableTestToken(t)

			ctx := newControlledDeadlineContext()
			results := startDoRequest(t, provider, ctx, token)

			awaitRefreshDeadlineSignal(t, reading, "the refresh did not start reading its answer")
			ctx.expire()

			requireRefreshPathStatus(t, awaitDoRequestFailure(t, results), tt.answer.statusCode, tt.answer.retryAfter)
			if got := refreshCalls.Load(); got != 1 {
				t.Fatalf("refresh requests = %d, want 1", got)
			}

			release()
			awaitRefreshFinished(t, provider, token)
		})
	}

	t.Run("for a caller that joined the refresh", func(t *testing.T) {
		answer := refusal{statusCode: http.StatusTooManyRequests, retryAfter: "17"}
		provider, reading, release, refreshCalls := newProvider(t, answer)
		token := refreshableTestToken(t)

		// The first caller has no deadline and starts the refresh.
		first := startDoRequest(t, provider, context.Background(), token)
		awaitRefreshDeadlineSignal(t, reading, "the refresh did not start reading its answer")

		deadline := newControlledDeadlineContext()
		joined := &doneObservedContext{Context: deadline, observed: make(chan struct{})}
		type refreshResult struct {
			token string
			err   error
		}
		results := make(chan refreshResult, 1)
		go func() {
			newToken, err := provider.refreshTokenWithContext(joined, token)
			results <- refreshResult{token: newToken, err: err}
		}()

		awaitRefreshDeadlineSignal(t, joined.observed, "the second caller did not join the refresh")
		deadline.expire()

		select {
		case got := <-results:
			if got.token != "" {
				t.Fatalf("refresh returned token %q, want none", got.token)
			}
			if !errors.Is(got.err, context.DeadlineExceeded) {
				t.Fatalf("refresh error = %v, want %v", got.err, context.DeadlineExceeded)
			}
			requireRefreshPathStatus(t, got.err, answer.statusCode, answer.retryAfter)
		case <-time.After(refreshDeadlineTestWait):
			t.Fatal("the second caller did not return after its deadline")
		}

		// The first caller is still waiting and gets the same refusal once the
		// body has arrived.
		release()
		requireRefreshPathStatus(t, awaitDoRequestFailure(t, first), answer.statusCode, answer.retryAfter)
		if got := refreshCalls.Load(); got != 1 {
			t.Fatalf("refresh requests = %d, want 1", got)
		}
	})

	// A caller whose context ended before it could join the refresh is refused
	// with it all the same: the refusal is the provider's answer for its token,
	// and the 401 must not hide it.
	t.Run("for a caller whose context ended before it joined", func(t *testing.T) {
		answer := refusal{statusCode: http.StatusTooManyRequests, retryAfter: "17"}

		t.Run("while its 401 body was read", func(t *testing.T) {
			provider, reading, release, refreshCalls := newProvider(t, answer)
			lateBodyReading := make(chan struct{})
			provider.requestHTTPClient = secondBodyPendingTestClient(lateBodyReading)
			token := refreshableTestToken(t)

			// The first caller has no deadline and starts the refresh.
			first := startDoRequest(t, provider, context.Background(), token)
			awaitRefreshDeadlineSignal(t, reading, "the refresh did not start reading its answer")

			ctx := newControlledDeadlineContext()
			late := startDoRequest(t, provider, ctx, token)
			awaitRefreshDeadlineSignal(t, lateBodyReading, "the second caller did not start reading its 401 body")
			ctx.expire()

			requireRefreshPathStatus(t, awaitDoRequestFailure(t, late), answer.statusCode, answer.retryAfter)

			release()
			requireRefreshPathStatus(t, awaitDoRequestFailure(t, first), answer.statusCode, answer.retryAfter)
			if got := refreshCalls.Load(); got != 1 {
				t.Fatalf("refresh requests = %d, want 1", got)
			}
		})

		t.Run("while it waited for the token store", func(t *testing.T) {
			provider, reading, release, refreshCalls := newProvider(t, answer)
			token := refreshableTestToken(t)

			// The first caller has no deadline and starts the refresh.
			first := startDoRequest(t, provider, context.Background(), token)
			awaitRefreshDeadlineSignal(t, reading, "the refresh did not start reading its answer")

			// Hold the token store, so that the second caller passes its first
			// context check and is canceled before its second one.
			provider.TokenStoreMut.Lock()
			var unlockOnce sync.Once
			unlock := func() { unlockOnce.Do(provider.TokenStoreMut.Unlock) }
			t.Cleanup(unlock)

			baseCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx := &initialErrObservedContext{Context: baseCtx, checked: make(chan struct{})}
			late := startDoRequest(t, provider, ctx, token)

			awaitRefreshDeadlineSignal(t, ctx.checked, "the second caller did not check its context")
			cancel()
			unlock()

			requireRefreshPathStatus(t, awaitDoRequestFailure(t, late), answer.statusCode, answer.retryAfter)

			release()
			requireRefreshPathStatus(t, awaitDoRequestFailure(t, first), answer.statusCode, answer.retryAfter)
			if got := refreshCalls.Load(); got != 1 {
				t.Fatalf("refresh requests = %d, want 1", got)
			}
		})
	})
}

// A refresh that was sent and has not been answered has no status to report:
// its outcome is not known yet, so the caller's error must not claim the 401.
// The refresh goes on without the caller, and its token is kept.
func TestRemoteProviderDoRequestReportsNoStatusWhileRefreshIsUnanswered(t *testing.T) {
	released := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(released) }) }
	t.Cleanup(release)
	sent := make(chan struct{})
	var sentOnce sync.Once

	provider := newTestRemoteProvider(t, "http://provider.invalid")
	provider.requestHTTPClient = unauthorizedTestClient()
	provider.refreshHTTPClient = &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		sentOnce.Do(func() { close(sent) })
		<-released
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{},
			Body:       io.NopCloser(strings.NewReader(`{"token":"refreshed-token"}`)),
			Request:    req,
		}, nil
	})}

	token := refreshableTestToken(t)
	ctx := newControlledDeadlineContext()
	results := startDoRequest(t, provider, ctx, token)

	awaitRefreshDeadlineSignal(t, sent, "the refresh was not sent")
	ctx.expire()

	err := awaitDoRequestFailure(t, results)
	if status, ok := httputil.ProviderStatusCode(err); ok {
		t.Fatalf("provider status = %d, want none: %v", status, err)
	}

	release()
	awaitRefreshFinished(t, provider, token)
	provider.TokenStoreMut.Lock()
	stored := provider.TokenStore[token]
	provider.TokenStoreMut.Unlock()
	if stored != "refreshed-token" {
		t.Fatalf("token kept after the caller left = %q, want %q", stored, "refreshed-token")
	}
}

// performTokenRefresh does not need a refusal callback: a caller that does not
// care when a refusal becomes known passes nil and still gets the refusal.
func TestRemoteProviderPerformTokenRefreshWithoutRefusalCallback(t *testing.T) {
	provider := newTestRemoteProvider(t, "http://provider.invalid")
	provider.refreshHTTPClient = &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		header := http.Header{}
		header.Set("Retry-After", "17")
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     header,
			Body:       io.NopCloser(strings.NewReader("slow down")),
			Request:    req,
		}, nil
	})}

	newToken, err := provider.performTokenRefresh(context.Background(), refreshableTestToken(t), nil)
	if newToken != "" {
		t.Fatalf("refresh returned token %q, want none", newToken)
	}
	requireRefreshPathStatus(t, err, http.StatusTooManyRequests, "17")
}
