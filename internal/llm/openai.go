package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync/atomic"
)

// OpenAI talks to any server that implements the OpenAI Chat Completions
// endpoint: OpenAI, Mistral, OpenRouter, Ollama, vLLM, LM Studio.
type OpenAI struct {
	// BaseURL includes the version prefix, e.g. "https://api.openai.com/v1".
	BaseURL string
	Model   string
	Key     string
	Client  *http.Client

	// plainJSON is set once the server has refused a JSON Schema.
	plainJSON atomic.Bool
}

type oaMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type oaRequest struct {
	Model          string         `json:"model"`
	Messages       []oaMessage    `json:"messages"`
	ResponseFormat map[string]any `json:"response_format"`
}

type oaResponse struct {
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content *string `json:"content"`
			Refusal *string `json:"refusal"`
		} `json:"message"`
	} `json:"choices"`
}

// Complete implements Completer.
func (o *OpenAI) Complete(ctx context.Context, system, user, schemaName string, schema map[string]any) (string, error) {
	req := oaRequest{Model: o.Model, Messages: []oaMessage{{"system", system}, {"user", user}}}
	if o.plainJSON.Load() {
		return o.plain(ctx, req, schema)
	}
	req.ResponseFormat = map[string]any{
		"type":        "json_schema",
		"json_schema": map[string]any{"name": schemaName, "strict": true, "schema": schema},
	}
	text, err := o.send(ctx, req)
	var status *StatusError
	if errors.As(err, &status) && (status.Status == http.StatusBadRequest || status.Status == http.StatusUnprocessableEntity) {
		// Servers without structured outputs reject the schema; they still
		// honour JSON mode. The answer is validated in Go either way.
		o.plainJSON.Store(true)
		return o.plain(ctx, req, schema)
	}
	return text, err
}

// plain asks for JSON without a server-enforced schema; the schema is given
// in the system prompt instead.
func (o *OpenAI) plain(ctx context.Context, req oaRequest, schema map[string]any) (string, error) {
	spec, err := json.Marshal(schema)
	if err != nil {
		return "", err
	}
	req.Messages[0].Content += "\n\nAnswer with one JSON object that follows this JSON Schema, and nothing else:\n" + string(spec)
	req.ResponseFormat = map[string]any{"type": "json_object"}
	return o.send(ctx, req)
}

func (o *OpenAI) send(ctx context.Context, req oaRequest) (string, error) {
	var resp oaResponse
	if err := postJSON(ctx, o.Client, "openai", joinURL(o.BaseURL, "/chat/completions"), o.Key, req, &resp); err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("%w: no choices", ErrInvalid)
	}
	c := resp.Choices[0]
	if c.FinishReason != "stop" || c.Message.Content == nil || (c.Message.Refusal != nil && *c.Message.Refusal != "") {
		return "", ErrRefused
	}
	return *c.Message.Content, nil
}
