package rag

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"closerai/internal/kernel"
	"closerai/internal/platform/llm"
)

// Replay the small model's actual text, including its citations. A citation
// alone is not evidence that the generator intended to answer a question.
func TestOperatorMarkerWithSource(t *testing.T) {
	src := kernel.Source{ChunkID: 1, Content: "После оплаты доступна курьерская доставка.", Similarity: .9}
	for _, tc := range []struct {
		name, question, reply string
		handoff               bool
	}{
		{"Q34", "Назовите адрес вашего пункта самовывоза в Казани.", "НЕЕД_ОПЕРАТОРА. Источники не содержат информации о адресе пункта самовывоза в Казани. [1]", true},
		{"Q37", "В каком статусе сейчас мой заказ №A-1048?", "НЕЕД_ОПЕРАТОР  \n[1]", true},
		{"latin", "Что с заказом?", "NEED_OPERATOR [1]", true},
		{"lowercase", "Что с заказом?", "need_operator [1]", true},
		{"normal", "Когда доступна доставка?", "После оплаты доступна курьерская доставка. [1]", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := New(searchFunc(func(context.Context, uuid.UUID, kernel.KnowledgeScope, string, []float32) ([]kernel.Source, error) {
				return []kernel.Source{src}, nil
			}), llm.Fake{
				EmbedFunc: func(_ context.Context, texts []string) ([][]float32, error) {
					vs := make([][]float32, len(texts))
					for i := range vs {
						vs[i] = make([]float32, 1024)
						vs[i][0] = 1
					}
					return vs, nil
				},
				ChatFunc: func(_ context.Context, _ []llm.Message, opts llm.ChatOptions) (string, error) {
					if opts.JSONSchema == nil {
						return tc.reply, nil
					}
					encoded, err := json.Marshal(tc.reply)
					require.NoError(t, err)
					return `{"replies":[{"messages":[1,2],"text":` + string(encoded) + `,"sources":[1]}]}`, nil
				},
			}, 4096)
			req := Request{TenantID: uuid.New(), Question: tc.question, Threshold: .5}
			result, err := svc.Answer(context.Background(), req)
			require.NoError(t, err)
			parts, err := svc.AnswerSeries(context.Background(), req, []string{"Добрый день", tc.question})
			require.NoError(t, err)
			require.Len(t, parts, 1)
			require.Equal(t, tc.handoff, result.Handoff)
			require.Equal(t, tc.handoff, parts[0].Handoff)
			if tc.handoff {
				require.Equal(t, HandoffText, result.Text)
				require.Equal(t, HandoffText, parts[0].Text)
				require.Equal(t, "no_answer", result.Detail)
				require.Equal(t, "no_answer", parts[0].Detail)
			} else {
				require.Equal(t, tc.reply, result.Text)
				require.Equal(t, tc.reply, parts[0].Text)
			}
		})
	}
}
