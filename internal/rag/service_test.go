package rag

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"closerai/internal/kernel"
	"closerai/internal/platform/llm"
)

type searchFunc func(context.Context, uuid.UUID, kernel.KnowledgeScope, string, []float32) ([]kernel.Source, error)

func (f searchFunc) Search(ctx context.Context, tenant uuid.UUID, scope kernel.KnowledgeScope, question string, vector []float32) ([]kernel.Source, error) {
	return f(ctx, tenant, scope, question, vector)
}

func TestHandoffWithoutCallingModel(t *testing.T) {
	service := New(nil, llm.Fake{
		EmbedFunc: func(context.Context, []string) ([][]float32, error) {
			t.Fatal("direct operator request should skip the model")
			return nil, nil
		},
	}, 4096)

	for _, question := range []string{"/operator", "/operator@closer_test_bot", "Позовите, пожалуйста, специалиста!"} {
		result, err := service.Answer(context.Background(), Request{TenantID: uuid.New(), Question: question})
		require.NoError(t, err)
		require.True(t, result.Handoff)
		require.Equal(t, "operator_requested", result.Reason)
	}
}

func TestModelOutageReportsSearchOrGenerationStage(t *testing.T) {
	search := searchFunc(func(context.Context, uuid.UUID, kernel.KnowledgeScope, string, []float32) ([]kernel.Source, error) {
		return []kernel.Source{{Content: "Доставка занимает два дня.", Similarity: 0.8}}, nil
	})
	request := Request{TenantID: uuid.New(), Question: "Какой срок доставки?", Threshold: 0.5}
	vector := make([]float32, 1024)
	vector[0] = 1
	for _, stage := range []string{"search", "generation"} {
		t.Run(stage, func(t *testing.T) {
			service := New(search, llm.Fake{
				EmbedFunc: func(context.Context, []string) ([][]float32, error) {
					if stage == "search" {
						return nil, llm.ErrUnavailable
					}
					return [][]float32{vector}, nil
				},
				ChatFunc: func(context.Context, []llm.Message, llm.ChatOptions) (string, error) {
					require.Equal(t, "generation", stage)
					return "", llm.ErrUnavailable
				},
			}, 4096)
			result, err := service.Answer(context.Background(), request)
			require.NoError(t, err)
			require.True(t, result.Handoff)
			require.Equal(t, "model_unavailable", result.Reason)
			require.Equal(t, stage, result.FailureStage)
		})
	}
}

func TestRAGUsesCosineThresholdAndRecentTurns(t *testing.T) {
	tenant := uuid.New()
	sources := []kernel.Source{
		{ChunkID: 1, Content: "Не подходит", Similarity: .25, Score: .45},
		{ChunkID: 2, Content: "Срок возврата — 14 дней.", Similarity: .81, Score: .09},
	}
	provider := llm.Fake{
		EmbedFunc: func(_ context.Context, input []string) ([][]float32, error) {
			require.Len(t, input, 1)
			require.Contains(t, input[0], "покупка онлайн")
			require.Contains(t, input[0], "Какой срок")
			require.NotContains(t, input[0], "старый контекст")
			vector := make([]float32, 1024)
			vector[0] = 1
			return [][]float32{vector}, nil
		},
		ChatFunc: func(_ context.Context, input []llm.Message, options llm.ChatOptions) (string, error) {
			require.Equal(t, 4096, options.ContextTokens)
			require.InDelta(t, .2, options.Temperature, .001)
			require.Len(t, input, 2)
			require.Contains(t, input[0].Content, "Документы магазина")
			require.NotContains(t, input[1].Content, "Не подходит")
			require.Contains(t, input[1].Content, "14 дней")
			return "У вас есть 14 дней. [1]", nil
		},
	}
	service := New(searchFunc(func(_ context.Context, searchTenant uuid.UUID, _ kernel.KnowledgeScope, _ string, _ []float32) ([]kernel.Source, error) {
		require.Equal(t, tenant, searchTenant)
		return sources, nil
	}), provider, 4096)
	req := Request{
		TenantID: tenant, Threshold: .5, SystemPrompt: "Документы магазина", Question: "Какой срок возврата?",
		History: []Turn{{Text: "старый контекст"}, {Text: "вопрос про возврат"}, {Text: "покупка онлайн"}, {Text: "есть чек"}},
	}
	result, err := service.Answer(context.Background(), req)
	require.NoError(t, err)
	require.False(t, result.Handoff)
	require.Equal(t, []kernel.Source{sources[1]}, result.Sources)

	req.Threshold = .9
	result, err = service.Answer(context.Background(), req)
	require.NoError(t, err)
	require.Equal(t, "no_relevant_context", result.Reason)
	require.Len(t, result.Sources, 2)
}

func TestPromptFitsContext(t *testing.T) {
	req := Request{Question: strings.Repeat("вопрос? ", 2000), SystemPrompt: strings.Repeat("правило ", 2000)}
	req.History = []Turn{{Text: strings.Repeat("детали\n", 300)}}
	sources := []kernel.Source{{Content: strings.Repeat("строка\n\"текст\"\n", 300)}}
	const budget = 3500
	messages, used := prompt(req, sources, budget)
	require.LessOrEqual(t, len(messages[0].Content)+len(messages[1].Content), budget)
	require.Len(t, used, 1)
	require.True(t, utf8.ValidString(used[0].Content))
	require.Contains(t, messages[1].Content, "вопрос")
}
