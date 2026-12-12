package rag

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"closerai/internal/kernel"
	"closerai/internal/platform/llm"
)

func TestSeriesSearchesEveryTopicAndAnswersInOneCall(t *testing.T) {
	ctx := context.Background()
	tenant := uuid.New()
	calls := 0
	service := New(searchFunc(func(_ context.Context, id uuid.UUID, _ kernel.KnowledgeScope, q string, _ []float32) ([]kernel.Source, error) {
		require.Equal(t, tenant, id)
		if strings.Contains(q, "возврат") {
			return []kernel.Source{{ChunkID: 2, Content: "На возврат 14 дней.", Similarity: .8}}, nil
		}
		return []kernel.Source{{ChunkID: 1, Content: "Доставка за 3 дня.", Similarity: .9}}, nil
	}), llm.Fake{EmbedFunc: func(_ context.Context, texts []string) ([][]float32, error) {
		require.Len(t, texts, 5)
		vs := make([][]float32, len(texts))
		for i := range vs {
			vs[i] = make([]float32, 1024)
			vs[i][0] = 1
		}
		return vs, nil
	}, ChatFunc: func(_ context.Context, msg []llm.Message, opts llm.ChatOptions) (string, error) {
		calls++
		require.NotNil(t, opts.JSONSchema)
		require.Contains(t, msg[1].Content, "14 дней")
		require.Contains(t, msg[1].Content, "3 дня")
		return `{"replies":[{"messages":[3],"text":"14 дней.","sources":[2]},{"messages":[1,2],"text":"Три дня.","sources":[1]},{"messages":[4],"text":"","sources":[]}]}`, nil
	}}, 4096)
	parts, err := service.AnswerSeries(ctx, Request{TenantID: tenant, Threshold: .5}, []string{"Когда доставка?", "В Казань", "А возврат?", "Кто директор?"})
	require.NoError(t, err)
	require.Equal(t, 1, calls)
	require.Len(t, parts, 3)
	require.Equal(t, []int{1, 2}, parts[0].Messages)
	require.EqualValues(t, 1, parts[0].Sources[0].ChunkID)
	require.EqualValues(t, 2, parts[1].Sources[0].ChunkID)
	require.True(t, parts[2].Handoff)
}
func TestInvalidReplyTargetsAndSourcesNeverReachTelegram(t *testing.T) {
	for _, raw := range []string{`{"replies":[]}`, `{"replies":[{"messages":[1],"sources":[1],"text":"ok"}]}`, `{"replies":[{"messages":[1,1,2],"sources":[1],"text":"ok"}]}`, `{"replies":[{"messages":[1,2],"sources":[99],"text":"ok"}]}`, `{"replies":[{"messages":[0,2],"sources":[1],"text":"ok"}]}`} {
		_, err := decodeReplies(raw, 2, []kernel.Source{{ChunkID: 1}})
		require.Error(t, err)
	}
}
