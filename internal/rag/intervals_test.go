package rag

import (
	"context"
	"fmt"
	"testing"

	"closerai/internal/kernel"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestIntervalFollowUp(t *testing.T) {
	const payout = "После приёмки товара складом деньги возвращаются на исходный способ оплаты в течение двух рабочих дней."
	req := Request{Question: "С какого момента эти два дня?", History: []Turn{{Role: "bot", Text: "Деньги вернут в течение двух рабочих дней."}}}
	text, cited := quoteIntervals(req, "fact_conflict", []kernel.Source{{Content: payout}})
	require.Contains(t, text, "приёмки товара складом")
	require.Len(t, cited, 1)
	require.True(t, grounded("А для курьера за 4 500?", "За 4500 рублей курьерская доставка стоит 349 ₽ [1].", []kernel.Source{{Content: "Стоимость доставки 349 рублей. Курьерская доставка бесплатна от 5 000 рублей."}}))
}

func TestCitedIntervals(t *testing.T) {
	const schedule = "Курьеры работают с 09:30 до 18:30 по местному времени."
	const transit = "Курьерская доставка занимает три рабочих дня после оплаты заказа."
	const claim = "Подать заявку на возврат можно в течение 12 календарных дней после получения заказа."
	const payout = "После приёмки товара складом деньги возвращаются на исходный способ оплаты в течение двух рабочих дней."
	const storage = "Заказ хранится в пункте выдачи пять календарных дней после уведомления о готовности."
	for _, tc := range []struct {
		name, q, reply string
		docs           []string
		want           []string
	}{
		{"wrong clock", "В какие часы работают курьеры?", "Курьеры работают с 09:30 до 19:30 [1].", []string{schedule}, []string{"09:30", "18:30", "[1]"}},
		{"day type contradicted", "Какой срок доставки?", "Доставка три рабочих дня после оплаты. Это календарные дни [1].", []string{transit}, []string{transit[:len(transit)-1], "[1]"}},
		{"days comparison", "Чем отличаются 12 дней на возврат и 2 дня на выплату?", operatorMarker, []string{claim, payout}, []string{"12 календарных", "после получения", "двух рабочих", "приёмки", "[1]", "[2]"}},
		{"elapsed after application", "Оформил заявку на возврат. Два рабочих дня уже идут?", "В течение 12 календарных дней после получения заказа можно подать заявку на возврат [1].", []string{claim, payout}, []string{"двух рабочих", "приёмки", "[2]"}},
		{"elapsed without payout source", "Подана заявка на возврат. Два рабочих дня уже идут?", "Заявку подают в течение 12 календарных дней после получения заказа [1].", []string{claim}, nil},
		{"two topics", "Сколько хранится самовывоз и сколько дней есть на возврат?", "Самовывоз — 5 дней, возврат — 12 дней [1][2].", []string{claim, storage}, []string{"пять календарных", "12 календарных", "[1]", "[2]"}},
		{"no timing", "Как узнать часы работы курьера?", "С 10:00 до 19:00 [1].", []string{transit}, nil},
		{"ambiguous", "В какие часы работают курьеры?", "Курьеры работают с 10:30 до 19:30 [1].", []string{schedule + " Курьеры работают с 12:00 до 20:00 в субботу."}, nil},
		{"invalid link", "Срок доставки?", "Доставка три календарных дня [2].", []string{transit}, nil},
		{"no addition", "Можно ли продлить хранение на пять дней?", "Можно на пять дней [1].", []string{storage}, nil},
		{"unsupported comparison", "Чем отличаются 25 дней на возврат и 2 дня на выплату?", operatorMarker, []string{claim, payout}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sources []kernel.Source
			for i, doc := range tc.docs {
				sources = append(sources, kernel.Source{Content: doc, ChunkID: int64(i + 1), Similarity: .8})
			}
			svc := New(searchFunc(func(context.Context, uuid.UUID, kernel.KnowledgeScope, string, []float32) ([]kernel.Source, error) {
				return sources, nil
			}), fixtureModel(tc.reply), 8192)
			r, e := svc.Answer(context.Background(), Request{Question: tc.q, TenantID: uuid.New(), Threshold: .5})
			require.NoError(t, e)
			require.Equal(t, tc.want == nil, r.Handoff, r.Text)
			for _, w := range tc.want {
				require.Contains(t, r.Text, w)
			}
			if len(tc.want) > 0 {
				for _, source := range r.Cited {
					require.Contains(t, r.Text, fmt.Sprintf("[%d]", source.ChunkID))
				}
				require.NotEmpty(t, r.Cited)
			}
		})
	}
	require.True(t, grounded("Срок?", "Три рабочих дня после оплаты. Это не календарные дни.", []kernel.Source{{Content: transit}}))
	require.False(t, grounded("Часы?", "Курьеры с 09:30 до 20:00.", []kernel.Source{{Content: schedule}}))
}

func TestBaseTariffDoesNotProveExtras(t *testing.T) {
	src := []kernel.Source{{Content: "Стоимость доставки 129 рублей."}}
	require.False(t, grounded("Какая доплата за срочность?", "Доплаты нет [1].", src))
	require.False(t, grounded("Какой телефон у оператора склада?", "Позвоните по номеру 88005557777 [1].", src))
	require.True(t, acknowledgesMissingFact("В приложенных документах контакт не указан [1]."))
	require.False(t, acknowledgesMissingFact("В документах указан тариф 129 рублей."))
}
