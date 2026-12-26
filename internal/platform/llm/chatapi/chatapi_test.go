package chatapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"closerai/internal/kernel"
	"closerai/internal/platform/llm"
	"github.com/stretchr/testify/require"
)

type stubEmbeddings struct{}

func (stubEmbeddings) Embed(context.Context, []string) ([][]float32, error) {
	return [][]float32{{42}}, nil
}

func TestCompletionAndLocalEmbeddings(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/chat/completions", r.URL.Path)
		require.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		require.Equal(t, "qwen3.8-flash", body["model"])
		require.Equal(t, float64(450), body["max_tokens"])
		require.Equal(t, []any{map[string]any{"role": "user", "content": "Вопрос"}}, body["messages"])
		require.Contains(t, body["response_format"], "json_schema")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"Ответ","reasoning_content":"private"}}],"usage":{"prompt_tokens":100,"completion_tokens":12,"total_tokens":112}}`))
	}))
	defer server.Close()
	p, err := New(server.URL+"/v1/", "test-key", "qwen3.8-flash", stubEmbeddings{})
	require.NoError(t, err)
	p.client.Transport = server.Client().Transport
	var usage kernel.TokenUsage
	got, err := p.Chat(context.Background(), []llm.Message{{Role: llm.RoleUser, Content: "Вопрос"}}, llm.ChatOptions{
		MaxTokens: 450, JSONSchema: map[string]string{"type": "object"}, OnUsage: func(u kernel.TokenUsage) { usage = u },
	})
	require.NoError(t, err)
	require.Equal(t, "Ответ", got)
	require.Equal(t, kernel.TokenUsage{Prompt: 100, Completion: 12, Total: 112}, usage)
	v, err := p.Embed(context.Background(), []string{"text"})
	require.NoError(t, err)
	require.Equal(t, [][]float32{{42}}, v)
}

func TestUnavailableAndTruncatedAnswers(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
	}{
		{"refused", http.StatusUnauthorized, "denied"},
		{"outage", http.StatusBadGateway, "unavailable"},
		{"quota", http.StatusTooManyRequests, "sensitive upstream message"},
		{"partial", http.StatusOK, `{"choices":[{"finish_reason":"length","message":{"content":"partial"}}]}`},
		{"empty", http.StatusOK, `{"choices":[]}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			p, err := New(server.URL, "test-key", "model", stubEmbeddings{})
			require.NoError(t, err)
			p.client.Transport = server.Client().Transport
			got, err := p.Chat(context.Background(), nil, llm.ChatOptions{})
			require.Empty(t, got)
			require.ErrorIs(t, err, llm.ErrUnavailable)
			if test.name == "quota" || test.name == "outage" {
				require.ErrorIs(t, err, llm.ErrTemporary)
			} else {
				require.NotErrorIs(t, err, llm.ErrTemporary)
			}
			require.NotContains(t, err.Error(), test.body)
		})
	}
}
