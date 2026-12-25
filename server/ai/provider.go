package ai

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// LLMProvider defines the stateless, provider-agnostic contract implemented by
// all AI/LLM backends in Meshery.
type LLMProvider interface {
	Name() string
	Health(ctx context.Context) error
	ListModels(ctx context.Context) ([]ModelInfo, error)
	Complete(ctx context.Context, req CompletionRequest) (*CompletionResponse, error)
}

// ValidateBaseURL validates an AI provider endpoint URL against Meshery's
// AI provider connection contract:
//   - Must be an absolute HTTP/HTTPS URL with a non-empty host.
//   - Cloud and self-hosted endpoints must use HTTPS.
//   - Plain HTTP is permitted only when hostingMode == "local", localOnly == true,
//     and the host is loopback (localhost, 127.0.0.1, ::1).
func ValidateBaseURL(rawURL, hostingMode string, localOnly bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, &ProviderError{
			Provider: hostingMode,
			Sentinel: ErrInvalidConfig,
			Message:  "baseUrl is required",
		}
	}

	parsed, err := url.Parse(trimmed)
	if err != nil || !parsed.IsAbs() || parsed.Hostname() == "" {
		return nil, &ProviderError{
			Provider: hostingMode,
			Sentinel: ErrInvalidConfig,
			Message:  "baseUrl must be an absolute URL with a host",
		}
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.RawFragment != "" {
		return nil, &ProviderError{
			Provider: hostingMode,
			Sentinel: ErrInvalidConfig,
			Message:  "baseUrl must not contain userinfo, query parameters, or fragments",
		}
	}

	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "https":
		return parsed, nil
	case "http":
		if strings.ToLower(strings.TrimSpace(hostingMode)) != HostingModeLocal || !localOnly {
			return nil, &ProviderError{
				Provider: hostingMode,
				Sentinel: ErrInvalidConfig,
				Message:  "http is only permitted for localOnly local providers",
			}
		}
		if !isLoopbackHost(parsed.Hostname()) {
			return nil, &ProviderError{
				Provider: hostingMode,
				Sentinel: ErrInvalidConfig,
				Message:  fmt.Sprintf("http local provider must use a loopback host, got %q", parsed.Hostname()),
			}
		}
		return parsed, nil
	default:
		return nil, &ProviderError{
			Provider: hostingMode,
			Sentinel: ErrInvalidConfig,
			Message:  fmt.Sprintf("unsupported URL scheme %q", parsed.Scheme),
		}
	}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
