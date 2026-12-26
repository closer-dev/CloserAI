// Package chatapi sends chat completions to an HTTPS API while keeping embeddings local.
package chatapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"closerai/internal/kernel"
	"closerai/internal/platform/llm"
)

type Embedder interface {
	Embed(context.Context, []string) ([][]float32, error)
}

type Provider struct {
	Embedder
	endpoint, key, model string
	client               *http.Client
}

func New(base, key, model string, embeddings Embedder) (*Provider, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("LLM_CHAT_API_URL must be an HTTPS base URL")
	}
	if strings.TrimSpace(key) == "" || strings.TrimSpace(model) == "" || embeddings == nil {
		return nil, errors.New("chat API requires a model, API key and embedding provider")
	}
	return &Provider{Embedder: embeddings, endpoint: u.JoinPath("chat/completions").String(), key: strings.TrimSpace(key),
		model: strings.TrimSpace(model), client: &http.Client{Timeout: 45 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

type request struct {
	Model          string        `json:"model"`
	Messages       []llm.Message `json:"messages"`
	Temperature    float32       `json:"temperature"`
	MaxTokens      int           `json:"max_tokens,omitempty"`
	ResponseFormat any           `json:"response_format,omitempty"`
}

const maxResponseBytes = 4 << 20

type response struct {
	Error   any    `json:"error"`
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
			Refusal string `json:"refusal"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *kernel.TokenUsage `json:"usage"`
}

func (p *Provider) Chat(ctx context.Context, messages []llm.Message, opts llm.ChatOptions) (string, error) {
	payload := request{Model: p.model, Messages: messages, Temperature: opts.Temperature, MaxTokens: opts.MaxTokens}
	if payload.Temperature == 0 {
		payload.Temperature = 0.2
	}
	if opts.JSONSchema != nil {
		payload.ResponseFormat = map[string]any{"type": "json_schema", "json_schema": map[string]any{
			"name": "result", "strict": true, "schema": opts.JSONSchema,
		}}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+p.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "CloserAI/1.0")
	res, err := p.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("%w: %w: chat API transport failure", llm.ErrUnavailable, llm.ErrTemporary)
	}
	defer res.Body.Close()
	var reply response
	// Validate the whole envelope, including any bytes after the first object.
	raw, readErr := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	valid := readErr == nil && len(raw) <= maxResponseBytes && utf8.Valid(raw) && json.Unmarshal(raw, &reply) == nil
	if !valid {
		// Do not account partial fields from a malformed provider response.
		reply = response{}
	}
	if reply.ID == "" {
		reply.ID = res.Header.Get("X-Request-ID")
	}
	if opts.OnResponse != nil {
		opts.OnResponse(reply.ID, reply.Model)
	}
	if reply.Usage != nil && opts.OnUsage != nil {
		opts.OnUsage(*reply.Usage)
	}
	switch res.StatusCode {
	case 408, 429, 500, 502, 503, 504:
		return "", fmt.Errorf("%w: %w: chat API HTTP %d", llm.ErrUnavailable, llm.ErrTemporary, res.StatusCode)
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: chat API HTTP %d", llm.ErrUnavailable, res.StatusCode)
	}
	if !valid || reply.Error != nil {
		return "", fmt.Errorf("%w: invalid chat API response", llm.ErrUnavailable)
	}
	if len(reply.Choices) == 0 || reply.Choices[0].Message.Refusal != "" || reply.Choices[0].FinishReason != "stop" || strings.TrimSpace(reply.Choices[0].Message.Content) == "" {
		return "", fmt.Errorf("%w: incomplete chat API response", llm.ErrUnavailable)
	}
	return reply.Choices[0].Message.Content, nil
}
