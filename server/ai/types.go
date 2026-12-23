package ai

import (
	"fmt"
	"time"
)

// Default and maximum timeouts for AI provider operations.
const (
	DefaultDiscoveryTimeout  = 10 * time.Second
	MaxDiscoveryTimeout      = 10 * time.Second
	DefaultCompletionTimeout = 60 * time.Second
	MaxCompletionTimeout     = 5 * time.Minute
	DefaultCacheTTL          = 30 * time.Second
	MaxResponseBodyBytes     = 4 << 20 // 4 MiB
)

// HostingMode describes where an AI provider endpoint runs.
const (
	HostingModeCloud      = "cloud"
	HostingModeLocal      = "local"
	HostingModeSelfHosted = "selfhosted"
)

// Provider status values reported by model discovery.
const (
	StatusOK           = "ok"
	StatusError        = "error"
	StatusUnconfigured = "unconfigured"
)

// Message represents a single chat turn in a provider-agnostic format.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ModelInfo describes a model exposed by an LLM provider.
type ModelInfo struct {
	ID           string   `json:"id"`
	Provider     string   `json:"provider"`
	Name         string   `json:"name,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// CompletionRequest is a provider-agnostic chat completion request.
type CompletionRequest struct {
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	Temperature *float64  `json:"temperature,omitempty"`
	MaxTokens   int       `json:"maxTokens,omitempty"`
}

// TokenUsage reports token counts returned by a provider.
type TokenUsage struct {
	PromptTokens     int `json:"promptTokens,omitempty"`
	CompletionTokens int `json:"completionTokens,omitempty"`
	TotalTokens      int `json:"totalTokens,omitempty"`
}

// CompletionResponse is a provider-agnostic chat completion response.
type CompletionResponse struct {
	ID           string     `json:"id,omitempty"`
	Model        string     `json:"model"`
	Provider     string     `json:"provider"`
	Content      string     `json:"content"`
	Usage        TokenUsage `json:"usage,omitempty"`
	FinishReason string     `json:"finishReason,omitempty"`
}

// ProviderConfig holds non-secret settings and an optional write-only API key
// for constructing an LLMProvider.
type ProviderConfig struct {
	Name              string        `json:"name"`
	BaseURL           string        `json:"baseUrl"`
	APIKey            string        `json:"-"`
	DefaultModel      string        `json:"defaultModel,omitempty"`
	HostingMode       string        `json:"hostingMode"`
	LocalOnly         bool          `json:"localOnly"`
	DiscoveryTimeout  time.Duration `json:"discoveryTimeout,omitempty"`
	CompletionTimeout time.Duration `json:"completionTimeout,omitempty"`
}

// String redacts APIKey so ProviderConfig can never leak secrets into logs.
func (c ProviderConfig) String() string {
	keyState := "<empty>"
	if c.APIKey != "" {
		keyState = "[REDACTED]"
	}
	return fmt.Sprintf("ProviderConfig{Name:%q BaseURL:%q APIKey:%s HostingMode:%q LocalOnly:%v}",
		c.Name, c.BaseURL, keyState, c.HostingMode, c.LocalOnly)
}

// GoString redacts APIKey for %#v formatting.
func (c ProviderConfig) GoString() string {
	return c.String()
}

// ProviderStatus summarizes the health/discovery state of a single provider.
type ProviderStatus struct {
	Status string `json:"status"`
	Code   string `json:"code,omitempty"`
	Error  string `json:"error,omitempty"`
}

// ModelsResponse is the provider-agnostic payload returned by GET /api/ai/models.
type ModelsResponse struct {
	Models    []ModelInfo               `json:"models"`
	Providers map[string]ProviderStatus `json:"providers"`
}
