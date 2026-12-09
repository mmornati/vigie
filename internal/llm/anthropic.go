package llm

import (
	"context"
	"errors"
	"net/http"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// AnthropicBaseURL is the default host of the Anthropic adapter.
const AnthropicBaseURL = "https://api.anthropic.com/"

// anthropicMaxTokens leaves room for the model's own reasoning before the
// short JSON answer.
const anthropicMaxTokens = 8000

// Anthropic talks to the Claude API through the official SDK.
type Anthropic struct {
	client anthropic.Client
	model  string
}

// NewAnthropic builds the adapter. Key, base URL and HTTP client are always
// given explicitly, so nothing is picked up from the process environment.
func NewAnthropic(baseURL, model, key string, client *http.Client) *Anthropic {
	if baseURL == "" {
		baseURL = AnthropicBaseURL
	}
	return &Anthropic{
		model: model,
		client: anthropic.NewClient(
			option.WithoutEnvironmentDefaults(),
			option.WithAPIKey(key),
			option.WithBaseURL(baseURL),
			option.WithHTTPClient(client),
			option.WithMaxRetries(1),
		),
	}
}

// Complete implements Completer. No sampling parameters are sent: current
// models reject them.
func (a *Anthropic) Complete(ctx context.Context, system, user, _ string, schema map[string]any) (string, error) {
	msg, err := a.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     a.model,
		MaxTokens: anthropicMaxTokens,
		System:    []anthropic.TextBlockParam{{Text: system}},
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(user))},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffortLow,
			Format: anthropic.JSONOutputFormatParam{Schema: schema},
		},
	})
	if err != nil {
		var apiErr *anthropic.Error
		if errors.As(err, &apiErr) {
			// The SDK error embeds the request and response; keep the status.
			return "", &StatusError{Provider: "anthropic", Status: apiErr.StatusCode}
		}
		return "", ctxErr(ctx, errors.New("llm: anthropic unreachable"))
	}
	// A refusal or a truncated answer is not valid JSON for the schema.
	if msg.StopReason != anthropic.StopReasonEndTurn {
		return "", ErrRefused
	}
	for _, block := range msg.Content {
		if text, ok := block.AsAny().(anthropic.TextBlock); ok {
			return text.Text, nil
		}
	}
	return "", ErrRefused
}
