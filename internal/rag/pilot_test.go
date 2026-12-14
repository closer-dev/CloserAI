package rag

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/platform/limits"
	"closerai/internal/platform/llm"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func fixtureModel(reply string) llm.Fake {
	return llm.Fake{EmbedFunc: func(_ context.Context, q []string) ([][]float32, error) {
		vs := make([][]float32, len(q))
		for i := range q {
			vs[i] = make([]float32, 1024)
			vs[i][0] = 1
		}
		return vs, nil
	}, ChatFunc: func(context.Context, []llm.Message, llm.ChatOptions) (string, error) { return reply, nil }}
}

func TestTrackingVariants(t *testing.T) {
	for _, q := range []string{"Когда у меня в кабинете появится трек-номер?", "Где посмотреть номер для трекинга?", "После оплаты сразу появится трек?", "ТРЕК‑НОМЕР", "трек номер"} {
		req := Request{TenantID: uuid.New(), Scope: kernel.KnowledgeScope{PublishedOnly: true}, Threshold: .5, Question: q}
		calls := 0
		service := New(searchFunc(func(_ context.Context, tenant uuid.UUID, scope kernel.KnowledgeScope, query string, _ []float32) ([]kernel.Source, error) {
			calls++
			require.Equal(t, req.TenantID, tenant)
			require.Equal(t, req.Scope, scope)
			return []kernel.Source{{ChunkID: 1, Content: "Возврат товара", Similarity: .4686}, {ChunkID: 2, Content: "Номер для отслеживания появляется в личном кабинете после передачи заказа курьеру.", Similarity: .4221}}, nil
		}), fixtureModel("В личном кабинете после передачи заказа курьеру [1]."), 8192)
		r, err := service.Answer(context.Background(), req)
		require.NoError(t, err)
		require.False(t, r.Handoff, q)
		require.Len(t, r.Sources, 1)
		require.EqualValues(t, 2, r.Sources[0].ChunkID)
		require.LessOrEqual(t, calls, 2)
	}
}

func TestReturnConditions(t *testing.T) {
	doc, err := os.ReadFile("../../testdata/manual/returns.md")
	require.NoError(t, err)
	for _, bad := range []string{"14 календарных дней после получения заказа [1]", "Заявка — 14 календарных дней после получения заказа. После приемки складом 5 рабочих дней на любой способ оплаты [1]", "14 дней на заявку после получения заказа. 5 дней на выплату после приемки товара складом. [1]", "14 календарных дней после приемки складом и пять рабочих дней после получения заказа [1]", "14 рабочих дней после получения заказа [1]", "14 календарных дней после получения заказа [99]"} {
		s := New(searchFunc(func(context.Context, uuid.UUID, kernel.KnowledgeScope, string, []float32) ([]kernel.Source, error) {
			return []kernel.Source{{Content: string(doc), Similarity: .6536}}, nil
		}), fixtureModel(bad), 8192)
		r, err := s.Answer(context.Background(), Request{TenantID: uuid.New(), Question: "Чем отличаются 14 дней на возврат и 5 дней на выплату?", Threshold: .50})
		require.NoError(t, err)
		require.True(t, r.Handoff || strings.Contains(r.Text, "14 календарных") && strings.Contains(r.Text, "пяти рабочих") && !strings.Contains(r.Text, "99"), r.Text)
	}
}

func TestPilotCorpus(t *testing.T) {
	delivery, err := os.ReadFile("../../testdata/manual/delivery.txt")
	require.NoError(t, err)
	returns, err := os.ReadFile("../../testdata/manual/returns.md")
	require.NoError(t, err)
	lines, err := os.ReadFile("../../testdata/quality/pilot-cases.jsonl")
	require.NoError(t, err)
	for _, line := range strings.Split(strings.TrimSpace(string(lines)), "\n") {
		var c struct {
			ID, Question, Kind string
			History            []Turn
		}
		require.NoError(t, json.Unmarshal([]byte(line), &c))
		if c.Kind == "action" {
			continue
		} // app.TestReturnActionMinimalPair
		t.Run(c.ID, func(t *testing.T) {
			reply := map[string]string{"fee": "Курьерская доставка стоит 349 рублей [1].", "free": "Курьерская доставка бесплатна [1].", "pickup": "Самовывоз бесплатный [1].", "tracking": "В личном кабинете после передачи заказа курьеру [1].", "schedule": "С понедельника по пятницу [1].", "returns": "Заявка — 14 календарных дней после получения заказа. Деньги — на исходный способ оплаты в течение пяти рабочих дней после приёмки товара складом [1].", "unknown": operatorMarker, "info": "Откройте заказ в личном кабинете [1]."}[c.Kind]
			doc := delivery
			if c.Kind == "returns" || c.Kind == "info" {
				doc = returns
			}
			svc := New(searchFunc(func(context.Context, uuid.UUID, kernel.KnowledgeScope, string, []float32) ([]kernel.Source, error) {
				return []kernel.Source{{Content: string(doc), Similarity: .9}}, nil
			}), fixtureModel(reply), 8192)
			res, err := svc.Answer(context.Background(), Request{TenantID: uuid.New(), Question: c.Question, History: c.History, Threshold: .5})
			require.NoError(t, err)
			if c.Kind == "operator" {
				require.Equal(t, "operator_requested", res.Reason)
			} else if c.Kind == "unknown" {
				require.Equal(t, "no_answer", res.Detail)
			} else {
				require.False(t, res.Handoff, res.Detail)
			}
		})
	}
}

func TestLocalConcurrency(t *testing.T) {
	if os.Getenv("PILOT_LOAD") != "1" {
		t.Skip("PILOT_LOAD=1")
	}
	for _, workers := range []int{1, 5, 20} {
		for _, series := range []bool{false, true} {
			var times []time.Duration
			var mu sync.Mutex
			var wg sync.WaitGroup
			var calls, failures atomic.Int64
			search := searchFunc(func(context.Context, uuid.UUID, kernel.KnowledgeScope, string, []float32) ([]kernel.Source, error) {
				return []kernel.Source{{ChunkID: 1, Content: "Доставка за два дня.", Similarity: .9}}, nil
			})
			model := fixtureModel("")
			model.ChatFunc = func(context.Context, []llm.Message, llm.ChatOptions) (string, error) {
				calls.Add(1)
				if series {
					return `{"replies":[{"messages":[1],"text":"Два дня","sources":[1]},{"messages":[2],"text":"","sources":[]}]}`, nil
				}
				return "Доставка за два дня [1].", nil
			}
			service := New(search, model, 8192)
			for range workers {
				wg.Go(func() {
					req := Request{TenantID: uuid.New(), Question: "Сколько занимает доставка?", Threshold: .5}
					for range 100 {
						start := time.Now()
						if series {
							r, err := service.AnswerSeries(context.Background(), req, []string{req.Question, "Как продлить хранение?"})
							if err != nil || len(r) != 2 || r[0].Handoff || !r[1].Handoff {
								failures.Add(1)
							}
						} else {
							r, err := service.Answer(context.Background(), req)
							if err != nil || r.Handoff {
								failures.Add(1)
							}
						}
						d := time.Since(start)
						mu.Lock()
						times = append(times, d)
						mu.Unlock()
					}
				})
			}
			wg.Wait()
			slices.Sort(times)
			t.Logf("workers=%d series=%v n=%d errors=%d retries=%d p50=%v p95=%v", workers, series, len(times), failures.Load(), calls.Load()-int64(len(times)), times[len(times)/2-1], times[len(times)*95/100-1])
			require.Zero(t, failures.Load())
			require.EqualValues(t, len(times), calls.Load())
		}
	}
}

func TestCourierFee(t *testing.T) {
	for _, file := range []string{"delivery-6000.txt", "delivery-wrong.txt"} {
		data, err := os.ReadFile("../../testdata/pilot/" + file)
		require.NoError(t, err)
		for _, n := range []string{"5999", "6000", "6001"} {
			question := "Курьерская доставка на " + n + " ₽?"
			free := n == "6001" || (n == "6000" && file == "delivery-6000.txt")
			sources := []kernel.Source{{Content: string(data)}}
			require.Equal(t, free, grounded(question, "Курьерская доставка бесплатна [1]", sources), file+n)
			require.Equal(t, !free, grounded(question, "Курьерская доставка стоит 349 ₽. Самовывоз бесплатно [1]", sources), file+n)
		}
	}
}

func TestGenerationBudgetReachesChannel(t *testing.T) {
	model := fixtureModel("")
	limited := &limits.Exceeded{RetryAfter: time.Minute}
	model.ChatFunc = func(context.Context, []llm.Message, llm.ChatOptions) (string, error) { return "", limited }
	svc := New(searchFunc(func(context.Context, uuid.UUID, kernel.KnowledgeScope, string, []float32) ([]kernel.Source, error) {
		return []kernel.Source{{ChunkID: 1, Content: "Курьерская доставка 349 рублей. Самовывоз бесплатный.", Similarity: .99}}, nil
	}), model, 8192)
	req := Request{TenantID: uuid.New(), Question: "Сколько стоит доставка?", Threshold: .5}
	_, err := svc.Answer(context.Background(), req)
	require.ErrorIs(t, err, limited)
	_, err = svc.AnswerSeries(context.Background(), req, []string{req.Question, "А самовывоз?"})
	require.ErrorIs(t, err, limited)
}
