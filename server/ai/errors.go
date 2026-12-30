package ai

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/http"

	"github.com/meshery/meshkit/errors"
)

// MeshKit error codes for AI provider failures.
const (
	ErrProviderUnreachableCode   = "meshery-server-1552"
	ErrUnauthorizedCode          = "meshery-server-1553"
	ErrRateLimitedCode           = "meshery-server-1554"
	ErrInvalidConfigCode         = "meshery-server-1555"
	ErrAIProviderNotFoundCode    = "meshery-server-1556"
	ErrContextCanceledCode       = "meshery-server-1557"
)

// Typed sentinel errors mapped from provider transport and HTTP failures.
var (
	ErrProviderUnreachable = errors.New(ErrProviderUnreachableCode, errors.Alert, []string{"AI provider endpoint is unreachable"}, []string{"The AI provider endpoint could not be reached or returned an invalid response"}, []string{"The provider endpoint is down, misconfigured, or blocked by the network"}, []string{"Verify the provider base URL and that the endpoint is reachable from Meshery"})
	ErrUnauthorized        = errors.New(ErrUnauthorizedCode, errors.Alert, []string{"AI provider authentication failed"}, []string{"The AI provider rejected the configured credentials"}, []string{"The API key is missing, invalid, or lacks access to the requested resource"}, []string{"Update the provider credential and verify it is valid"})
	ErrRateLimited         = errors.New(ErrRateLimitedCode, errors.Alert, []string{"AI provider rate limit exceeded"}, []string{"The AI provider returned a rate-limit response"}, []string{"Too many requests were sent to the provider"}, []string{"Retry later or reduce the request frequency"})
	ErrInvalidConfig       = errors.New(ErrInvalidConfigCode, errors.Alert, []string{"AI provider configuration is invalid"}, []string{"The AI provider configuration or request is invalid"}, []string{"The provider base URL, credential, model, or request payload is invalid"}, []string{"Correct the provider configuration and try again"})
	ErrProviderNotFound    = errors.New(ErrAIProviderNotFoundCode, errors.Alert, []string{"AI provider or model not found"}, []string{"The requested AI provider or model could not be found"}, []string{"The provider is not registered or the requested model does not exist"}, []string{"Verify the provider name and model identifier"})
	ErrContextCanceled     = errors.New(ErrContextCanceledCode, errors.Alert, []string{"AI provider request timed out or was canceled"}, []string{"The AI provider request was canceled or exceeded its deadline"}, []string{"The caller canceled the request or the provider did not respond in time"}, []string{"Retry the request or raise the timeout within the allowed limit"})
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
	case stderrors.Is(err, ErrInvalidConfig):
		return "invalid_config"
	case stderrors.Is(err, ErrUnauthorized):
		return "unauthorized"
	case stderrors.Is(err, ErrRateLimited):
		return "rate_limited"
	case stderrors.Is(err, ErrProviderNotFound):
		return "not_found"
	case stderrors.Is(err, ErrContextCanceled), stderrors.Is(err, context.Canceled), stderrors.Is(err, context.DeadlineExceeded):
		return "timeout_or_canceled"
	case stderrors.Is(err, ErrProviderUnreachable):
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
	case stderrors.Is(err, ErrInvalidConfig):
		return "provider configuration is invalid"
	case stderrors.Is(err, ErrUnauthorized):
		return "provider authentication failed"
	case stderrors.Is(err, ErrRateLimited):
		return "provider rate limit exceeded"
	case stderrors.Is(err, ErrProviderNotFound):
		return "provider or model not found"
	case stderrors.Is(err, ErrContextCanceled), stderrors.Is(err, context.Canceled), stderrors.Is(err, context.DeadlineExceeded):
		return "provider request timed out or was canceled"
	case stderrors.Is(err, ErrProviderUnreachable):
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
	if stderrors.Is(err, context.Canceled) {
		return &ProviderError{Provider: provider, Sentinel: ErrContextCanceled, Message: "request canceled"}
	}
	if stderrors.Is(err, context.DeadlineExceeded) {
		return &ProviderError{Provider: provider, Sentinel: ErrContextCanceled, Message: "request deadline exceeded"}
	}
	return &ProviderError{Provider: provider, Sentinel: ErrProviderUnreachable, Message: "request failed"}
}
