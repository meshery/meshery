package ollama

import (
	"context"
	"net/http"
	"sort"

	"github.com/meshery/meshery/server/ai"
)

const (
	// ProviderName is the canonical slug for the Ollama provider.
	ProviderName = "ollama"
	// DefaultBaseURL is the standard local Ollama daemon address.
	DefaultBaseURL = "http://localhost:11434"
)

// Provider implements ai.LLMProvider against an Ollama HTTP API.
type Provider struct {
	name         string
	defaultModel string
	client       *ai.HTTPClient
}

// New creates an Ollama provider from cfg. An empty BaseURL defaults to
// DefaultBaseURL with localOnly=true. An optional http.Client may be passed
// for testing.
func New(cfg ai.ProviderConfig, httpClient *http.Client) (*Provider, error) {
	name := cfg.Name
	if name == "" {
		name = ProviderName
	}
	baseURL := cfg.BaseURL
	hostingMode := cfg.HostingMode
	localOnly := cfg.LocalOnly
	if baseURL == "" {
		baseURL = DefaultBaseURL
		if hostingMode == "" {
			hostingMode = ai.HostingModeLocal
			localOnly = true
		}
	} else if hostingMode == "" {
		hostingMode = ai.HostingModeLocal
	}

	parsed, err := ai.ValidateBaseURL(baseURL, hostingMode, localOnly)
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

type versionResponse struct {
	Version string `json:"version"`
}

func (p *Provider) Health(ctx context.Context) error {
	var out versionResponse
	return p.client.DoJSON(ctx, http.MethodGet, "/api/version", false, nil, &out)
}

type tagsResponse struct {
	Models []struct {
		Name  string `json:"name"`
		Model string `json:"model"`
	} `json:"models"`
}

func (p *Provider) ListModels(ctx context.Context) ([]ai.ModelInfo, error) {
	var out tagsResponse
	if err := p.client.DoJSON(ctx, http.MethodGet, "/api/tags", false, nil, &out); err != nil {
		return nil, err
	}

	models := make([]ai.ModelInfo, 0, len(out.Models))
	for _, m := range out.Models {
		id := m.Name
		if id == "" {
			id = m.Model
		}
		if id == "" {
			continue
		}
		models = append(models, ai.ModelInfo{
			ID:       id,
			Provider: p.name,
			Name:     id,
			// Capabilities are omitted: /api/tags does not report model capabilities.
		})
	}

	sort.Slice(models, func(i, j int) bool {
		return models[i].ID < models[j].ID
	})
	return models, nil
}

type chatRequest struct {
	Model    string       `json:"model"`
	Messages []ai.Message `json:"messages"`
	Stream   bool         `json:"stream"`
	Options  *chatOptions `json:"options,omitempty"`
}

type chatOptions struct {
	Temperature *float64 `json:"temperature,omitempty"`
	NumPredict  int      `json:"num_predict,omitempty"`
}

type chatResponse struct {
	Model           string     `json:"model"`
	Message         ai.Message `json:"message"`
	DoneReason      string     `json:"done_reason"`
	PromptEvalCount int        `json:"prompt_eval_count"`
	EvalCount       int        `json:"eval_count"`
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

	payload := chatRequest{
		Model:    model,
		Messages: req.Messages,
		Stream:   false,
	}
	if req.Temperature != nil || req.MaxTokens > 0 {
		payload.Options = &chatOptions{
			Temperature: req.Temperature,
			NumPredict:  req.MaxTokens,
		}
	}

	var out chatResponse
	if err := p.client.DoJSON(ctx, http.MethodPost, "/api/chat", true, payload, &out); err != nil {
		return nil, err
	}

	respModel := out.Model
	if respModel == "" {
		respModel = model
	}

	return &ai.CompletionResponse{
		Model:        respModel,
		Provider:     p.name,
		Content:      out.Message.Content,
		FinishReason: out.DoneReason,
		Usage: ai.TokenUsage{
			PromptTokens:     out.PromptEvalCount,
			CompletionTokens: out.EvalCount,
			TotalTokens:      out.PromptEvalCount + out.EvalCount,
		},
	}, nil
}
