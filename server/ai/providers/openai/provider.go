package openai

import (
	"context"
	"net/http"
	"sort"

	"github.com/meshery/meshery/server/ai"
)

const (
	// ProviderName is the canonical slug for the OpenAI provider.
	ProviderName = "openai"
	// DefaultBaseURL is the standard OpenAI API base URL.
	DefaultBaseURL = "https://api.openai.com/v1"
)

// Provider implements ai.LLMProvider against an OpenAI-compatible HTTP API.
type Provider struct {
	name         string
	defaultModel string
	client       *ai.HTTPClient
}

// New creates an OpenAI provider from cfg. An APIKey is required; an empty
// BaseURL defaults to DefaultBaseURL.
func New(cfg ai.ProviderConfig, httpClient *http.Client) (*Provider, error) {
	name := cfg.Name
	if name == "" {
		name = ProviderName
	}
	if cfg.APIKey == "" {
		return nil, &ai.ProviderError{
			Provider: name,
			Sentinel: ai.ErrInvalidConfig,
			Message:  "apiKey is required",
		}
	}

	baseURL := cfg.BaseURL
	if baseURL == "" {
		if cfg.LocalOnly {
			return nil, &ai.ProviderError{
				Provider: name,
				Sentinel: ai.ErrInvalidConfig,
				Message:  "localOnly provider requires an explicit baseUrl",
			}
		}
		baseURL = DefaultBaseURL
	}
	hostingMode := cfg.HostingMode
	if hostingMode == "" {
		hostingMode = ai.HostingModeCloud
	}

	parsed, err := ai.ValidateBaseURL(baseURL, hostingMode, cfg.LocalOnly)
	if err != nil {
		return nil, err
	}

	return &Provider{
		name:         name,
		defaultModel: cfg.DefaultModel,
		client: ai.NewHTTPClient(
			name,
			parsed.String(),
			cfg.APIKey,
			cfg.DiscoveryTimeout,
			cfg.CompletionTimeout,
			httpClient,
		),
	}, nil
}

func (p *Provider) Name() string {
	return p.name
}

type modelsListResponse struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
	HasMore bool `json:"has_more"`
}

func (p *Provider) Health(ctx context.Context) error {
	var out modelsListResponse
	return p.client.DoJSON(ctx, http.MethodGet, "/models", false, nil, &out)
}

func (p *Provider) ListModels(ctx context.Context) ([]ai.ModelInfo, error) {
	var out modelsListResponse
	if err := p.client.DoJSON(ctx, http.MethodGet, "/models", false, nil, &out); err != nil {
		return nil, err
	}
	if out.HasMore {
		// The endpoint paginated the list; returning a partial list as if it
		// were complete would silently hide models. Fail closed instead.
		return nil, &ai.ProviderError{
			Provider: p.name,
			Sentinel: ai.ErrProviderUnreachable,
			Message:  "provider returned a truncated model list",
		}
	}

	models := make([]ai.ModelInfo, 0, len(out.Data))
	for _, m := range out.Data {
		if m.ID == "" {
			continue
		}
		models = append(models, ai.ModelInfo{
			ID:       m.ID,
			Provider: p.name,
			Name:     m.ID,
			// Capabilities are omitted: /models does not report model capabilities.
		})
	}

	sort.Slice(models, func(i, j int) bool {
		return models[i].ID < models[j].ID
	})
	return models, nil
}

type chatCompletionRequest struct {
	Model       string       `json:"model"`
	Messages    []ai.Message `json:"messages"`
	Temperature *float64     `json:"temperature,omitempty"`
	MaxTokens   int          `json:"max_tokens,omitempty"`
}

type chatCompletionResponse struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Message      ai.Message `json:"message"`
		FinishReason string     `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

func (p *Provider) Complete(ctx context.Context, req ai.CompletionRequest) (*ai.CompletionResponse, error) {
	model := req.Model
	if model == "" {
		model = p.defaultModel
	}
	if model == "" {
		return nil, &ai.ProviderError{
			Provider: p.name,
			Sentinel: ai.ErrInvalidConfig,
			Message:  "model is required",
		}
	}
	if len(req.Messages) == 0 {
		return nil, &ai.ProviderError{
			Provider: p.name,
			Sentinel: ai.ErrInvalidConfig,
			Message:  "messages must not be empty",
		}
	}

	payload := chatCompletionRequest{
		Model:       model,
		Messages:    req.Messages,
		Temperature: req.Temperature,
		MaxTokens:   req.MaxTokens,
	}

	var out chatCompletionResponse
	if err := p.client.DoJSON(ctx, http.MethodPost, "/chat/completions", true, payload, &out); err != nil {
		return nil, err
	}
	if len(out.Choices) == 0 {
		return nil, &ai.ProviderError{
			Provider: p.name,
			Sentinel: ai.ErrProviderUnreachable,
			Message:  "provider returned no completion choices",
		}
	}

	content := out.Choices[0].Message.Content
	finishReason := out.Choices[0].FinishReason
	respModel := out.Model
	if respModel == "" {
		respModel = model
	}

	return &ai.CompletionResponse{
		ID:           out.ID,
		Model:        respModel,
		Provider:     p.name,
		Content:      content,
		FinishReason: finishReason,
		Usage: ai.TokenUsage{
			PromptTokens:     out.Usage.PromptTokens,
			CompletionTokens: out.Usage.CompletionTokens,
			TotalTokens:      out.Usage.TotalTokens,
		},
	}, nil
}
