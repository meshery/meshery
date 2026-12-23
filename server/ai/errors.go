package ai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// Typed sentinel errors mapped from provider transport and HTTP failures.
var (
	ErrProviderUnreachable = errors.New("ai provider unreachable")
	ErrUnauthorized        = errors.New("ai provider unauthorized")
	ErrRateLimited         = errors.New("ai provider rate limited")
	ErrInvalidConfig       = errors.New("ai provider invalid configuration")
	ErrProviderNotFound    = errors.New("ai provider not found")
	ErrContextCanceled     = errors.New("ai request canceled")
)

// ProviderError wraps a sanitized failure for a specific provider without
// exposing raw upstream error bodies or credentials.
type ProviderError struct {
	Provider   string
	Sentinel   error
	StatusCode int
	Message    string
}

func (e *ProviderError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s (%s): %s", e.Provider, e.Sentinel.Error(), e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Provider, e.Sentinel.Error())
}

func (e *ProviderError) Unwrap() error {
	return e.Sentinel
}

// ErrorCode returns a stable machine-readable reason code for API responses.
func ErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrInvalidConfig):
		return "invalid_config"
	case errors.Is(err, ErrUnauthorized):
		return "unauthorized"
	case errors.Is(err, ErrRateLimited):
		return "rate_limited"
	case errors.Is(err, ErrProviderNotFound):
		return "not_found"
	case errors.Is(err, ErrContextCanceled), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "timeout_or_canceled"
	case errors.Is(err, ErrProviderUnreachable):
		return "unreachable"
	default:
		return "provider_error"
	}
}

// SanitizedMessage returns a safe, credential-free message for API responses.
func SanitizedMessage(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrInvalidConfig):
		return "provider configuration is invalid"
	case errors.Is(err, ErrUnauthorized):
		return "provider authentication failed"
	case errors.Is(err, ErrRateLimited):
		return "provider rate limit exceeded"
	case errors.Is(err, ErrProviderNotFound):
		return "provider or model not found"
	case errors.Is(err, ErrContextCanceled), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "provider request timed out or was canceled"
	case errors.Is(err, ErrProviderUnreachable):
		return "provider endpoint is unreachable"
	default:
		return "provider request failed"
	}
}

// MapHTTPStatus maps an upstream HTTP status code to a typed sentinel error
// without including raw response bodies.
func MapHTTPStatus(provider string, statusCode int) error {
	switch {
	case statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden:
		return &ProviderError{Provider: provider, Sentinel: ErrUnauthorized, StatusCode: statusCode, Message: fmt.Sprintf("HTTP %d", statusCode)}
	case statusCode == http.StatusTooManyRequests:
		return &ProviderError{Provider: provider, Sentinel: ErrRateLimited, StatusCode: statusCode, Message: fmt.Sprintf("HTTP %d", statusCode)}
	case statusCode == http.StatusNotFound:
		return &ProviderError{Provider: provider, Sentinel: ErrProviderNotFound, StatusCode: statusCode, Message: fmt.Sprintf("HTTP %d", statusCode)}
	case statusCode >= 400 && statusCode < 500:
		return &ProviderError{Provider: provider, Sentinel: ErrInvalidConfig, StatusCode: statusCode, Message: fmt.Sprintf("HTTP %d", statusCode)}
	default:
		return &ProviderError{Provider: provider, Sentinel: ErrProviderUnreachable, StatusCode: statusCode, Message: fmt.Sprintf("HTTP %d", statusCode)}
	}
}

// MapTransportError maps a Go HTTP client error to a typed sentinel error
// without embedding raw URLs or transport details.
func MapTransportError(provider string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) {
		return &ProviderError{Provider: provider, Sentinel: ErrContextCanceled, Message: "request canceled"}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &ProviderError{Provider: provider, Sentinel: ErrContextCanceled, Message: "request deadline exceeded"}
	}
	return &ProviderError{Provider: provider, Sentinel: ErrProviderUnreachable, Message: "request failed"}
}
