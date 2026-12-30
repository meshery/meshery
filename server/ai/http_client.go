package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// HTTPClient wraps net/http.Client with bounded response reading, JSON helpers,
// and consistent timeout/error mapping for AI providers.
type HTTPClient struct {
	provider          string
	baseURL           string
	apiKey            string
	client            *http.Client
	discoveryTimeout  time.Duration
	completionTimeout time.Duration
}

// NewHTTPClient constructs an HTTPClient with safe defaults, bounded timeouts,
// redirect blocking, and TLS verification enabled.
func NewHTTPClient(provider, baseURL, apiKey string, discoveryTimeout, completionTimeout time.Duration, client *http.Client) *HTTPClient {
	if discoveryTimeout <= 0 {
		discoveryTimeout = DefaultDiscoveryTimeout
	} else if discoveryTimeout > MaxDiscoveryTimeout {
		discoveryTimeout = MaxDiscoveryTimeout
	}
	if completionTimeout <= 0 {
		completionTimeout = DefaultCompletionTimeout
	} else if completionTimeout > MaxCompletionTimeout {
		completionTimeout = MaxCompletionTimeout
	}
	if client == nil {
		client = &http.Client{}
	} else {
		// Copy the supplied client so installing the redirect policy does not
		// mutate the caller's client, while preserving its transport/settings.
		copied := *client
		client = &copied
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return errors.New("redirects are not allowed")
	}
	return &HTTPClient{
		provider:          provider,
		baseURL:           strings.TrimRight(baseURL, "/"),
		apiKey:            apiKey,
		client:            client,
		discoveryTimeout:  discoveryTimeout,
		completionTimeout: completionTimeout,
	}
}

// DoJSON sends an HTTP request with optional JSON body, enforces the bounded
// operation timeout (while still respecting any earlier parent deadline), and
// decodes a JSON response into out (if out is non-nil).
func (c *HTTPClient) DoJSON(ctx context.Context, method, path string, isCompletion bool, reqBody any, out any) error {
	timeout := c.discoveryTimeout
	if isCompletion {
		timeout = c.completionTimeout
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	var bodyReader io.Reader
	if reqBody != nil {
		payload, err := json.Marshal(reqBody)
		if err != nil {
			return &ProviderError{Provider: c.provider, Sentinel: ErrInvalidConfig, Message: "failed to encode request"}
		}
		bodyReader = bytes.NewReader(payload)
	}

	target := c.baseURL + "/" + strings.TrimLeft(path, "/")
	req, err := http.NewRequestWithContext(ctx, method, target, bodyReader)
	if err != nil {
		return &ProviderError{Provider: c.provider, Sentinel: ErrInvalidConfig, Message: "invalid request URL"}
	}
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return MapTransportError(c.provider, err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxResponseBodyBytes))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return MapHTTPStatus(c.provider, resp.StatusCode)
	}

	if out == nil {
		return nil
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxResponseBodyBytes+1))
	if err != nil {
		return MapTransportError(c.provider, err)
	}
	if len(body) > MaxResponseBodyBytes {
		return &ProviderError{
			Provider: c.provider,
			Sentinel: ErrProviderUnreachable,
			Message:  "provider response exceeds 4 MiB limit",
		}
	}

	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(out); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return MapTransportError(c.provider, err)
		}
		return &ProviderError{
			Provider: c.provider,
			Sentinel: ErrProviderUnreachable,
			Message:  fmt.Sprintf("invalid JSON response: %v", err),
		}
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return MapTransportError(c.provider, err)
		}
		return &ProviderError{
			Provider: c.provider,
			Sentinel: ErrProviderUnreachable,
			Message:  "invalid JSON response: unexpected trailing data",
		}
	}
	return nil
}
