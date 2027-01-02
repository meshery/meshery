package httputil

import (
	stderrors "errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// ProviderStatus is the HTTP status a remote provider responded with, carried
// as a first-class value inside the error chain.
//
// Why this exists: before it, the upstream status survived only as prose inside
// the MeshKit cause ("Status Code: 403 ..."). Nothing could read it back, so
// every handler that received a provider failure hardcoded a status of its own
// - overwhelmingly http.StatusNotFound. A remote-provider 403 therefore reached
// the browser as a 404, which is why a forbidden environment/workspace create
// never looked like a failure to the UI.
//
// This is internal error plumbing, not a wire construct: it is never
// serialized. The serialized error shape remains errorResponse.
type ProviderStatus int

func (s ProviderStatus) Error() string {
	return fmt.Sprintf("remote provider responded with HTTP %d %s", int(s), http.StatusText(int(s)))
}

// WithProviderStatus tags err with the HTTP status the remote provider
// returned, so a handler downstream can propagate the real status instead of
// fabricating one.
//
// errors.Join is used rather than a wrapper type so that errors.Is/errors.As
// and every meshkiterrors.Get* accessor still reach the original error: the
// MeshKit code, severity, probable cause and remediation all survive intact.
//
// A status that is not a client or server error is not worth propagating (a
// success status here would mean the provider layer mislabelled a failure), so
// err is returned unchanged and ProviderStatusCode reports "unknown", letting
// the caller pick its own defensible default.
//
// An err that already carries a status is returned unchanged: ProviderStatusCode
// reports the first status in the chain, so a second one would only repeat it
// in the error text.
func WithProviderStatus(err error, statusCode int) error {
	if err == nil || statusCode < http.StatusBadRequest || statusCode > 599 {
		return err
	}
	if _, ok := ProviderStatusCode(err); ok {
		return err
	}
	return stderrors.Join(err, ProviderStatus(statusCode))
}

// ProviderStatusCode reports the HTTP status a remote provider returned for
// err, if any link in the error chain recorded one. The boolean is false when
// the failure never produced an upstream HTTP status - a marshalling error, an
// unreachable provider, an unsupported capability - in which case the caller
// must choose its own status.
func ProviderStatusCode(err error) (int, bool) {
	var status ProviderStatus
	if stderrors.As(err, &status) && status != 0 {
		return int(status), true
	}
	return 0, false
}

// providerRetryAfter is the provider's Retry-After delay, in seconds, carried
// as internal metadata in an error chain. Only the delta-seconds form accepted
// by Meshery's OpenAPI contract is retained.
type providerRetryAfter string

func (r providerRetryAfter) Error() string {
	return fmt.Sprintf("remote provider requested a retry after %s seconds", string(r))
}

// WithProviderRetryAfter tags err with a valid, positive Retry-After delay.
// Invalid or missing values are dropped rather than copied onto a response,
// and an err that already carries a delay is returned unchanged.
func WithProviderRetryAfter(err error, retryAfter string) error {
	if err == nil {
		return nil
	}
	if _, ok := ProviderRetryAfterSeconds(err); ok {
		return err
	}
	seconds, parseErr := strconv.ParseUint(strings.TrimSpace(retryAfter), 10, 63)
	if parseErr != nil || seconds == 0 {
		return err
	}
	return stderrors.Join(err, providerRetryAfter(strconv.FormatUint(seconds, 10)))
}

// ProviderRetryAfterSeconds reports a valid Retry-After delay carried by err.
func ProviderRetryAfterSeconds(err error) (string, bool) {
	var retryAfter providerRetryAfter
	if stderrors.As(err, &retryAfter) && retryAfter != "" {
		return string(retryAfter), true
	}
	return "", false
}

// PreserveProviderResponseMetadata reattaches provider response metadata after
// a higher-level MeshKit error replaces the lower-level error chain.
func PreserveProviderResponseMetadata(err, source error) error {
	if err == nil {
		return nil
	}
	if status, ok := ProviderStatusCode(source); ok {
		err = WithProviderStatus(err, status)
	}
	if retryAfter, ok := ProviderRetryAfterSeconds(source); ok {
		err = WithProviderRetryAfter(err, retryAfter)
	}
	return err
}

// StatusForProviderError maps a provider-layer error onto the HTTP status the
// handler should surface. When the provider recorded its upstream status
// (403, 404, 409, 422, 500 ...) that status is propagated verbatim so the
// client sees the real failure instead of a fabricated one. Otherwise the
// caller's fallback is used - http.StatusBadGateway is the defensible default
// for "we could not get a usable answer out of the remote provider".
func StatusForProviderError(err error, fallback int) int {
	if status, ok := ProviderStatusCode(err); ok {
		return status
	}
	return fallback
}
