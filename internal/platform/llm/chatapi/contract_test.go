package chatapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"closerai/internal/platform/llm"
	"github.com/stretchr/testify/require"
)

// An upstream proxy can return an HTTP success with an incomplete or mixed body.
// Never show the caller a plausible answer extracted from a broken envelope.
func TestCompletionContract(t *testing.T) {
	const ok = `{"choices":[{"finish_reason":"stop","message":{"content":"Готово"}}]}`
	for _, tc := range []struct {
		name  string
		code  int
		body  string
		valid bool
	}{
		{"complete", 200, ok, true},
		{"trailing whitespace", 200, ok + "\r\n ", true},
		{"two responses", 200, ok + ok, false},
		{"trailing text", 200, ok + "proxy failure", false},
		{"over limit", 200, ok + strings.Repeat(" ", 4<<20), false},
		{"invalid utf8", 200, strings.Replace(ok, "Готово", "\xff", 1), false},
		{"truncated", 200, ok[:len(ok)-1], false},
		{"refusal", 200, strings.Replace(ok, `"content"`, `"refusal":"denied","content"`, 1), false},
		{"explicit failure", 200, `{"error":{"message":"internal"},` + ok[1:], false},
		{"null error", 200, `{"error":null,` + ok[1:], true},
		{"filtered", 200, strings.Replace(ok, "stop", "content_filter", 1), false},
		{"missing content", 200, `{"choices":[{"finish_reason":"stop","message":{}}]}`, false},
		{"blank", 200, strings.Replace(ok, "Готово", " ", 1), false},
		{"no body", 204, "", false},
		{"auth", 401, ok, false},
		{"denied", 403, ok, false},
		{"quota", 429, ok, false},
		{"bad gateway", 502, ok, false},
		{"maintenance", 503, ok, false},
		{"timeout", 504, ok, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Request-ID", "test-trace")
				w.WriteHeader(tc.code)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			p, err := New(server.URL, "test-secret", "fixture", stubEmbeddings{})
			require.NoError(t, err)
			p.client.Transport = server.Client().Transport
			var trace string
			got, err := p.Chat(t.Context(), nil, llm.ChatOptions{OnResponse: func(id, model string) { trace = id }})
			require.Equal(t, "test-trace", trace)
			if tc.valid {
				require.NoError(t, err)
				require.Equal(t, "Готово", got)
				return
			}
			require.ErrorIs(t, err, llm.ErrUnavailable)
			require.Empty(t, got)
			require.NotContains(t, err.Error(), "test-secret")
			require.NotContains(t, err.Error(), "Готово")
		})
	}
}

func TestRedirectAndCancellation(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/other" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	p, err := New(server.URL, "test-key", "model", stubEmbeddings{})
	require.NoError(t, err)
	p.client.Transport = server.Client().Transport
	_, err = p.Chat(t.Context(), nil, llm.ChatOptions{})
	require.ErrorIs(t, err, llm.ErrUnavailable)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = p.Chat(ctx, nil, llm.ChatOptions{})
	require.ErrorIs(t, err, context.Canceled)
	require.EqualValues(t, 1, calls.Load())
}
