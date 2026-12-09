package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// maxResponse bounds a provider's answer.
const maxResponse = 1 << 20

// StatusError is a non-200 answer from a provider. It deliberately carries
// the status only: provider error bodies can echo the request.
type StatusError struct {
	Provider string
	Status   int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("llm: %s answered HTTP %d", e.Provider, e.Status)
}

// NewHTTPClient returns the client the adapters use. It is separate from the
// guarded fetcher: the provider address is operator configuration, and a
// local model legitimately lives on a private address. Redirects are not
// followed, so the key is only ever sent to the configured host.
func NewHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// postJSON sends body to url with a bearer key and decodes a 200 answer.
func postJSON(ctx context.Context, client *http.Client, provider, url, key string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("llm: %s: bad address", provider)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := client.Do(req)
	if err != nil {
		// The transport error text contains the URL but never the key.
		return fmt.Errorf("llm: %s unreachable: %w", provider, ctxErr(ctx, err))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return fmt.Errorf("llm: %s: reading answer: %w", provider, ctxErr(ctx, err))
	}
	if resp.StatusCode != http.StatusOK {
		return &StatusError{Provider: provider, Status: resp.StatusCode}
	}
	if len(data) > maxResponse {
		return fmt.Errorf("%w: %s answer too large", ErrInvalid, provider)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%w: %s answer is not the expected JSON", ErrInvalid, provider)
	}
	return nil
}

// ctxErr prefers the context's error, which is short and has no URL.
func ctxErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

func joinURL(base, path string) string { return strings.TrimRight(base, "/") + path }
